## ADDED Requirements

### Requirement: 创建求助支持全员广播与点名
服务端 MUST 提供 `POST /api/requests`，请求体 `{scope: "all" | "member", target_member_id?: number, message?: string}`。`message` 去除首尾空白后最长 80 个字符，空值使用默认文案「我在门外，帮我开一下门」。`scope=member` 时 `target_member_id` MUST 指向已存在的其他成员；`scope=all` 时忽略目标。成功返回 201 与状态为 `pending` 的求助单，并广播 `request.created`。

#### Scenario: 全员广播且存在在线桌面客户端
- **WHEN** 至少有一个成员的桌面客户端已连接，`benny` 调用 `POST /api/requests` 且 `scope=all`
- **THEN** 服务端创建 `scope=all`、`status=pending` 的求助单并返回 201，`target_member_id` 为空，`expires_at = created_at + request_ttl_seconds`

#### Scenario: 全员广播但无人有桌面客户端
- **WHEN** 所有成员都没有桌面连接（仅 H5 连接或全部离线），`benny` 发起 `scope=all`
- **THEN** 服务端返回 409，错误码 `NO_ONLINE_MEMBERS`，不创建求助单

#### Scenario: 点名求助在线成员
- **WHEN** `benny` 指定 `kevin` 的成员 ID 发起 `scope=member`，`kevin` 已有桌面连接
- **THEN** 服务端创建 `target_member_id=kevin`、`status=pending` 的求助单并返回 201

#### Scenario: 点名求助离线成员
- **WHEN** `benny` 指定当前 `offline`（或无桌面连接）的 `kevin` 发起 `scope=member`
- **THEN** 服务端仍创建求助单并返回 201；不会伪造送达状态，`kevin` 的桌面客户端在过期前重连并收到快照时，把该活动求助视为待处理提醒

#### Scenario: 点名目标非法
- **WHEN** `scope=member` 但 `target_member_id` 缺失、指向自己或指向不存在的成员
- **THEN** 缺失或指向自己返回 400 `INVALID_TARGET`，不存在返回 404 `MEMBER_NOT_FOUND`，均不创建求助单

#### Scenario: 自定消息超长
- **WHEN** `message` 去空白后超过 80 个字符
- **THEN** 服务端返回 400，错误码 `MESSAGE_TOO_LONG`，不创建求助单

### Requirement: 同一发起人同时只能有一个进行中求助
若发起人已存在 `pending` 或 `accepted` 且尚未过期的求助单，服务端 MUST 拒绝其再次创建，返回 409 `ACTIVE_REQUEST_EXISTS`；原求助单结束后（`opened`/`cancelled`/`expired`）允许再次创建。每个成员每 60 秒最多创建 5 次求助，超出返回 429 `RATE_LIMITED`。

#### Scenario: 已有活动求助时重复创建
- **WHEN** `benny` 的求助单仍为 `pending` 或 `accepted`，再次调用 `POST /api/requests`
- **THEN** 服务端返回 409 `ACTIVE_REQUEST_EXISTS`，数据库不新增记录，原求助单不变

#### Scenario: 终态后允许再次创建
- **WHEN** `benny` 上一条求助单已 `opened`、`cancelled` 或 `expired`
- **THEN** 下一次创建成功返回 201

#### Scenario: 创建过于频繁
- **WHEN** 同一成员在 60 秒内第 6 次成功进入创建流程（含超时后反复重发）
- **THEN** 服务端返回 429 `RATE_LIMITED`，不创建新求助单

### Requirement: 接单、已开门与取消的权限和状态机
服务端 MUST 提供 `POST /api/requests/{id}/accept`、`POST /api/requests/{id}/open`、`POST /api/requests/{id}/cancel`。`scope=member` 时只有目标成员可 `accept` 或 `open`，`scope=all` 时任何非发起成员均可 `accept` 或 `open`；发起人执行 `accept`/`open` 一律 403 `FORBIDDEN`。只有发起人可 `cancel`，其他成员 403 `FORBIDDEN`。求助单状态只允许：`pending → accepted → opened`、`pending → opened`、`pending/accepted → cancelled`、`pending/accepted → expired`。

#### Scenario: 点名求助只有目标可接单
- **WHEN** `benny` 点名 `kevin` 的求助单为 `pending`，`kevin` 调用 `accept`
- **THEN** 状态变为 `accepted`，记录 `accepted_by=kevin` 与 `accepted_at`，广播 `request.updated`；其他成员调用 `accept` 返回 403 `FORBIDDEN`

