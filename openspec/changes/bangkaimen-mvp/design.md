## Context

- 现有仓库 `bangkaimeng` 是已实例化的 Wails v3 桌面基座：已具备托盘、单实例、系统通知服务、日志、配置、SQLite、前端 Vue3 + Element Plus 与架构护栏；根包是桌面客户端入口。仓库内另有脚手架自身的在途变更 `openspec/changes/wails-v3-ai-base`（65/75），本变更不改动它，两者并存。
- 目标场景：外包同学没有办公室玻璃门门禁卡，出门回来需要在微信群/企微群里喊同事开门。系统只做「通知有卡同事来人工刷卡」，不接门禁硬件。
- 用户已拍板口径：**共用口令 + 英文名**登录；头像按**指定路径拼接英文名**显示。
- 推断口径（待用户在闸门确认）：客户端先做 Windows + macOS；求助默认 120 秒过期；不做自动开门，仅预留事件类型；历史仅保留最近记录，不做考勤。

## Goals / Non-Goals

**Goals:**

- 手机 H5：英文名 + 共用口令登录；看谁「可能在工位 / 暂离 / 勿扰 / 离线」；点名或一键喊全员；实时看到有人接单、已开门、超时，可取消。
- 桌面客户端 `bangkaimen`：登录后常驻连接；按锁屏状态 + 手动状态上报在岗状态；被点名或全员求助时响铃、系统通知、恢复窗口并显示横幅，可点「我来开」「已开门」；主界面展示与 H5 相同的成员与求助信息。
- 服务端：`door.example.com` 上一个 Go 单二进制 + SQLite，提供 REST、WebSocket、内嵌 H5 与头像静态目录；用最少的依赖和可测的方式实现。
- 统一协议与冒烟脚本，能一条命令验证「登录 → 在线状态 → 求助 → 接单 → 已开门 / 超时 / 取消」。

**Non-Goals:**

- 不接门禁控制器、不做远程自动开门、不做门禁卡模拟或任何物理开门控制。
- 不做企业微信/微信 OAuth 自动登录（后续可替换登录入口，不影响其他模块）；不做聊天、群聊、图片/语音消息。
- 不做考勤统计、长期行为分析、屏幕内容采集或截图；只判断锁屏布尔值。
- 不做公开注册、多租户、多办公室、多服务器集群；不做 H5 在微信内被系统杀掉后的消息推送。
- 不迁移或重构现有 Wails v3 基座，不修改 `openspec/changes/wails-v3-ai-base`、`_example/` 与既有护栏契约。

## Decisions

### D1. 目录布局：根目录保留桌面客户端，新增三条独立线

```text
bangkaimeng/
├── main.go / app.go / internal/...     # 桌面客户端（现有 Wails v3）新增 internal/door/
├── pkg/protocol/                       # 三端共享 DTO、枚举、错误码、WS 帧、头像拼接、英文名校验
├── server/
│   ├── cmd/server/main.go              # 服务端 main（同一 Go module，import bangkaimeng/pkg/protocol）
│   └── internal/{config,auth,store,hub,httpapi,webui}/
├── h5/                                 # Vue3 + Vite + TS 手机 H5，构建输出到 server/internal/webui/dist
├── deploy/                             # env 样例、systemd、Caddyfile
└── scripts/smoke-door.sh
```

- 不把 Wails 客户端移到子目录：避免破坏现有 Makefile、Wails Taskfile、护栏与 CI。
- 服务端使用独立 `server/internal/*`，不复用客户端 `internal/model` 与 SQLite，避免把客户端数据库模型和迁移绑到服务端。
- `pkg/protocol` 是跨端唯一真相；H5 侧 `h5/src/protocol.ts` 镜像类型与常量，由一条 Go 测试校验关键枚举/事件名/错误码与 TS 文件一致（防止漂移）。

### D2. 身份：共用口令 + 英文名，首次登录自动建成员

