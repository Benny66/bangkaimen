## Why

Windows 客户端安装后能正常登录并连接服务，但存在两个影响可用性的缺陷：

1. 所有 Windows 客户端在成员列表里始终显示「暂离」，即使人就在已解锁的工位上；
2. 被点名（或全员求助）时，屏幕上只弹出黑色 PowerShell 控制台，客户端页面不出现或没有置前。

根因已定位：Windows 锁屏检测把 `WTSINFOEXW` 的 `SessionState` 误当成 `SessionFlags`，活跃会话（`SessionState=0`）被恒定判定为锁屏；提示音通过 `exec.Command("powershell", ...)` 启动控制台进程，而客户端编译为 `-H windowsgui` 无控制台，Windows 会为子进程新建可见的黑色控制台；同时 `restoreWindow` 在 Windows 上只调用 `Show/UnMinimise`，没有显式置前，刚启动的 PowerShell 控制台抢走了前台。

## What Changes

- 修复 Windows 锁屏检测：按 Windows ABI 固定偏移解析 `WTSINFOEXW`（`Level@0`、`Data@8`、`SessionFlags@16`），移除会错位的 Go 结构体覆盖；新增跨平台可测的纯 Go 解析器与回归测试。
- 移除提示音对 PowerShell 的依赖：Windows 改用 `winmm.dll` 的 `PlaySoundW` 异步播放内嵌 WAV（无控制台、无子进程）；macOS/Linux 播放逻辑保持不变。
- 补齐 Windows 窗口恢复置前：`restoreWindow` 在 `Show/UnMinimise` 后调用平台钩子，Windows 通过「临时置顶再取消置顶 + `SetForegroundWindow` + 失败时 `FlashWindow` 闪烁任务栏」把客户端页面抬到前台，并保持最大化状态不变；非 Windows 平台为空实现，行为不变。
- 新增 `scripts/smoke-windows-fix.sh`：一条命令跑定向单测、检查 `internal/door` 无 PowerShell 调用并交叉编译 Windows 桌面产物；补充 Windows 实机人工确认清单。

## Capabilities

### New Capabilities

- `desktop-client`: 补齐 Windows 端「锁屏状态正确解析与在岗状态上报」「提醒提示音不弹出控制台窗口」「被点名时恢复并置前客户端窗口」三条需求；归档后与 `bangkaimen-mvp` 的 `desktop-client` 规格按需求名合并。

### Modified Capabilities

无。本次不修改服务端、协议、数据结构、配置字段或前端交互需求，仅修正 Windows 桌面端实现缺陷并补充需求块。

## Impact

- **改动文件**：
  - `internal/door/presence_wts.go`（新增）、`internal/door/presence_windows.go`、`internal/door/presence_wts_test.go`（新增）
  - `internal/door/sound.go`、`internal/door/sound_windows.go`（新增）、`internal/door/sound_other.go`（新增）
  - `app.go`、`restore_window_windows.go`（新增）、`restore_window_other.go`（新增）
  - `scripts/smoke-windows-fix.sh`（新增）
- **不改动**：`pkg/protocol`、`server/`、`h5/`、`frontend/`、`internal/config`、数据库模型与迁移、部署样例、依赖清单（`winmm.dll`/`wtsapi32.dll`/`user32.dll` 均为 Windows 系统库，不引入新的 Go/前端依赖）。
- **兼容性**：WS 协议、配置格式与前端绑定方法零变化；macOS 锁屏检测与窗口恢复行为保持不变。