## Context

- 现有 Windows 客户端基于 Wails v3 beta.23，构建参数带 `-H windowsgui`，进程不附着控制台。
- 缺陷一发生在 `internal/door/presence_windows.go`：当前用 Go 结构体覆盖 `WTSINFOEXW` 内存，结构体为 `{Level uint32; Data struct{SessionID, SessionState, SessionFlags int32/uint32}}`，Go 按 4 字节对齐使 `Data` 位于偏移 4；而 Windows ABI 中 `WTSINFOEXW` 的 `Data` 是包含 `LARGE_INTEGER` 的联合体，按 8 字节对齐，`Data` 位于偏移 8。结果 `info.Data.SessionFlags` 实际读到的是 C 结构里的 `SessionState`（偏移 12）；活跃交互会话 `WTSActive=0`，正好等于 `WTS_SESSIONSTATE_LOCK(0)`，于是客户端恒定上报 `screen_locked=true`，服务端 `computePresence` 恒定得到 `away`（暂离）。
- 缺陷二发生在 `internal/door/sound.go` 与 `app.go`：
  - `systemSoundPlayer.Play()` 在 Windows 上执行 `exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", "...PlaySync()")`。GUI 子系统进程没有控制台，启动控制台子系统程序时 Windows 会自动创建新的可见黑色控制台窗口；`ringLoop` 每 10 秒重复响铃，因此黑色控制台反复弹出。
  - `restoreWindow()` 仅调用 `w.Show()` 与 `w.UnMinimise()`。Wails beta.23 的 Windows `show()` 使用 `SW_SHOW` + `chromium.Show()`，不调用 `SetForegroundWindow`；后台进程显示窗口时受 Windows 前台锁限制，窗口可能仍位于其他窗口之后，而刚启动的 PowerShell 控制台成为前台窗口，用户只看到黑色控制台。
- 约束：不新增 Go/前端依赖；不改 WS 协议、配置字段、数据库与前端；不改变 macOS 行为；`internal/guard` 护栏与 `make test`/`make lint` 必须保持通过。

## Goals / Non-Goals

**Goals:**

- Windows 未锁屏时成员状态为 `at_desk`，锁屏时 `away`，异常数据不误报、不崩溃。
- Windows 提醒提示音不产生任何控制台/子进程窗口，保持立即播放 + 每 10 秒重复。
- Windows 客户端被点名或全员求助时主窗口可见并置前（覆盖托盘隐藏、最小化、被遮挡场景），最大化状态不变。
- 解析逻辑有可在 macOS 开发机直接运行的回归单测；Windows 专属 API 能交叉编译并有可重复执行的冒烟脚本。

**Non-Goals:**

- 不兼容 Windows 7 / Server 2008 R2 的 `SessionFlags` 反转缺陷（按 Windows 10/11 口径处理）。
- 不改提示音音频内容、响铃频率、通知偏好与免打扰规则。
- 不改服务端在线状态聚合、求助路由、H5 或前端界面。
- 不引入第三方音频/窗口管理依赖，不改 Wails 框架源码。
- 不在本次实现中实际部署或登录真实 Windows 终端，Windows 实机行为列为待人工确认项。

## Decisions

### D1. 用固定偏移纯函数解析 `WTSINFOEXW`，不再用 Go struct 覆盖原始内存

- 布局（Windows 10/11，x86/x64 一致）：`WTSINFOEXW.Level` 位于缓冲区偏移 0；4 字节对齐填充；`Data`（`WTSINFOEX_LEVEL1_W`）位于偏移 8；其中 `SessionId` 偏移 8、`SessionState` 偏移 12、`SessionFlags` 偏移 16。
- 新增 `internal/door/presence_wts.go`（不依赖 build tag）：
  - 常量 `wtsInfoExDataOffset = 8`、`wtsSessionStateOffset = 12`、`wtsSessionFlagsOffset = 16`、`wtsInfoExMinBytes = 20`；
  - `parseWTSInfoEx(raw []byte) (locked bool, err error)`：校验长度 ≥20、Level==1；读 `SessionFlags`：0 → `true`，1 → `false`，其他 → error；
  - `presence_windows.go` 把 `WTSQuerySessionInformationW` 返回的缓冲区按 `BytesReturned` 转为 `unsafe.Slice((*byte)(unsafe.Pointer(buffer)), returned)` 交给解析函数，`defer WTSFreeMemory` 不变。
- 为什么不用「结构体加 `_ uint32` 填充」：填充方案仍依赖手工维护 ABI 对齐，且只能在 Windows 上跑测试，macOS 开发机与 CI 无法验证；固定偏移解析器可直接用合成字节缓冲区写跨平台回归测试（特别是「SessionState=0、SessionFlags=1 必须判为未锁屏」，能精准捕获本次偏移误读）。
- 不引入 `golang.org/x/sys/windows` 直接依赖，继续用 `syscall.NewLazyDLL`，避免改 `go.mod`/`deps.yaml`。

### D2. Windows 提示音改用 `winmm.dll` 的 `PlaySoundW` 异步播放

