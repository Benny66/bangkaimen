## ADDED Requirements

### Requirement: H5 登录与会话保持
H5 MUST 提供登录页，输入英文名与共用口令，调用 `POST /api/auth/login`；成功后把令牌与成员信息保存到 `localStorage` 并进入主界面；刷新或再次打开页面时自动用已存令牌获取快照进入主界面；收到 401 时 MUST 清除本地令牌并回到登录页，提示重新登录。H5 MUST NOT 保存共用口令。

#### Scenario: 正确口令登录成功
- **WHEN** 用户在登录页输入 `benny` 与正确共用口令并提交
- **THEN** 页面调用登录接口，保存令牌与 `benny` 的成员信息，进入主界面并加载快照

#### Scenario: 登录失败提示
- **WHEN** 登录接口返回 401 `INVALID_CREDENTIALS`、400 `INVALID_NAME` 或 429 `RATE_LIMITED`
- **THEN** 登录页显示对应中文提示，不进入主界面，不保存令牌

#### Scenario: 刷新页面自动恢复会话
- **WHEN** 已登录用户刷新页面，本地存有未过期令牌
- **THEN** 页面自动加载快照并显示主界面，无需再次输入口令

#### Scenario: 令牌失效回登录页
- **WHEN** 任意受保护 REST 请求返回 401，或 WS 鉴权收到错误码 `UNAUTHORIZED` 并以 4001 关闭
- **THEN** H5 清除本地令牌与状态，回到登录页并提示「登录已过期，请重新登录」

### Requirement: 成员名册与在线状态展示
H5 主界面 MUST 展示所有成员的英文名、头像与在线状态。状态文案固定为：`at_desk`「可能在工位」、`away`「暂离」、`dnd`「勿扰」、`offline`「离线」。列表 MUST 按 `at_desk`、`away`、`dnd`、`offline` 顺序排列，同状态内按英文名升序；当前登录成员 MUST 标记「我」且不可被点名。头像 MUST 使用成员 `avatar_url`，加载失败时显示英文名首字母圆形兜底。

#### Scenario: 成员状态正确渲染与排序
- **WHEN** 快照包含 `benny(at_desk)`、`kevin(away)`、`lisa(offline)`、`tom(dnd)` 与当前成员 `me(at_desk)`
- **THEN** 列表顺序为 `at_desk` 成员、`tom`、`kevin`、`lisa`，每项显示规定文案与不同状态标识

#### Scenario: 当前成员不可点名
- **WHEN** 用户点击标记为「我」的成员卡片
- **THEN** 不发送求助请求，不出现可提交的求助弹层

#### Scenario: 头像缺失显示首字母
- **WHEN** 成员 `kevin` 的头像 URL 返回 404
- **THEN** 该成员卡片显示字母 `K` 的圆形兜底头像，其他成员布局不跳动

### Requirement: 一键喊全员与点名求助
H5 MUST 提供醒目的「一键喊全员开门」按钮和点击成员发起点名求助。发起前可选择预设消息（默认「我在门外，帮我开一下门」，另有两条预设，也允许输入不超过 80 字的自定义消息）。当存在本人进行中的求助时，发起入口 MUST 禁用并展示进行中卡片。点名 `offline` 或 `dnd` 成员时 MUST 先二次确认并提示「对方当前离线/勿扰，可能收不到或看不到提醒」。创建返回 409 `ACTIVE_REQUEST_EXISTS` 时 MUST 刷新快照并展示进行中卡片。

#### Scenario: 一键喊全员成功
- **WHEN** 用户点击「一键喊全员开门」且当前无进行中求助、WS 已连接
- **THEN** H5 调用创建接口 `scope=all`，成功后显示进行中卡片，状态为「已发送，等待回应」，并显示剩余倒计时

#### Scenario: 点名在线成员
- **WHEN** 用户点击处于 `at_desk` 的成员 `kevin`
- **THEN** H5 调用创建接口 `scope=member`、`target_member_id=kevin.id`，成功后展示点名进行中卡片

