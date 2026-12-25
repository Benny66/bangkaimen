# windows-client-presence-alert — 实施任务

> 模式：standard｜档位：M（场景 8 / 任务 6 / 预计 3 批）
> 依赖顺序：批次 1 → 批次 2 → 批次 3。
> 每批完成后先核对 `wbspec status windows-client-presence-alert --json` 的勾选计数，再进入下一批。
> 证据日志：`/tmp/workbuddy-windows-client-presence-alert-<批次>.log`，报告只引用路径与结论。

## 批次 1：Windows 锁屏状态解析修复（主文件 `internal/door/presence_windows.go`，2 条）

- [x] 1.1 新增 `internal/door/presence_wts.go`：按 `WTSINFOEXW` 固定偏移（`Level@0`、`Data@8`、`SessionId@8`、`SessionState@12`、`SessionFlags@16`）实现纯 Go 解析函数 `parseWTSInfoEx`，校验长度 ≥20、Level=1、SessionFlags 仅接受 0（锁屏）/1（未锁屏）；新增 `internal/door/presence_wts_test.go`，覆盖解锁活跃会话（`SessionState=0, SessionFlags=1`，回归旧偏移误读）、锁屏（`SessionFlags=0`）、未知标志、长度不足、Level 非 1。
  验证：`go test ./internal/door/...`
- [x] 1.2 修改 `internal/door/presence_windows.go`：将 `WTSQuerySessionInformationW` 返回缓冲区按 `BytesReturned` 转为字节切片并调用 `parseWTSInfoEx`，移除 `wtsInfoEx`/`wtsInfoExLevel1` 结构体覆盖；保持错误包装与 `WTSFreeMemory` 释放逻辑不变。
  验证：`go test ./internal/door/...` 与 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./internal/door/...`

## 批次 2：Windows 提示音改为无控制台播放（主文件 `internal/door/sound.go`，1 条）

- [x] 2.1 拆分提示音平台实现：`sound.go` 保留 `prepare`/`Play` 并调用 `playSystemSound(path)`；新增 `internal/door/sound_other.go`（`!windows`，保留原 darwin `afplay` 与 linux `paplay`/`aplay` 逻辑）与 `internal/door/sound_windows.go`（`windows`，调用 `winmm.dll!PlaySoundW`，标志 `SND_FILENAME|SND_ASYNC|SND_NODEFAULT`，失败返回带系统错误）；删除 `internal/door` 中对 `powershell` 的调用；保留并确认 `sound_test.go` 通过。
  验证：`go test ./internal/door/...`、`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/door/...`，并确认 `internal/door` 源码不再出现 `powershell`。

## 批次 3：Windows 被点名恢复并置前窗口（主文件 `app.go`，3 条）

- [x] 3.1 修改 `app.go` 的 `restoreWindow()`：在 `w.Show()`、`w.UnMinimise()` 之后调用 `activateWindow(w)`；新增 `restore_window_windows.go`（`windows`：先 `w.Focus()`，再经 `application.InvokeSync` 取 `w.NativeWindow()` 执行 `SetWindowPos` 置顶→非置顶、`SetForegroundWindow`、非前台时 `FlashWindow`；不调用 `SW_RESTORE`）与 `restore_window_other.go`（`!windows` 空实现），保持 macOS 行为不变。
  验证：`go test ./...`、`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...`（确认 Wails Windows 实现与新增文件均可编译）。
- [x] 3.2 **提交冒烟脚本** `scripts/smoke-windows-fix.sh`：一条命令执行 `go test ./internal/door/...` 定向用例（WTS 解析 / 锁屏状态机 / 提示音准备）、检查 `internal/door` 源码不含 `powershell`、以 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 交叉编译桌面可执行文件到临时目录并清理；任一步失败即非 0 退出。
  验证：`bash scripts/smoke-windows-fix.sh` 退出码 0，输出每步断言摘要。
- [x] 3.3 全量验收与待确认清单：运行 `gofmt -l .`、`make test`、`make lint`、`bash scripts/smoke-windows-fix.sh`；整理验收结论「通过（含待人工确认）」，逐条列出 Windows 实机待确认项：解锁时显示「可能在工位」、锁屏/解锁 5 秒内切换、被点名/全员求助无黑色 PowerShell 控制台且客户端页面置前（覆盖托盘隐藏 / 最小化 / 被遮挡）、最大化状态保持、提示音每 10 秒重复、勿扰不提醒；证据写入 `/tmp/workbuddy-windows-client-presence-alert-verify.log`。
  验证：上述命令退出码均为 0；日志包含完整命令、退出码与关键输出。