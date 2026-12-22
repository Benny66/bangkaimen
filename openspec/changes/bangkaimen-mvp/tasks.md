# bangkaimen-mvp — 实施任务

> 模式：standard｜档位：L（跨三端、含身份与数据结构）｜5 批 / 27 条
> 依赖顺序：批次 1 → 批次 2 → 批次 3 → 批次 4 → 批次 5。
> 每批完成后先核对 `wbspec status bangkaimen-mvp --json` 的勾选计数，再进入下一批。
> 证据日志：`/tmp/workbuddy-bangkaimen-mvp-<批次>.log`，报告只引用路径与结论。

## 批次 1：共享协议与身份地基（主文件 `pkg/protocol/protocol.go`，4 条）

- [x] 1.1 定义 `pkg/protocol`：成员/状态枚举（`at_desk`/`away`/`dnd`/`offline`）、求助枚举（`pending`/`accepted`/`opened`/`cancelled`/`expired`，`all`/`member`）、REST DTO、WS 帧（`auth`/`client_state`/`ping`/`snapshot`/`presence.changed`/`request.created`/`request.updated`/`pong`/`error`）、错误码常量（含 REST 错误码与 WS 的 `AUTH_TIMEOUT`/`INVALID_MESSAGE`/`REPLACED`）、英文名规范化校验、头像 URL 拼接函数（基础路径 + 英文名 + 扩展名）。
  验证：`go test ./pkg/protocol/...`，覆盖 JSON 往返、非法英文名、相对/绝对头像 URL 与扩展名拼接。
- [x] 1.2 `go.mod` 把 `github.com/coder/websocket` 从 indirect 提升为直接依赖，并在 `deps.yaml` 登记理由（服务端与桌面客户端共用的 WebSocket 实现，已在依赖树中，无新增模块）。
  验证：`go test ./internal/guard/...` 与 `go mod tidy` 后 `git diff go.mod go.sum` 仅预期变化。
- [x] 1.3 新增 `server/internal/config`：读取并校验 `BANG_ADDR`、`BANG_DB`、`BANG_SHARED_PASSWORD`（必填）、`BANG_SESSION_TTL`、`BANG_REQUEST_TTL`（30s–600s）、`BANG_AVATAR_BASE_URL`、`BANG_AVATAR_DIR`、`BANG_AVATAR_EXT`；提供默认值与中文启动错误。
  验证：`go test ./server/internal/config/...`，覆盖缺口令、默认值、越界 TTL、非法扩展名。
- [x] 1.4 新增 `server/internal/auth`：HMAC-SHA256 令牌签发/校验（`mid`、`name`、`exp`，口令派生密钥）、共用口令常量时间比较、按来源 IP 的登录限流（10 次/60 秒）。
  验证：`go test ./server/internal/auth/...`，覆盖有效/篡改/过期令牌、口令轮换后旧令牌失效、限流返回 429。

## 批次 2：服务端与实时 Hub（主文件 `server/internal/hub/hub.go`，8 条）

- [x] 2.1 新增 `server/internal/store`：`Member`（唯一 `english_name`）与 `DoorRequest` 模型、AutoMigrate、按英文名查找/创建成员、求助创建/查询/最近记录/清理、带状态条件的原子迁移（重复开门只成功一次）。
  验证：`go test ./server/internal/store/...`（临时 SQLite 文件），覆盖首次建成员、重复登录复用、条件迁移与历史查询。
- [x] 2.2 Hub 连接表与 WS 握手：`coder/websocket` 升级、5 秒首帧 `auth`（超时 `AUTH_TIMEOUT`/无效令牌 `UNAUTHORIZED` 均先回 `error` 再 4001）、H5 多连接、桌面单连接替换旧连接（`REPLACED` + 4002）、15 秒心跳/45 秒读超时、单帧 16KB 上限（超限 1009）、非 JSON/未知类型回 `INVALID_MESSAGE` 且保持连接。
  验证：`go test ./server/internal/hub/...`，用真实 `httptest` WS 连接覆盖超时、无效令牌、非法帧、超限帧、桌面替换与多 H5。
- [x] 2.3 在线状态聚合与广播：按 `offline` / `dnd` / `away` / `at_desk` 规则计算，`client_state`、桌面断开与新成员登录（离线）触发变化时仅在有差异时广播 `presence.changed`。
  验证：`go test ./server/internal/hub/...`，覆盖锁屏/解锁、手动暂离/勿扰、桌面断开、H5 连接不影响状态、替换连接不误判离线。
- [x] 2.4 求助创建与路由规则：全员广播在无任何桌面连接时返回 409 `NO_ONLINE_MEMBERS`、点名校验目标（400 `INVALID_TARGET` / 404 `MEMBER_NOT_FOUND`）、消息默认值与 80 字上限、单活跃 409 `ACTIVE_REQUEST_EXISTS`、5 次/60 秒限流 429。
  验证：`go test ./server/internal/hub/...` 与 `./server/internal/store/...`，覆盖在线/离线点名、广播无人在线、重复创建、限流与非法参数。