#### Scenario: 点名离线或勿扰成员需确认
- **WHEN** 用户点击 `offline` 或 `dnd` 成员
- **THEN** H5 先显示确认弹层说明可能收不到提醒；取消则不请求，确认后才调用创建接口

#### Scenario: 已有进行中求助时禁止重复发起
- **WHEN** 当前用户存在 `pending` 或 `accepted` 求助
- **THEN** 全员与成员卡片点击均不发起新请求；若服务端仍返回 409 `ACTIVE_REQUEST_EXISTS`，H5 刷新快照并展示当前进行中求助

#### Scenario: 自定义消息超长即时拦截
- **WHEN** 用户在消息输入框输入超过 80 个字符
- **THEN** 输入被限制或提交前提示「最多 80 个字」，不发送超长请求

### Requirement: 进行中求助与实时反馈
H5 MUST 在活动求助卡片上实时展示状态：`pending`「已发送，等待回应」、`accepted`「{accepted_by_name} 正在过来」、`opened`「{opened_by_name} 已开门」、`cancelled`「已取消」、`expired`「已超时，可重新发送」。卡片 MUST 显示按 `expires_at` 计算的剩余秒数倒计时；`pending`/`accepted` 时发起人可点击「取消求助」调用取消接口。H5 MUST 通过 WebSocket 实时更新成员状态与求助状态；WS 断开时 MUST 显示「连接已断开，正在重连」并禁用发起按钮，重连成功后重新拉取快照恢复。最近记录 MUST 展示最新 10 条已结束求助的发起人、目标/全员、结果与时间。

#### Scenario: 有人接单实时反馈
- **WHEN** 进行中求助为 `pending`，WS 收到 `request.updated` 且 `status=accepted`、`accepted_by_name=张三`
- **THEN** 进行中卡片立即更新为「张三 正在过来」，无需刷新页面

#### Scenario: 已开门结束流程
- **WHEN** WS 收到该求助单 `status=opened`、`opened_by_name=张三`
- **THEN** 卡片显示「张三 已开门」，倒计时与取消按钮消失，发起入口恢复可用

#### Scenario: 超时展示
- **WHEN** WS 收到该求助单 `status=expired`，或倒计时归零后从快照确认已过期
- **THEN** 卡片显示「已超时，可重新发送」，发起入口恢复可用

#### Scenario: 发起人取消求助
- **WHEN** 用户在 `pending` 或 `accepted` 状态点击「取消求助」
- **THEN** H5 调用取消接口，成功后卡片显示「已取消」并恢复发起入口；接口返回 403/409 时按错误提示并刷新快照

#### Scenario: 断线提示与恢复
- **WHEN** H5 的 WebSocket 断开
- **THEN** 顶部显示重连状态条，全员与成员发起操作被禁用；重连鉴权成功后显示新快照并恢复操作

#### Scenario: 最近记录展示
- **WHEN** 快照包含 12 条已结束求助记录
- **THEN** 最近记录区域按时间倒序展示最新 10 条，每条包含发起人英文名、目标英文名或「全员」、结果文案与时间

### Requirement: 手机端布局与微信内置浏览器可用
H5 MUST 为移动优先布局，在 360–430px 宽度下无横向滚动，核心操作（一键喊全员、成员卡片、取消按钮）可单手触达且触控区域高度不小于 44px。页面 MUST 能在微信/企业微信内置浏览器中完成登录、发起求助与状态更新的完整流程（不依赖浏览器扩展或自动播放音频）。

#### Scenario: 窄屏无横向滚动
- **WHEN** 以 360px 宽度打开主界面
- **THEN** 页面内容不超出视口宽度，成员列表与按钮不重叠、不截断关键文案

#### Scenario: 微信内置浏览器完成求助
- **WHEN** 在微信内置浏览器打开 `https://door.example.com`，登录后发起一次点名求助
- **THEN** 能正常登录、显示成员状态、发起求助并在收到服务端事件后更新为接单/已开门状态，不依赖页面音频播放