- 不设管理员、邀请码、注册接口。`POST /api/auth/login` 接收 `english_name`、`password`。
- 英文名规范化：`TrimSpace` → `ToLower`；正则 `^[a-z][a-z0-9_-]{1,23}$`（2–24 位，首字符为字母）。英文名同时是显示名、成员唯一键与头像文件名，禁止中文与路径字符。
- 共用口令从 `BANG_SHARED_PASSWORD` 读取，进程启动必填；常量时间比较；不写库、不进日志、不返回前端。
- 首次用新英文名 + 正确口令登录时自动创建成员；之后复用同一成员 ID。
- 令牌：HMAC-SHA256 签名的无状态 token，载荷 `{mid, name, exp}`，默认有效期 30 天；HMAC 密钥 = `SHA256("bangkaimen-session:" + sharedPassword)`。改口令即旧令牌全部失效。客户端与 H5 均只在本地存 token，不存口令。
- 范围：同一时刻 H5 与桌面客户端可各自登录同一成员；共用口令意味着知道口令者可冒用任意英文名，这是用户明确选择的简化模型，需在 README 与设置页说明。
- 为什么不用 WeCom OAuth：需要企业微信管理员配置自建应用、Secret、可信域名，MVP 不依赖；登录接口独立，后续可平滑替换。

### D3. 头像：`基础路径 + 英文名 + 扩展名`

- 配置：
  - `BANG_AVATAR_BASE_URL` 默认 `/avatars/`，规范化确保以 `/` 结尾；
  - `BANG_AVATAR_EXT` 默认 `png`，只允许小写字母与数字（如 `png`/`jpg`/`webp`），不带点；
  - `BANG_AVATAR_DIR` 默认 `./avatars`。
- `avatar_url = base + url.PathEscape(english_name) + "." + ext`：
  - 相对 base（如 `/avatars/`）→ 返回 `/avatars/benny.png`，服务端把 `BANG_AVATAR_DIR` 挂到 `/avatars/`（`http.StripPrefix` + `http.FileServer`，不列目录，设置 `Cache-Control: no-cache` 便于替换头像）；
  - 绝对 base（如 `https://cdn.example.com/avatars/`）→ 直接拼成绝对 URL，服务端不挂本地目录。
- 客户端相对 URL 解析：H5 与页面同源直接用；桌面客户端以 `server_url` 的 scheme+host 解析相对路径。
- 缺失/加载失败：H5 与桌面客户端的头像组件用 `onerror` 切到首字母圆形兜底（首字母大写 + 由英文名哈希出的稳定底色），不给破图。
- 头像更新：替换磁盘文件即可；不做上传接口，不做头像管理页面。

### D4. 在线状态：锁屏 + 手动状态聚合，不夸大成“确定在工位”

- 状态枚举与文案：
  - `at_desk` → 「可能在工位」（桌面连接在线 + 未锁屏 + 手动状态 `auto`）
  - `away` → 「暂离」（在线 + 锁屏，或手动 `away`）
  - `dnd` → 「勿扰」（在线 + 手动 `dnd`，优先级最高）
  - `offline` → 「离线」（无桌面连接）
- 桌面 WS 才影响在线状态；H5 WS 仅接收事件。每个成员只保留最新一个桌面连接（旧连接 4002 关闭并提示“已在其他设备登录”，避免旧连接把状态改回离线）。
- 锁屏检测：
  - macOS：cgo 调 CoreGraphics `CGSessionCopyCurrentDictionary` 读取 `CGSSessionScreenIsLocked`（Wails macOS 本身依赖 cgo）；
  - Windows：`wtsapi32.dll` 查询当前会话状态（`WTSQuerySessionInformationW` / 会话锁屏标志），实现前在该平台做小验证，确认锁定与解锁的返回值；
  - 接口：`type LockDetector interface { Locked() (bool, error) }`，客户端每 5 秒轮询，变化才上报；失败保留上一次值并限频记日志；
  - 未实现平台仅记日志并按未锁屏上报，用户可手动暂离/勿扰。
- 心跳：客户端 15 秒 `ping`，服务端回 `pong` 并将读超时重置为 45 秒；45 秒无消息断开并置 `offline`。
- 为什么不用空闲时长/摄像头/网络探测：隐私侵入大且不稳定；锁屏是桌面上获取成本最低、可解释性最强的信号，因此文案保留「可能」。

### D5. WebSocket 协议与连接生命周期