#### Scenario: 全员广播可由任意非发起人接单
- **WHEN** `benny` 的全员求助为 `pending`，`kevin` 调用 `accept`
- **THEN** 状态变为 `accepted`，`accepted_by=kevin`；`benny` 自己调用 `accept` 返回 403

#### Scenario: 重复接单幂等与冲突
- **WHEN** `kevin` 已接单后再次调用 `accept`；或 `lisa` 在 `kevin` 接单后调用 `accept`
- **THEN** 前者返回 200 且状态不变、不重复广播；后者返回 409 `ALREADY_ACCEPTED`

#### Scenario: 直接点已开门
- **WHEN** 有权限的成员对 `pending` 或 `accepted` 的求助单调用 `open`
- **THEN** 状态变为 `opened`，记录 `opened_by` 与 `opened_at`，广播 `request.updated`；对已 `opened` 的求助单再次调用返回 200 且不重复广播

#### Scenario: 取消求助
- **WHEN** 发起人对 `pending` 或 `accepted` 的求助单调用 `cancel`
- **THEN** 状态变为 `cancelled`，记录 `cancelled_at`，广播 `request.updated`；非发起人调用返回 403；对 `opened`/`expired` 调用返回 409 `INVALID_STATE`

#### Scenario: 终态后不能再接单或开门
- **WHEN** 求助单已 `cancelled` 或 `expired`，任何成员调用 `accept` 或 `open`
- **THEN** 服务端返回 409 `INVALID_STATE`，状态不变

#### Scenario: 不存在的求助单
- **WHEN** 调用任意动作接口但路径中的求助单 ID 不存在
- **THEN** 服务端返回 404 `REQUEST_NOT_FOUND`

### Requirement: 求助单超时与历史记录
服务端 MUST 按 `config.yaml` 的 `door.request_ttl`（默认 120 秒，合法范围 30–600 秒）为新建求助单设置 `expires_at`。后台任务 MUST 至少每秒检查一次，将已到期的 `pending`/`accepted` 求助单置为 `expired` 并广播 `request.updated`。快照 MUST 包含全部未结束求助（`active_requests`）与最近 20 条已结束求助（`recent_requests`，按创建时间倒序）。超过 7 天的求助记录 MUST 被定期清理。

#### Scenario: 到期自动过期
- **WHEN** 求助单到达 `expires_at` 时仍为 `pending` 或 `accepted`
- **THEN** 服务端把状态更新为 `expired`、记录 `expired_at` 并广播 `request.updated`

#### Scenario: 过期后发送新求助
- **WHEN** 上一条求助单刚过期，发起人创建新求助
- **THEN** 新求助创建成功，且快照的 `active_requests` 不再包含已过期的那条

#### Scenario: 快照区分进行中与历史
- **WHEN** 客户端收到快照，且数据库中存在 3 条活动求助、25 条已结束求助
- **THEN** `active_requests` 包含这 3 条，`recent_requests` 只包含最近 20 条已结束求助

#### Scenario: 清理 7 天前记录
- **WHEN** 后台清理任务运行时存在 `created_at` 早于 7 天前的终态求助单
- **THEN** 这些记录被删除，未结束的求助单不受影响

### Requirement: 统一 REST 错误信封与状态码口径
REST 接口失败时 MUST 返回 JSON `{"error":{"code":"<业务码>","message":"<中文提示>"}}`，并配合对应 HTTP 状态码：参数/业务校验失败用 400、未登录或登录失败用 401、无权限用 403、资源不存在用 404、状态冲突用 409、限流用 429、服务端异常用 500。业务码 MUST 使用大写蛇形常量，`message` MUST 非空且为中文。

#### Scenario: 错误响应结构稳定
- **WHEN** 任意 REST 接口返回 4xx 或 500
- **THEN** 响应体含且仅含 `error.code` 与 `error.message` 两个必需字段，`Content-Type` 为 `application/json`

#### Scenario: 未捕获异常不泄露内部细节
- **WHEN** 服务端处理请求时发生数据库错误等内部异常
- **THEN** 返回 500，错误码 `INTERNAL`，`message` 为「服务暂时不可用」，响应不包含 SQL、文件路径或堆栈