- 拆分平台实现：
  - `sound.go`：保留 `systemSoundPlayer.prepare()`（内嵌 WAV 落盘到临时目录）与 `Play()`；调用 `playSystemSound(p.path)`。
  - `sound_other.go`（`//go:build !windows`）：保留原 darwin `afplay`、linux `paplay`/`aplay` 逻辑与错误文案。
  - `sound_windows.go`（`//go:build windows`）：`winmm.dll!PlaySoundW(path, 0, SND_FILENAME|SND_ASYNC|SND_NODEFAULT)`，返回 FALSE 时带上系统错误返回。
- 为什么不用 `powershell -WindowStyle Hidden` 或 `exec.Cmd.SysProcAttr{HideWindow: true}`：仍会为每条提醒启动数百毫秒的 PowerShell 子进程，且隐藏窗口只是遮盖症状；`PlaySoundW` 是 Windows 原生异步接口、无控制台、无子进程、无新依赖，调用后立即返回，与原 `SoundPlayer.Play()` 契约一致。
- 提示音为 0.36 秒 PCM WAV，符合 `PlaySoundW` 对 WAV 的要求；每 10 秒播放一次，不会产生重叠问题。

### D3. 恢复窗口增加平台钩子，Windows 显式置前

- `app.go` 的 `restoreWindow()` 在 `w.Show()`、`w.UnMinimise()` 后调用 `activateWindow(w)`。
- `restore_window_other.go`（`//go:build !windows`）：空实现，保持 macOS 既有行为不变。
- `restore_window_windows.go`（`//go:build windows`）：
  1. 先调用 `w.Focus()`（Wails 内部 `SetForegroundWindow` + 恢复最小化 + `chromium.Focus()`，确保 WebView 拿到键盘焦点）；
  2. `application.InvokeSync` 内取 `hwnd := w.NativeWindow()`；若为 0 直接返回；
  3. `SetWindowPos(hwnd, HWND_TOPMOST, 0,0,0,0, SWP_NOMOVE|SWP_NOSIZE|SWP_SHOWWINDOW)` 再 `SetWindowPos(hwnd, HWND_NOTOPMOST, 0,0,0,0, SWP_NOMOVE|SWP_NOSIZE)`，把窗口抬到所有非置顶窗口之上；
  4. `SetForegroundWindow(hwnd)`；若 `GetForegroundWindow() != hwnd`，调用 `FlashWindow(hwnd, TRUE)` 闪烁任务栏作为兜底；
  5. 不调用 `SW_RESTORE`，避免把最大化的窗口取消最大化（Wails `UnMinimise` 已按需恢复）。
- 注意不嵌套 `InvokeSync`：`w.Focus()` 在 `InvokeSync` 之外先执行，再单独 `InvokeSync` 调 Win32。
- 为什么不只加 `w.Focus()`：Windows 前台锁会拒绝后台进程的 `SetForegroundWindow`；置顶再取消置顶只改 z-order，能把页面抬到可见层，配合 `FlashWindow` 让用户明确感知提醒。

### D4. 验证与交付

- 跨平台单测：`internal/door/presence_wts_test.go` 覆盖解锁活跃会话（回归旧偏移）、锁屏、未知标志、长度不足、Level 非 1；保留既有锁屏状态机与提示音准备测试。
- 构建验证：`gofmt`、`make test`、`make lint`；`GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 交叉编译桌面产物（经 `scripts/build.sh`，保留 `-H windowsgui`）。
- 冒烟脚本：`scripts/smoke-windows-fix.sh` 一条命令跑定向单测、检查 `internal/door` 源码不含 `powershell` 调用、交叉编译 Windows 可执行文件到临时目录并清理。
- 人工确认（Windows 实机）：验收结论记为「通过（含待人工确认）」，在验收摘要中逐条列出未自动化项。

## Risks / Trade-offs

- **Windows 实机不可在本机运行**：本次开发环境是 macOS，只能做跨平台单测与 Windows 交叉编译；Windows 锁屏返回值、`PlaySoundW` 发声、窗口置前效果必须由用户在 Windows 实机确认。缓解：解析逻辑用合成缓冲区单测锁定偏移；Windows 专属代码只调用系统 API，逻辑尽量薄。
- **Windows 7 反转缺陷**：`WTS_SESSIONSTATE_LOCK/UNLOCK` 在 Windows 7/Server 2008 R2 上语义反转；本次按 Windows 10/11 实现。如仍有 Win7 终端，需另加版本判断（候选后续项）。
- **前台锁与全屏独占应用**：`SetForegroundWindow` 可能被系统策略拒绝；置顶切换可保证普通桌面场景可见，但无法保证覆盖所有全屏独占/安全桌面场景，因此保留 `FlashWindow` 兜底。
- **窗口最大化状态**：Windows 钩子不调用 `SW_RESTORE`，仅依赖 Wails `UnMinimise` 按需还原，避免破坏最大化；需在实机确认最大化场景。
- **播放接口差异**：`PlaySoundW` 只支持 WAV，当前内嵌资源就是 WAV；若未来换成 MP3/OGG 需同步调整实现。