- [x] 2.5 求助动作状态机：`accept` / `open` / `cancel` 的权限（目标或非发起人、发起人 403）、幂等（同 actor 200、不重复广播）、冲突（`ALREADY_ACCEPTED`、`INVALID_STATE`）、事务提交后再广播。
  验证：`go test ./server/internal/hub/...`，覆盖点名只有目标可操作、全员任意非发起人可操作、直接开门、取消、终态拒绝与重复调用。
- [x] 2.6 超时与历史：后台 1 秒 ticker 把到期 `pending`/`accepted` 置 `expired` 并广播；快照包含全部活动求助与最近 20 条终态；每小时清理 7 天前终态记录；`GET /api/requests?limit=20` 返回最近记录。
  验证：`go test ./server/internal/hub/...`（注入短 TTL 或可控时钟），覆盖过期广播、重启后补过期、历史截断与清理。
- [x] 2.7 新增 `server/internal/httpapi`：鉴权中间件、`POST /api/auth/login`（自动建成员 + 返回头像 URL + 广播新成员离线状态）、`GET /api/snapshot`、`GET /api/requests`、`POST /api/requests`、`POST /api/requests/{id}/{accept,open,cancel}`、统一错误信封（400/401/403/404/409/413/429/500）、请求体 64KB 超限返回 413 `PAYLOAD_TOO_LARGE`、头像静态目录（越界/目录 404）与 `GET /healthz`。
  验证：`go test ./server/internal/httpapi/...` 通过 `httptest` 覆盖所有错误码、登录建成员、头像 200/404 与越权 401。
- [x] 2.8 新增 `server/cmd/server/main.go`：装配 config/store/auth/hub/httpapi、内嵌 H5 占位 `index.html`、优雅关闭（SIGINT/SIGTERM 关闭 WS 与 DB）、启动日志不含口令/令牌；补 `server/internal/webui` 嵌入包。
  验证：`go build ./server/...` 与 `go test ./server/...`；临时启动进程检查 `/healthz` 200 与缺口令非 0 退出。

## 批次 3：手机 H5（主文件 `h5/src/App.vue`，4 条）

- [x] 3.1 新建 `h5/`（Vue3 + Vite + TS，无新增重型依赖）：`vite.config.ts` 开发代理 `/api` 与 `/ws`、构建输出 `../server/internal/webui/dist`；`h5/src/protocol.ts` 镜像枚举/事件/错误码，并在 `pkg/protocol` 增加 TS 镜像一致性测试；实现 `api.ts`/`ws.ts`（登录、15 秒 ping、指数退避重连、`visibilitychange` 回前台刷新）。
  验证：`cd h5 && npm install && npm run build`、`go test ./pkg/protocol/...`（含镜像校验）。
- [x] 3.2 登录页与会话：英文名 + 共用口令表单、`localStorage` 保存令牌（不存口令）、刷新自动恢复会话、401 清除回登录页、400/401/429 中文错误提示。
  验证：`npm run build` + 本地服务端手工验证首次登录、错口令、刷新保持、改口令后回登录页（记录日志路径）。
- [x] 3.3 主界面与求助流程：成员列表（状态文案与排序、头像 `avatar_url` + `onerror` 首字母兜底、「我」不可点）、一键喊全员、点名（离线/勿扰二次确认）、消息预设与 80 字自定义、活动求助卡片（状态/倒计时/取消）、最近 10 条记录、断线重连条与禁用发起。
  验证：`npm run build`；本地起服务端与两个模拟成员，手工走查点名/全员/取消/超时/离线提示，记录 `/tmp/workbuddy-bangkaimen-mvp-h5.log`。
- [x] 3.4 实时事件接线：处理 `snapshot` / `presence.changed` / `request.created` / `request.updated` 更新视图，409 刷新快照，支持时触发 `navigator.vibrate`，确保与 H5 规格中的状态文案逐项一致。
  验证：`cd h5 && npm run build`；两个浏览器窗口（H5 + 模拟客户端）联调看到状态无需刷新地变化。

## 批次 4：桌面客户端接入（主文件 `internal/door/controller.go`，7 条）

- [x] 4.1 新增 `internal/door` WS 客户端与控制器：REST 登录/动作、配置读写（不存口令）、首帧 auth、15 秒 ping、退避重连（含 4001/4002 处理）、快照覆盖本地状态、通过 Wails 事件 `door:state`/`door:connection`/`door:error` 推给前端；只经 `internal/door` 暴露，不破坏 `app.go` 分层护栏。
  验证：`go test ./internal/door/...`（对 `httptest` 服务端模拟鉴权/事件/断线/4002）与 `make test` 护栏通过。
- [x] 4.2 锁屏检测：`presence.go` 定义 `LockDetector` 与 5 秒轮询状态机；`presence_darwin.go` 用 CoreGraphics 会话字典、`presence_windows.go` 用 WTS 会话状态；失败保留上次值并限频记日志，未支持平台降级并记一次日志。
  验证：`go test ./internal/door/...` 状态机测试；macOS 本机实跑锁定/解锁切换并确认上报日志（Windows 实机验证列为待人工确认）。