- 单端点 `/ws`，首帧鉴权：`{"type":"auth","data":{"token":"...","client":"h5"|"desktop","screen_locked":false,"manual_status":"auto"}}`，5 秒超时；失败回 `error` 帧后关闭 4001。
- 帧统一 `{"type":"...","data":{...}}`；单帧上限 16KB。客户端→服务端：`auth`、`client_state`（仅桌面，`screen_locked` + `manual_status`）、`ping`。服务端→客户端：`snapshot`、`presence.changed`、`request.created`、`request.updated`、`pong`、`error`。
- 鉴权后立即发 `snapshot`：`{me, members, active_requests, recent_requests, server_time, request_ttl_seconds}`。所有事件广播给全部已认证连接；桌面是否提醒由客户端按 `scope/target/requester/dnd` 决定，保证客户端能展示与 H5 相同的全部信息。
- 连接实现：`github.com/coder/websocket`（已在 `go.mod` 中为 indirect，提升为直接依赖并在 `deps.yaml` 登记）；每连接一个读协程 + 一个写协程 + 有界发送队列；队列满则断开慢消费者，避免阻塞 Hub。
- 重连：H5 与客户端均指数退避（约 1s 起，上限 30s，带抖动）；重连后重新鉴权并用快照覆盖本地状态。H5 `visibilitychange` 回前台时主动检查连接并刷新快照。

### D6. 求助单状态机与路由规则

- 模型 `door_requests` 关键字段：`id`、`requester_id`、`scope(all|member)`、`target_member_id`（可空）、`message`、`status(pending|accepted|opened|cancelled|expired)`、`accepted_by`/`accepted_at`、`opened_by`/`opened_at`、`cancelled_at`、`expired_at`、`created_at`、`expires_at`。`members` 表：`id`、`english_name`（唯一）、`created_at`、`updated_at`。
- 错误码清单（`pkg/protocol` 唯一真相）：`INVALID_REQUEST`、`INVALID_NAME`、`INVALID_TARGET`、`MESSAGE_TOO_LONG`、`INVALID_CREDENTIALS`、`UNAUTHORIZED`、`FORBIDDEN`、`MEMBER_NOT_FOUND`、`REQUEST_NOT_FOUND`、`ACTIVE_REQUEST_EXISTS`、`NO_ONLINE_MEMBERS`、`ALREADY_ACCEPTED`、`INVALID_STATE`、`PAYLOAD_TOO_LARGE`、`RATE_LIMITED`、`INTERNAL`；WS 另有 `AUTH_TIMEOUT`、`INVALID_MESSAGE`、`REPLACED`。
- 创建 `POST /api/requests`：
  - `message` 去空白，空则默认「我在门外，帮我开一下门」；按 rune 计 ≤ 80；超出 400 `MESSAGE_TOO_LONG`。
  - `scope=all`：忽略 target；若当前没有任何桌面连接（所有成员 `offline`）→ 409 `NO_ONLINE_MEMBERS`，不落库。有桌面连接即创建（包括 `away`/`dnd`，客户端自行决定是否响铃）。
  - `scope=member`：`target_member_id` 必填且不为自己 → 否则 400 `INVALID_TARGET`；成员不存在 → 404 `MEMBER_NOT_FOUND`；目标离线也允许创建，客户端重连后由快照补提醒。
  - 单活跃：同一 requester 存在 `pending`/`accepted` 且未过期 → 409 `ACTIVE_REQUEST_EXISTS`。先查活跃再做限流；限流 5 次/60 秒/成员 → 429 `RATE_LIMITED`。
  - `expires_at = now + BANG_REQUEST_TTL`（默认 120s，合法 30–600s）。
- 动作：
  - `accept`：`scope=member` 仅 target；`scope=all` 任意非 requester；requester 一律 403 `FORBIDDEN`。`pending → accepted`；同 actor 重复调用 200 幂等；已被他人接单 409 `ALREADY_ACCEPTED`；终态 409 `INVALID_STATE`。
  - `open`：权限同 accept；允许从 `pending` 或 `accepted` 直接进入 `opened`；已 `opened` 再调用 200 幂等且不重复广播；`cancelled`/`expired` → 409 `INVALID_STATE`。
  - `cancel`：仅 requester；`pending`/`accepted → cancelled`；已 `cancelled` 再调用 200 幂等；`opened`/`expired` → 409 `INVALID_STATE`。
  - 所有状态迁移在进程内互斥锁 + DB 条件更新中完成（单进程部署），提交成功后再广播 `request.updated`，避免“先广播后回滚”。
- 过期与清理：后台 1 秒 ticker 扫描 `pending`/`accepted` 且 `expires_at <= now` → 置 `expired` 并广播；服务重启后首轮扫描补处理。历史：快照 `active_requests`（全部未结束）+ `recent_requests`（最近 20 条终态）；每小时清理 7 天前终态记录。`GET /api/requests?limit=20` 返回最近记录（受鉴权保护）。
- 历史/通知顺序：DB 提交 → 更新内存状态 → 广播；H5 收到事件更新；客户端收到后按规则提醒或停铃。

