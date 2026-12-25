# desktop-client Specification

## Purpose

TBD - created by archiving change windows-client-presence-alert. Update Purpose after archive.

## Requirements

### Requirement: Windows 锁屏状态检测与在岗状态上报
桌面客户端在 Windows MUST 通过 `WTSQuerySessionInformationW(WTSSessionInfoEx)` 返回的 `WTSINFOEXW` 缓冲区正确读取 `SessionFlags`（相对于缓冲区起始偏移 16 字节）判断锁屏：`WTS_SESSIONSTATE_LOCK(0)` 为锁屏，`WTS_SESSIONSTATE_UNLOCK(1)` 为未锁屏；MUST NOT 将 `SessionState` 等其他字段误当作锁屏标志。解析出错（缓冲区长度不足、Level 非 1 或标志值未知）时 MUST 返回错误，并按既有规则保留上一次有效锁屏值且限频记录日志。未锁屏时客户端 MUST 以 `screen_locked=false` 鉴权或上报，使服务端状态为 `at_desk`；锁屏时 MUST 以 `screen_locked=true` 上报，使服务端状态为 `away`。

#### Scenario: 解锁且会话活跃时上报在工位
- **WHEN** Windows 客户端处于已解锁、会话状态为 `WTSActive(0)` 的交互式桌面会话中启动并完成鉴权
- **THEN** 客户端读到 `SessionFlags=WTS_SESSIONSTATE_UNLOCK(1)`，发送 `screen_locked=false`，服务端将该成员状态计算为 `at_desk`（「可能在工位」），不得显示为暂离

#### Scenario: 锁屏与解锁切换上报
- **WHEN** 客户端运行期间 Windows 会话从解锁变为锁屏，随后又解锁
- **THEN** 客户端先后通过 `client_state` 帧上报 `screen_locked=true` 与 `screen_locked=false`，服务端对应广播 `away` 与 `at_desk`

#### Scenario: 会话信息异常时保留上次有效值
- **WHEN** `WTSQuerySessionInformationW` 返回的数据长度不足、Level 不是 1 或 SessionFlags 不是 0/1
- **THEN** 客户端返回检测错误，按既有规则限频记录日志并保留最近一次有效锁屏值，不崩溃且不误报锁屏

### Requirement: Windows 提醒提示音不弹出控制台窗口
桌面客户端在 Windows MUST 使用系统多媒体接口 `winmm.dll` 的 `PlaySoundW` 异步播放内嵌提示音（标志 `SND_FILENAME | SND_ASYNC | SND_NODEFAULT`）；MUST NOT 通过启动 `powershell`、`cmd` 等控制台进程播放提示音。提示音「到达时立即播放、之后每 10 秒重复」的既有行为 MUST 保持不变；播放失败 MUST 仅记录日志，不影响横幅展示、窗口恢复与接单/开门操作。

#### Scenario: 被点名时不出现黑色控制台
- **WHEN** Windows 客户端（GUI 子系统、无控制台）收到一条点名为自己的求助并触发提示音，且求助持续期间每 10 秒重复响铃
- **THEN** 客户端通过 `PlaySoundW` 异步播放 `alert.wav`，屏幕上不出现 PowerShell 或任何黑色控制台窗口，提示音正常播放

#### Scenario: 提示音播放失败只记日志
- **WHEN** `PlaySoundW` 返回失败
- **THEN** 客户端记录警告日志，继续展示求助横幅并允许执行接单与已开门

### Requirement: Windows 被点名时恢复并置前客户端窗口
桌面客户端在 Windows 收到匹配提醒条件的求助且当前非勿扰时 MUST 恢复主窗口（隐藏到托盘则显示、最小化则还原）并主动置前，不得依赖其他进程让出前台。置前 MUST 至少包含：将主窗口临时设为置顶再恢复非置顶以抬到普通窗口上方、调用 `SetForegroundWindow`、若仍不是前台窗口则调用 `FlashWindow` 闪烁任务栏兜底。该过程 MUST NOT 改变窗口原有的最大化状态，且 MUST NOT 在 `dnd`（勿扰）状态下触发。非 Windows 平台 MUST 保持既有 `Show` + `UnMinimise` 行为不变。

#### Scenario: 窗口隐藏到托盘时被点名
- **WHEN** Windows 客户端窗口已关闭并隐藏到托盘（进程驻留），收到同事对自己的点名求助且当前非勿扰
- **THEN** 主窗口重新显示并置前到其他普通窗口之上，页面展示求助横幅与「我来开」「已开门」按钮，不出现黑色控制台窗口

#### Scenario: 窗口最小化或被其他窗口遮挡时被点名
- **WHEN** Windows 客户端窗口处于最小化，或位于其他全屏/普通窗口之后，收到匹配的求助
- **THEN** 客户端还原并置前主窗口，使其页面可见；若系统拒绝切换前台焦点，则任务栏图标闪烁提示

#### Scenario: 最大化与勿扰状态保持
- **WHEN** 客户端主窗口当前为最大化状态时收到点名求助；或客户端当前手动状态为 `dnd`
- **THEN** 最大化窗口恢复显示后仍保持最大化，不被取消最大化；`dnd` 状态下不置前窗口、不响铃、不发系统通知