- [x] 4.3 配置与绑定方法：`internal/config` 增加 `door_server_url`（默认 `https://door.example.com`）、`door_token`、`door_english_name`、`door_manual_status`、`door_notify_sound`、`door_notify_system`（JSON snake_case）及测试；`app.go` 增加 `DoorLogin`/`DoorLogout`/`GetDoorState`/`DoorSetManualStatus`/`DoorAcceptRequest`/`DoorOpenRequest`/`DoorSetNotifyPrefs` 等薄委托；重新生成前端 bindings。
  验证：`go test ./internal/config/...`、`make test`、`make lint`；检查 config 文件无口令字段、bindings 更新正确。
- [x] 4.4 提醒编排：对匹配条件的请求触发内嵌提示音（立即 + 每 10 秒重复）、系统通知（复用 `notify` 服务）、恢复/置前主窗口、活动求助横幅；终态/取消/过期/快照消失时停铃清理；`dnd` 时仅更新数据；提醒按 request id 去重；音频或通知失败记录日志但不影响横幅；退出/断连时清理计时器。
  验证：`go test ./internal/door/...` 提醒条件与去重测试；macOS 本机手工验证响铃、通知、终端停止与免打扰（记录日志）。
- [x] 4.5 客户端前端信息面：新增 `DoorDashboard.vue` 与头像组件，展示连接状态、本人状态与手动状态选择、成员名册（排序/文案/头像兜底与 H5 一致）、当前活动求助、最近 10 条历史；横幅按权限显示「我来开」「已开门」，客户端不提供发起/取消入口；新增 `frontend/src/lib/door.ts` 事件与类型镜像。
  验证：`cd frontend && npm run typecheck && npx eslint "src/**/*.{vue,ts,js}"`；用本地服务端手工走查成员列表与活动求助渲染。
- [x] 4.6 客户端登录与设置页：未登录展示登录入口（英文名、共用口令、可折叠服务器地址），显示当前头像与英文名，提供提示音/系统通知开关、退出登录、令牌失效重登提示；所有配置走绑定方法持久化。
  验证：`npm run typecheck`；本机手工验证首次登录、重启自动连接、退出登录、通知开关持久化（日志路径 `/tmp/workbuddy-bangkaimen-mvp-client.log`）。
- [x] 4.7 桌面端到端联调：本机起服务端 + H5 + 桌面客户端（两个英文名，其中一个用模拟桌面 WS），走通点名、全员、接单、已开门、取消、超时、勿扰、断网重连、关闭窗口隐藏托盘后仍提醒；记录桌面端结果与 Windows 待确认项。
  验证：`make test`、`make lint` 全绿；联调记录与截图/日志路径写入本批报告。

## 批次 5：联调、冒烟与部署（主文件 `scripts/smoke-door.sh`，4 条）

- [x] 5.1 **提交冒烟脚本** `scripts/smoke-door.sh`：构建 H5 + 服务端，使用临时端口/临时 DB/短 TTL/临时头像目录启动；覆盖错误口令、登录两个成员、头像 404、WS 鉴权与快照、presence 变化、全员与点名路由、接单/已开门、权限 403、重复请求 409、取消、过期、无在线广播 409；结束时清理进程与临时目录，非 0 即失败。
  验证：`bash scripts/smoke-door.sh` 退出码 0，输出每步断言摘要。
- [x] 5.2 更新 `Makefile`：新增 `build-h5`、`dev-server`、`dev-h5`、`build-server`、`test-server`、`smoke-door` 等 target，并把服务端 Go 测试接入 `test`/`lint`（不改变现有 Wails 目标语义与 `require-dist` 行为）。
  验证：`make build-h5`、`make test-server`、`make smoke-door` 目标可独立执行；`make test` 与 `make lint` 通过。
- [x] 5.3 补部署样例与文档：`deploy/bangkaimen.env.example`、`deploy/bangkaimen.service`、`deploy/Caddyfile`；新增 `docs/帮开门部署.md` 或 README 章节，写明架构、环境变量、头像命名 `<english_name>.<ext>`、共用口令安全边界、DNS/TLS/WebSocket 上线前置、SQLite 备份；更新 `docs/map.md` 的目录导航。
  验证：文档样例变量与 `server/internal/config` 字段逐项核对一致；仓库中无真实口令/密钥。
- [x] 5.4 全量验收与记录：运行 `make test`、`make lint`、`make smoke-door`、`go test ./server/... ./pkg/... ./internal/door/...`；整理验收结论（通过/通过（含待人工确认）/失败），逐条列出待人工确认项：Windows 锁屏与系统通知、手机微信内置浏览器 H5 交互、真实域名 DNS/TLS/WSS 上线、桌面视觉走查；不实际执行域名部署。
  验证：命令退出码与关键输出留档到 `/tmp/workbuddy-bangkaimen-mvp-verify.log`，验收报告 ≤15 行。