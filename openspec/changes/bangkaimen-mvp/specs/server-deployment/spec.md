## ADDED Requirements

### Requirement: 单二进制服务与 H5 内嵌
服务端 MUST 为单个 Go 二进制：同一监听地址提供 `GET /`（内嵌的手机 H5 构建产物）、`/api/*`、`/ws`、头像静态路径（按配置）与 `GET /healthz`。非 API/WS/头像的 GET 路径未命中静态文件时 MUST 回退到 H5 的 `index.html`，以支持 SPA 路由。服务端 MUST 在收到 SIGINT/SIGTERM 时停止接收新请求、关闭 WebSocket 连接、停止后台任务并关闭数据库后退出。

#### Scenario: 一次构建得到可运行二进制
- **WHEN** 先构建 H5 到内嵌目录，再执行 `go build ./server/cmd/server`
- **THEN** 生成单个服务端二进制，启动后访问 `/` 返回 H5 页面，访问 `/healthz` 返回 200 与 `{"ok":true}`

#### Scenario: SPA 路由回退
- **WHEN** 浏览器直接访问 `/history` 等非 API GET 路径且没有对应静态文件
- **THEN** 服务端返回 `index.html` 内容与 200，而不是 404 或目录列表

#### Scenario: 优雅退出
- **WHEN** 运行中的服务端收到 SIGTERM
- **THEN** 正在处理的 HTTP 请求在超时内完成或被取消，WebSocket 连接被关闭，后台过期任务停止，数据库关闭，进程退出码为 0

#### Scenario: 健康检查不需要登录
- **WHEN** 未登录客户端请求 `GET /healthz`
- **THEN** 返回 200 与 `{"ok":true}`，不返回成员、求助或配置敏感信息

### Requirement: 服务端 YAML 配置与头像目录
服务端 MUST 通过 YAML 配置文件读取配置（默认当前目录 `config.yaml`，可用 `-config` 指定路径），不读取环境变量：`server.host`（默认空字符串，监听所有网卡）、`server.port`（默认 8080，范围 1–65535）、`server.db_path`（默认 `./data/bang.db`）、`auth.shared_password`（必填）、`auth.session_ttl`（默认 720h，范围 1h–8760h）、`door.request_ttl`（默认 120s，范围 30s–600s）、`avatar.base_url`（默认 `/avatars/`）、`avatar.dir`（默认 `./avatars`）、`avatar.ext`（默认 `png`）。启动时 MUST 校验必填项、取值范围与未知字段，不合法时打印中文错误并以非 0 退出。`avatar.base_url` 为相对路径时必须把 `avatar.dir` 挂载到该前缀，且不得列出目录内容。

#### Scenario: 缺少共用口令拒绝启动
- **WHEN** `config.yaml` 缺失 `auth.shared_password` 或其为空时启动服务端
- **THEN** 进程打印「必须设置 auth.shared_password」并以非 0 退出码退出，不监听端口

#### Scenario: 请求有效期越界拒绝启动
- **WHEN** `door.request_ttl` 配置为 `10s` 或 `601s`
- **THEN** 进程打印合法范围错误并以非 0 退出码退出

#### Scenario: 默认值与本地头像挂载
- **WHEN** `config.yaml` 仅设置 `auth.shared_password`，头像目录存在 `benny.png`
- **THEN** 服务端监听 `:8080`，数据库落在 `./data/bang.db`，`GET /avatars/benny.png` 返回图片，`GET /avatars/` 不返回目录列表

#### Scenario: 端口可配置
- **WHEN** `config.yaml` 设置 `server.host: "127.0.0.1"` 与 `server.port: 18080`
- **THEN** 服务端监听 `127.0.0.1:18080`，访问该端口的 `/healthz` 返回 200

#### Scenario: 绝对头像基础地址不挂载本地目录
- **WHEN** `avatar.base_url` 配置为 `https://cdn.example.com/avatars/`
- **THEN** 服务端启动成功且不注册本地 `/avatars/` 静态路由，登录返回的头像 URL 以该地址开头

### Requirement: 安全与隐私底线
服务端 MUST NOT 在日志、错误响应或 API 中输出共用口令、完整令牌或头像目录物理路径。头像静态路径 MUST 防止路径穿越与目录列表，越界或目录请求 MUST 返回 HTTP 404。未认证请求 MUST 无法读取快照、成员名册、求助记录或头像之外的用户数据。JSON 请求体 MUST 限制为 64KB，超限 MUST 返回 HTTP 413 与业务码 `PAYLOAD_TOO_LARGE`；WebSocket 单帧 MUST 限制为 16KB，超限以 1009 关闭。服务端 MUST NOT 记录成员屏幕内容或截图。

#### Scenario: 日志不泄露凭据
- **WHEN** 成员登录成功或失败，以及 WebSocket 鉴权成功或失败
- **THEN** 服务端日志只记录成员英文名（登录失败可不记名）与结果，不包含口令、完整令牌、Authorization 头

#### Scenario: 越权读取被拒绝
- **WHEN** 未携带令牌请求 `/api/snapshot`、`/api/requests` 或 `POST /api/requests`
- **THEN** 全部返回 401 `UNAUTHORIZED`，不返回数据且不创建记录

#### Scenario: 目录穿越与目录列表防护
- **WHEN** 请求 `/avatars/../go.mod`、`/avatars/%2e%2e/go.mod` 或 `/avatars/`
- **THEN** 服务端在静态资源层返回 HTTP 404，不返回头像目录之外的文件，也不返回目录列表

#### Scenario: 超大请求体被拒绝
- **WHEN** 向 JSON 接口发送超过 64KB 的请求体
- **THEN** 服务端返回 HTTP 413 与业务码 `PAYLOAD_TOO_LARGE`，不进入业务处理，进程内存不异常增长

### Requirement: 部署样例与上线前置说明
仓库 MUST 提供可直接改用的部署样例：`deploy/config.yaml.example`（含全部配置字段、端口与说明）、`deploy/bangkaimen.service`（systemd 单元，使用独立用户并通过 `-config` 读取配置文件）、`deploy/Caddyfile`（反向代理 `door.example.com` 到本地监听地址并支持 WebSocket）。README 或 `docs/帮开门部署.md` MUST 说明：域名 DNS 解析、HTTPS 证书、反向代理、头像目录命名规则 `<english_name>.<ext>`、共用口令安全边界与备份方法。

#### Scenario: 运维按样例部署
- **WHEN** 运维复制 `config.yaml.example` 填写 `auth.shared_password`，安装二进制并启用 systemd 服务，Caddy 反代域名
- **THEN** 外部通过 `https://door.example.com` 访问 H5，`wss://door.example.com/ws` 可完成鉴权与实时事件，静态文件与 `/api` 同源

#### Scenario: 上线前置检查可执行
- **WHEN** 运维按文档执行上线前检查
- **THEN** 能确认 `door.example.com` 的 A/AAAA 记录已指向服务器、TLS 证书有效、WebSocket 升级头未被反代吞掉，且头像文件按英文名命名放入约定目录

#### Scenario: 部署文档不包含真实密钥
- **WHEN** 检查仓库中的部署样例与文档
- **THEN** 只出现占位符（如 `change-me`），不存在真实共用口令、服务器密码或私网地址