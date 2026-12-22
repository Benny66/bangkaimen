## Why

外包同学没有办公室玻璃门的门禁卡，出门后回工位只能靠微信/企微喊人开门，消息容易漏、不知道谁在工位、也不知道求助有没有人响应。

需要一个专门的「帮开门」小系统：手机 H5 发起求助，Go 服务端实时路由，同事电脑上的 bangkaimen 客户端响铃提醒并反馈「正在过来 / 已开门」；手机端能直接看到谁在工位、谁锁屏暂离、谁离线。

## What Changes

- 新增 **Go 服务端**（`server/`）：单二进制，提供 REST + WebSocket，内嵌手机 H5，SQLite 持久化成员与求助记录；通过 `door.example.com` 的 HTTPS/WSS 对外服务。
- 新增 **手机 H5**（`h5/`）：共用口令 + 英文名登录，查看成员在岗状态与头像，一键喊全员或点名求助，查看响应进度并取消。
- 扩展现有 **Wails v3 桌面客户端**（根目录及 `internal/door/`）：登录绑定、WebSocket 长连与重连、Windows/macOS 锁屏检测、收到求助时响铃/系统通知/置顶横幅、接单与「已开门」、展示与 H5 相同的成员与求助信息。
- 新增 **共享协议包**（`pkg/protocol/`）：成员、在线状态、求助状态、WebSocket 消息、错误码的唯一真相。
- 新增 **部署与联调资产**：部署样例、环境变量说明、`scripts/smoke-door.sh` 一条命令跑通核心链路。

## Capabilities

### New Capabilities

- `member-auth-avatar`: 共用口令 + 英文名登录自动建成员、HMAC 令牌、成员名册，以及「头像基础路径 + 英文名 + 扩展名」的 URL 拼接与缺失兜底。
- `presence-realtime`: WebSocket 首帧鉴权、心跳、快照与事件广播；由客户端锁屏状态与手动状态聚合出在工位/暂离/勿扰/离线。
- `door-request-flow`: 求助单的创建（全员广播/点名）、接单、已开门、取消、超时、权限、限流与历史记录。
- `mobile-h5`: 手机 H5 的登录、成员状态列表、点名/一键求助、进行中求助与实时反馈、最近记录、移动端适配。
- `desktop-client`: 桌面客户端的登录与配置、长连/心跳/重连、Windows/macOS 锁屏检测、求助提醒与免打扰、与 H5 同源的信息面与操作权限。
- `server-deployment`: 单二进制服务、H5 内嵌、环境配置、头像目录、安全底线与部署样例。

### Modified Capabilities

无。本次为纯新增产品能力，不修改脚手架既有能力规格。

## Impact

- **新增目录**：`server/`、`h5/`、`pkg/protocol/`、`internal/door/`、`deploy/`、`scripts/smoke-door.sh`、`pkg/protocol` 相关测试。
- **改动文件**：`go.mod`/`go.sum`（`github.com/coder/websocket` 由 indirect 提升为直接依赖）、`deps.yaml`、`Makefile`、`internal/config/`（客户端配置字段）、`app.go`（新增 door 绑定方法）、`frontend/src/`（新增帮开门页面与路由）、`README.md`、`docs/map.md`、`.gitignore`（H5 构建产物与头像个例）。
- **不移动**：根目录 Wails 客户端入口与现有 `internal/` 基座不搬迁，H5 独立工程，避免破坏现有构建链。
- **依赖**：仅把已存在的 `github.com/coder/websocket` 提升为直接依赖并登记；服务端使用标准库 `net/http`，前端 H5 复用 Vue3/Vite，不引入重型组件库或路由库。
- **数据**：服务端 SQLite 仅两张核心表（成员、求助单）；在线状态只放内存；不存储共用口令明文，不保存日志中的令牌。
- **运维前置**：`door.example.com` 目前尚未解析，上线前需要补 DNS、TLS 与反向代理（Caddy/Nginx 支持 WebSocket）。
- **安全取舍**：按用户选定「共用口令 + 英文名」，拿到口令即可使用任意英文名，属于小团队信任模型；文档与界面明确提示，不做公开注册。