### D7. 提醒行为：桌面客户端是“报警终端”，H5 是“发起与进度面板”

- 桌面客户端提醒条件：`scope=all` 或 `target_member_id == 自己`，且 `requester_id != 自己`，且当前非 `dnd`。提醒动作：内嵌提示音立即播放并每 10 秒重复、系统通知一次（复用 Wails `notifications` 服务）、恢复/置前主窗口、顶部醒目横幅 + 「我来开」「已开门」。终态或快照中该活动求助消失即停铃并清横幅。
- 免打扰：`dnd` 时完全不响铃、不发系统通知、不置前窗口，只在列表/横幅数据更新；`away`/锁屏仍提醒（可能人在远处但能看到通知）。
- 重连快照里的活动求助：若匹配提醒条件且当前非 `dnd`，按同一套提醒启动（客户端按 request id 去重，避免多个定时器）。
- 主界面不做发起/取消入口（发起在手机 H5）；客户端展示与 H5 相同的成员状态、当前求助、最近 10 条历史；对无权限的请求只展示信息，不显示接单/开门按钮。
- 为什么不用独立置顶小窗：Wails v3 beta 多窗口 API 与平台行为还需额外验证；MVP 先“恢复主窗口 + 横幅 + 系统通知 + 声音”，满足可用性，后续可迭代为置顶小窗。

### D8. 服务端形态、配置与安全

- 单二进制：H5 构建产物落在 `server/internal/webui/dist` 由 `//go:embed all:dist` 嵌入；仓库保留一个占位 `index.html` 以便未构建 H5 时 `go build ./server/...` 也能通过，真实构建覆盖之（构建产物忽略入库）。
- 路由：`GET /healthz`（公开）、`POST /api/auth/login`（公开，按 IP 10 次/分钟限流）、其余 `/api/*` 走 Bearer 鉴权；`/ws` 走首帧鉴权；`/avatars/` 头像静态（越界/目录一律 404）；其余 GET 回退 `index.html`。JSON 请求体上限 64KB，超限返回 413 `PAYLOAD_TOO_LARGE`。
- 错误信封固定 `{"error":{"code":"UPPER_SNAKE","message":"中文"}}`；HTTP 状态码映射：400 参数/业务校验、401 未登录或凭据错误、403 无权限、404 资源不存在、409 状态冲突、413 请求体过大、429 限流、500 内部错误；500 不泄露内部细节。H5 对 401 清登录态，对 409 刷新快照。
- WS 协议错误：未在 5 秒内发 `auth` → `error`（`AUTH_TIMEOUT`）+ 关闭 4001；令牌无效 → `error`（`UNAUTHORIZED`）+ 关闭 4001；桌面连接被替换 → `error`（`REPLACED`）+ 关闭 4002；非 JSON/未知 `type` → `error`（`INVALID_MESSAGE`）但保持连接；单帧超 16KB → 关闭 1009。
- 安全：共用口令/令牌不进日志（Authorization、query token 不记录）；头像目录不列目录、不允许 `..` 逃逸；无公开注册；`GET /api/requests` 等全部鉴权。H5 与 API 同源，减少 CORS；开发态 Vite 代理 `/api`、`/ws`。
- 部署：`deploy/Caddyfile` 反代 `door.example.com → 127.0.0.1:8080`（Caddy 自动处理 TLS 与 WebSocket）；systemd 用独立用户 + `EnvironmentFile`；`deploy/bangkaimen.env.example` 只放占位符。`door.example.com` 目前无 DNS 记录，上线前必须补 A/AAAA 与 TLS，属于运维前置，不在代码任务内实际执行。

### D9. 桌面客户端接入现有基座的方式

- 新增 `internal/door` 包：`controller.go`（登录、配置、连接状态、快照与事件、动作调用、提醒调度）、`ws.go`（连接/心跳/重连）、`presence.go` + `presence_darwin.go` + `presence_windows.go`、`notify.go`（声音/系统通知/置顶横幅调度）。
- `app.go` 只做薄绑定：`DoorLogin`、`DoorLogout`、`GetDoorState`、`DoorSetManualStatus`、`DoorAcceptRequest`、`DoorOpenRequest`、`DoorSetNotifyPrefs` 等；`app.go` 仍不 import 数据库/网络底层细节，保持 `internal/guard` 分层护栏通过。
- `internal/config` 新增字段（JSON snake_case）：`door_server_url`、`door_token`、`door_english_name`、`door_manual_status`、`door_notify_sound`、`door_notify_system`；不新增口令字段。默认 `door_server_url=https://door.example.com`。
- 前端新增 `DoorDashboard.vue`、`DoorLogin.vue`（或设置页内嵌）、头像组件与 `door` store；Wails 事件 `door:state`、`door:connection`、`door:error` 遵循 `<domain>:<action>`；前端 `lib/door.ts` 镜像事件/状态类型，避免散落字符串。
- 收到提醒时调用现有 `App.restoreWindow` 的等价路径（复用 `restoreWindow()`）；系统通知复用已注册的 `notifications.NotificationService`。音频用内嵌资源（`go:embed`），失败只记日志，不影响横幅。
- 不新增 Go 依赖（HTTP 用标准库，WS 复用 coder/websocket，锁屏用 cgo/系统调用）；前端不新增 UI 库。

