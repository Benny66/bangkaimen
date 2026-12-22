## ADDED Requirements

### Requirement: WebSocket 首帧鉴权与连接角色
服务端 MUST 在 `/ws` 提供 WebSocket 升级。连接建立后客户端 MUST 在 5 秒内发送首帧 `{"type":"auth","data":{"token":"...","client":"h5"|"desktop"}}`（桌面客户端可附带 `screen_locked` 与 `manual_status`）。鉴权失败或超时 MUST 先发送 `error` 帧再以 4001 关闭；同一成员的新桌面连接 MUST 替换旧桌面连接，旧连接以 4002 关闭。同一成员的 H5 连接允许多个并存。

#### Scenario: 首帧鉴权成功
- **WHEN** 客户端在连接后 3 秒内发送有效令牌的 `auth` 帧，`client` 为 `h5`
- **THEN** 服务端完成鉴权并立即发送 `snapshot` 帧，连接进入已认证状态

#### Scenario: 鉴权超时或令牌无效
- **WHEN** 连接 5 秒内未发送 `auth` 帧，或令牌无效/已过期
- **THEN** 服务端发送 `error` 帧（超时错误码为 `AUTH_TIMEOUT`，无效令牌为 `UNAUTHORIZED`），随后以关闭码 4001 关闭连接

#### Scenario: 桌面连接被新连接替换
- **WHEN** 成员 `benny` 已有桌面连接 A，又建立并鉴权桌面连接 B
- **THEN** 服务端保留 B，向 A 发送 `error`（错误码 `REPLACED`）并以 4002 关闭 A，不把成员状态误判为离线

#### Scenario: 同一成员多 H5 连接
- **WHEN** 成员 `benny` 同时打开两个 H5 页面并完成鉴权
- **THEN** 两个连接都被保留，均能收到后续事件

### Requirement: 认证后快照与实时事件广播
鉴权通过后，服务端 MUST 发送一份 `snapshot`，至少包含 `me`、`members`、`active_requests`、`recent_requests`、`server_time`、`request_ttl_seconds`。此后成员名册、在线状态、求助单的任何变化 MUST 以事件广播给所有已认证连接：`presence.changed`（载荷为单个 `member`）、`request.created`（载荷为 `request`）、`request.updated`（载荷为 `request`）。事件 MUST 只在数据库事务提交或内存状态生效之后发送。

#### Scenario: 登录后立即得到完整快照
- **WHEN** 成员完成 WS 鉴权
- **THEN** 服务端在业务事件之前发送一份完整 `snapshot`，包含全部成员当前状态、尚未结束的求助单与最近 20 条已结束求助单

#### Scenario: 在线状态变化广播
- **WHEN** 成员 `kevin` 的桌面客户端从 `at_desk` 变为 `away`
- **THEN** 所有已认证连接都收到 `presence.changed`，其中 `kevin` 的 `presence` 为 `away`

#### Scenario: 求助变化广播
- **WHEN** 一条求助单被创建、接单、已开门、取消或超时
- **THEN** 所有已认证连接都收到对应的 `request.created` 或 `request.updated` 事件，载荷包含该求助单最新完整状态

#### Scenario: 重连后以快照覆盖本地旧状态
- **WHEN** 客户端断线期间服务端发生了状态变化，客户端重新鉴权成功
- **THEN** 客户端用新 `snapshot` 覆盖本地成员与求助状态，不保留断线前的过时活动求助

### Requirement: 在线状态由桌面连接、锁屏与手动状态聚合
服务端 MUST 为每个成员计算唯一 `presence`，取值只能是 `at_desk`、`away`、`dnd`、`offline`。计算规则：无桌面连接为 `offline`；有桌面连接且 `manual_status=dnd` 为 `dnd`；有桌面连接且 `manual_status=away` 或 `screen_locked=true` 为 `away`；其余为 `at_desk`。仅有 H5 连接不影响 `presence`。

#### Scenario: 在线未锁屏为在工位候选
- **WHEN** 成员桌面连接已鉴权，`screen_locked=false` 且 `manual_status=auto`
- **THEN** 该成员 `presence` 为 `at_desk`（界面文案为「可能在工位」）

#### Scenario: 锁屏变为暂离
- **WHEN** 处于 `at_desk` 的成员桌面客户端上报 `screen_locked=true`
- **THEN** 该成员 `presence` 变为 `away` 并广播

#### Scenario: 手动暂离与勿扰优先
- **WHEN** 成员桌面连接未锁屏，但 `manual_status=away` 或 `dnd`
- **THEN** `presence` 分别为 `away` 或 `dnd`；`dnd` 优先级高于锁屏状态

#### Scenario: 桌面断开立即离线
- **WHEN** 成员唯一的桌面连接断开或心跳超时被服务端关闭
- **THEN** 该成员 `presence` 变为 `offline` 并广播；其 H5 连接保持在线不影响该结果

#### Scenario: 新桌面连接覆盖旧状态
- **WHEN** 成员以新桌面连接替换旧连接，并上报 `screen_locked=false`、`manual_status=auto`
- **THEN** 服务端不因旧连接关闭而将其置为 `offline`，最终状态为 `at_desk`

### Requirement: 应用层心跳与超时判定
已认证客户端 MUST 每 15 秒发送一次 `{"type":"ping"}`，服务端 MUST 回复 `{"type":"pong"}` 并把该连接读超时重置为 45 秒。服务端在 45 秒内未收到任何消息 MUST 关闭连接；桌面连接关闭后按离线处理。H5 连接超时关闭后由前端自动重连并重新获取快照。

#### Scenario: 正常心跳保持连接
- **WHEN** 客户端每 15 秒发送 `ping`
- **THEN** 服务端每次回复 `pong`，连接在超过 45 秒后仍保持存活

#### Scenario: 心跳超时断开
- **WHEN** 桌面客户端静默超过 45 秒（断网或进程挂起）
- **THEN** 服务端关闭该连接并将成员置为 `offline`

#### Scenario: 非法帧不导致崩溃
- **WHEN** 已认证连接发送非 JSON 或未知 `type` 的帧，或发送超过 16KB 的帧
- **THEN** 非 JSON/未知类型返回错误码 `INVALID_MESSAGE` 的 `error` 帧并保持连接；超过 16KB 的帧以关闭码 1009 关闭该连接；进程不崩溃、其他连接不受影响