### D10. 验证策略

- 逻辑层：`pkg/protocol`、`server/internal/{config,auth,store,hub,httpapi}` 单测；用 `httptest` + 真实 WS 连接做集成测试（登录、presence、广播/点名、接单/开门、取消、超时、权限、限流、错误信封）。
- 跨端闭环：`scripts/smoke-door.sh` 构建 H5 + 服务端 → 临时端口/临时 DB/短 TTL 启动 → REST + 两个 WS 客户端（模拟桌面与 H5）跑完整链路并断言；不依赖外网与真实域名。
- 客户端：`internal/door` 状态机/提醒条件单测；macOS 本机实跑锁屏检测、系统通知、声音、接单/开门；Windows 锁屏与通知列入人工确认项（当前为 macOS 环境）。
- 前端：H5 `vue-tsc + vite build`；桌面 `npm run typecheck` + ESLint；H5 移动端交互（360–430px、微信内置浏览器）与桌面视觉走查列入人工清单。
- 验收结论按流水线证据契约记录；未实际验证的 Windows/微信真机/真实域名部署不得声称通过。

### D11. 实现批次（每批一个主文件，≤12 条）

1. **批次 1 契约与身份地基**：`pkg/protocol`、`deps.yaml`、`server/internal/config`、`server/internal/auth`（4 条）。
2. **批次 2 服务端与 Hub**：`server/internal/store`、`hub`、`httpapi`、`server/cmd/server`（8 条）。
3. **批次 3 H5**：`h5/src/App.vue` 与 `h5/src/lib/*`（4 条）。
4. **批次 4 桌面客户端**：`internal/door/*`、`internal/config`、`app.go`、`frontend/src/views/Door*.vue`（7 条）。
5. **批次 5 联调与部署**：`scripts/smoke-door.sh`、`Makefile`、`deploy/*`、文档、全量验收（4 条）。

## Risks / Trade-offs

- **共用口令可冒用英文名**：知道口令即可用任意名字登录、以别人名义发求助。用户已明确选择此模型；缓解：只在小团队内口头/私聊分发口令，定期更换（更换后所有会话自动失效），不在仓库写入真实口令。
- **锁屏 ≠ 人不在工位**：锁屏可能只是短暂锁屏，未锁屏也可能人已离开。采用「可能在工位」文案并允许手动暂离/勿扰；不承诺精确定位。
- **Windows 锁屏检测与系统通知无本机环境**：当前开发机是 macOS，Windows 的 WTS 检测和通知弹出只能编译验证 + 列为人工确认；实现时先在 Windows 实机验证会话状态返回值再定稿。
- **H5 在微信内置浏览器后台会被挂起**：WebSocket 在切后台/锁屏后可能断开，无法保证像 App 一样实时；重连后靠快照恢复。提醒终端放在桌面客户端，H5 只负责发起和前台查看。
- **无推送/无历史深挖**：求助 120 秒过期、历史最近 20 条/7 天清理；适合临时开门，不适合作为长期记录系统。
- **异步通知时序**：先提交 DB 再广播；客户端动作冲突返回 409 并以快照为准，避免竞态卡死。
- **现有基座文档与状态不一致**：README 仍描述 Wails v2，且 `wails-v3-ai-base` 未收尾；本变更不动它，只按当前 v3 代码接入，并在 `docs/map.md` 更新帮开门目录。
- **域名未解析**：`door.example.com` 当前无法解析，无法在本轮验证真实 HTTPS/WSS；联调全部走本机临时端口与模拟域名配置，部署上线需另行执行。
- **单进程假设**：Hub 状态与动作互斥锁在内存里；只支持单实例服务端 + SQLite，不支持水平扩容（符合小团队场景）。