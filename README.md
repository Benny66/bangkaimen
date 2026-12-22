<p align="center">
  <img src="docs/images/logo.png" width="112" height="112" alt="帮开门 logo" />
</p>

<h1 align="center">帮开门 · bangkaimen</h1>

<p align="center">
  <strong>同事在玻璃门外，喊一声就有人来开。</strong><br/>
  手机 H5 发起求助 → Go 服务端实时转发 → 办公室同事桌面客户端响铃提醒、人工确认开门。
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white" alt="Go" />
  <img src="https://img.shields.io/badge/Wails-v3.0.0--beta.23-DF0000" alt="Wails" />
  <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vue.js&logoColor=white" alt="Vue" />
  <img src="https://img.shields.io/badge/SQLite-embedded-003B57?logo=sqlite&logoColor=white" alt="SQLite" />
  <img src="https://img.shields.io/badge/WebSocket-realtime-010101?logo=socketdotio&logoColor=white" alt="WebSocket" />
</p>

## 界面预览

| 手机 H5 | 桌面客户端 |
| --- | --- |
| <img src="docs/images/mobile-h5.png" width="300" alt="手机 H5 主界面" /> | <img src="docs/images/desktop-client.png" width="300" alt="桌面客户端" /> |

## 项目简介

**帮开门（bangkaimen）** 是一个面向小团队的三端协同工具，解决没有门禁卡的同事进出玻璃门时需要喊人开门的场景：

- **手机 H5**：门外同学用英文名 + 共用口令登录，一键喊全员或点名某位同事开门。
- **Go 服务端**：单二进制部署，内嵌 H5，提供 REST API、WebSocket 实时广播、SQLite 持久化、头像资源与登录/求助限流。
- **桌面客户端`bangkaimen`**：Wails v3 构建的 Windows / macOS 客户端，收到求助后响铃、发系统通知、恢复并置前窗口，由同事点「我来开 / 已开门」完成人工确认。

三端共享 `pkg/protocol` 协议定义，桌面端与 H5 的协议镜像由架构护栏双向校验，避免前后端字段漂移。

## 功能特性

### 求助与提醒

- **全员 / 点名求助**：H5 默认文案「我在门外，帮我开一下门」，消息最长 80 字；支持点名到具体成员。
- **实时到达**：服务端通过 WebSocket 推送 `request.created` / `request.updated` 与在线状态变化。
- **桌面强提醒**：收到匹配自己的求助后，非勿扰状态立即响铃、系统通知一次、恢复并置前主窗口，并每 10 秒重复响铃直到求助结束；macOS 程序坞图标同步显示待处理提醒数量角标，提醒结束或处理后自动清除。
- **状态闭环**：`pending → accepted → opened`，支持 `cancelled` / 自动 `expired`；重复操作幂等，终态拒绝再次操作。
- **防打扰与防刷**：单用户同时只允许一条活跃求助；登录与创建求助按来源 IP 限流；求助默认 120 秒过期。
- **历史记录**：最近 20 条、7 天清理；H5 与桌面端均可查看求助结果。

### 身份、在线状态与头像

- **共用口令 + 英文名**：无管理员、邀请码和成员审批，首次使用新英文名自动登记成员。
- **口令不落盘**：桌面客户端仅保存令牌、英文名、服务器地址与通知偏好；H5 只在登录请求时携带口令。
- **在线状态**：`at_desk`（可能在工位）、`away`（暂离/锁屏）、`dnd`（勿扰）、`offline`（桌面客户端未连接）；桌面端自动检测锁屏并支持手动切换状态。
- **头像规则**：按 `avatar.base_url + 小写英文名 + "." + avatar.ext` 拼接。例如 `avatar.base_url: "https://avatars.example.com/photo/48/"`、`avatar.ext: "png"`、英文名 `bennywen` → `https://avatars.example.com/photo/48/bennywen.png`。
  头像加载失败自动回退为英文名首字母圆形头像，不阻塞登录与求助。

### 品牌与跨端体验

- 统一品牌标识：蓝色渐变圆角方块 + 白色门形 + 声波门铃弧线，母版位于 `assets/brand/logo.svg`。
- 桌面端、手机 H5、应用图标（macOS `.icns` / Windows `.ico`）与文档展示图均由同一母版同步生成。
- 桌面端界面已适配窄窗口与折叠侧栏；H5 支持移动端安全区、PWA manifest 与多尺寸图标。

### 工程质量与可运维性

- **单二进制服务端**：内嵌 H5 构建产物，无额外静态资源部署依赖；SQLite 使用纯 Go 驱动，交叉编译无 CGO 依赖。
- **优雅退出**：服务端收到 `SIGTERM` 后停止接收连接、关闭 WebSocket 与数据库，退出码 0。
- **可观测**：桌面端日志接入 `slog` 并轮转；服务端打印启动地址与运行日志且不输出口令。
- **护栏与冒烟**：架构护栏（AST / ESLint / 类型检查 / 品牌资产同步）与三端协议冒烟脚本均纳入 `make` 命令。

## 系统架构

```mermaid
flowchart LR
  H5["手机 H5<br/>Vue 3 + Vite + TypeScript"]
  Desktop["桌面客户端 bangkaimen<br/>Wails v3 + Vue 3"]
  Server["Go 服务端<br/>REST / WebSocket / SQLite<br/>内嵌 H5 静态资源"]
  Avatar["员工头像地址<br/>avatar.base_url"]

  H5 -->|"REST: 登录 / 求助 / 接单 / 取消"| Server
  H5 <-->|"WebSocket /ws: snapshot / 实时事件"| Server
  Desktop <-->|"WebSocket /ws: 鉴权 / client_state / 事件"| Server
  Server -. "登录与快照返回 avatar_url" .-> H5
  Server -. "登录与快照返回 avatar_url" .-> Desktop
  H5 -. "加载头像" .-> Avatar
  Desktop -. "加载头像" .-> Avatar
```

服务端监听地址由 `config.yaml` 的 `server.host` + `server.port` 决定（默认 `:8080`）；生产环境通过 Caddy 等反向代理提供 HTTPS 与 WebSocket（`wss://`），只让服务端监听本机回环地址。

## 快速开始

### 环境要求

| 依赖 | 版本 | 用途 |
| --- | --- | --- |
| Go | ≥ 1.25 | 服务端、共享协议、桌面端 Go 侧与测试 |
| Node.js / npm | Node ≥ 20 | 手机 H5 与桌面端 Vue 前端构建 |
| Wails v3 CLI | `v3.0.0-beta.23` | 构建/运行桌面客户端（`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`） |
| SQLite | 无需安装 | 使用纯 Go 实现，数据保存在 `config.yaml` 的 `server.db_path` 指定文件 |
| rsvg-convert | 仅改 logo 时需要 | `make brand-assets` 生成图标资源（macOS：`brew install librsvg`） |

### 1. 克隆仓库

```bash
git clone git@github.com:Benny66/bangkaimen.git
cd bangkaimen
```

### 2. 准备配置文件并启动 Go 服务端（内嵌 H5）

```bash
cp deploy/config.yaml.example config.yaml
# 编辑 config.yaml：至少修改 auth.shared_password；端口改 server.port
make build-server
./build/bin/bangkaimen-server -config config.yaml
```

服务端默认读取当前目录的 `config.yaml`，也可以用 `-config` 指定其它路径。启动后浏览器访问 `http://127.0.0.1:8080` 即可打开手机 H5（端口以 `server.port` 为准）。完整配置项见下方[配置说明](#配置说明)，生产部署见 [`docs/帮开门部署.md`](docs/帮开门部署.md)。

### 3. 构建或运行桌面客户端

正式构建前先准备本地构建配置，把默认服务器地址注入客户端（配置文件已 gitignore，不会进入 Git）：

```bash
cp release.config.yaml.example release.config.yaml
# 编辑 release.config.yaml：把 door_server_url 改为你的部署地址（如 https://door.example.com）
# 也可以用环境变量临时覆盖：DOOR_SERVER_URL=https://door.example.com make build
```

```bash
# 开发态（wails3 dev，前端热更新 + 自动生成绑定）
make dev

# 构建当前平台产物
make build
# macOS：build/bin/bangkaimeng.app
# Windows：build/bin/bangkaimeng.exe
```

构建时 `scripts/build.sh` 会读取 `release.config.yaml`（或 `DOOR_SERVER_URL`），通过 `-ldflags` 注入 `internal/appinfo.InjectedDoorServerURL`。成品客户端首次打开登录页时服务器地址已自动预填，只需填英文名与共用口令；未配置构建地址的开源构建才会要求手填。本地联调时服务器地址填 `http://127.0.0.1:8080` 即可。H5 走同源请求，不需要预置地址。

### 4. 前端开发服务（可选）

```bash
# 终端 1：启动 Go 服务端（需先把 deploy/config.yaml.example 复制为 config.yaml 并填入口令）
make dev-server

# 终端 2：启动手机 H5 开发服务（Vite 代理 /api、/ws、/avatars）
make dev-h5
```

### 5. 一键构建全部交付物

```bash
make dist
# 等价于 bash scripts/build-all.sh
```

> 每次执行 `make dist`（或单独执行 `make package`）都会自动把 patch 版本号 +1（如 `1.0.0 → 1.0.1`），并把新版本写回 `build/config.yml` 后渲染进所有产物；如需固定当前版本，可用 `AUTO_BUMP_VERSION=0 make dist`。

执行后产物统一放在 `dist/`：

- `bangkaimen-server-<version>-linux-amd64`：Linux 服务器部署用 Go 服务端（已内嵌 H5，启动后直接访问 `/` 即可打开手机 H5）
- `bangkaimen-server-<version>-darwin-arm64`：macOS 本机运行用 Go 服务端（同样已内嵌 H5）
- `bangkaimeng-<version>-windows-amd64.exe`：Windows 64 位桌面客户端；本机有 `makensis` 时自动产出 `-setup.exe` 安装器
- `bangkaimeng-<version>-macos-universal.dmg`：macOS 通用桌面客户端（Intel + Apple Silicon）
- `deploy/`、`README.txt`、`SHA256SUMS.txt`：部署样例、产物说明与校验值

脚本会在本机启动一次服务端并请求 `/healthz`、`/`、`/favicon.svg` 与 `/manifest.webmanifest`，确认 H5 确实已内嵌进 Go 服务端可执行文件。H5 无需单独部署。

## 配置说明

服务端只读取 YAML 配置文件，不再读取环境变量。默认读取当前目录的 `config.yaml`，也支持启动参数 `-config /path/to/config.yaml` 指定路径。样例见 [`deploy/config.yaml.example`](deploy/config.yaml.example)，字段与 `server/internal/config` 中的定义逐项一致；未识别的字段会在启动时拒绝。

```yaml
server:
  host: "127.0.0.1"   # 留空 "" 表示监听所有网卡；反代部署建议 127.0.0.1
  port: 8080          # 端口可配置，范围 1–65535
  db_path: "./data/bang.db"

auth:
  shared_password: "change-me-to-a-long-random-shared-password"  # 必填
  session_ttl: "720h"

door:
  request_ttl: "120s"

avatar:
  base_url: "https://avatars.example.com/photo/48/"
  dir: "./avatars"
  ext: "png"
```

| 字段 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `server.host` | 否 | 空字符串 | 监听地址；留空表示所有网卡，反向代理部署建议 `127.0.0.1` |
| `server.port` | 否 | `8080` | HTTP/WS 监听端口，可改为任意 `1–65535` 端口 |
| `server.db_path` | 否 | `./data/bang.db` | SQLite 数据库文件路径；相对路径相对于服务启动工作目录，父目录自动创建 |
| `auth.shared_password` | **是** | 无 | 团队共用口令；为空或缺失时服务端输出中文错误并以非 0 退出 |
| `auth.session_ttl` | 否 | `720h` | 登录令牌有效期；允许范围 `1h`–`8760h` |
| `door.request_ttl` | 否 | `120s` | 求助单有效期；允许范围 `30s`–`600s` |
| `avatar.base_url` | 否 | `/avatars/` | 头像 URL 基础路径；部署样例使用 `https://avatars.example.com/photo/48/`，`http(s)://` 只拼接下发、不挂载本地目录 |
| `avatar.dir` | 否 | `./avatars` | 本地头像目录；仅当 `avatar.base_url` 为相对路径时生效 |
| `avatar.ext` | 否 | `png` | 头像扩展名；支持 `png`、`jpg`、`webp` 等小写扩展名 |

> 本地头像模式下，`avatar.dir` 中文件命名须符合 `^[a-z][a-z0-9_-]{1,23}\.[a-z0-9]{1,5}$`，例如 `kevin.png`、`benny.jpg`；目录访问与路径穿越一律返回 404。

## 常用命令

| 命令 | 作用 |
| --- | --- |
| `make test` | 运行 Go 测试（共享协议、服务端、桌面端控制器、架构护栏） |
| `make lint` | 静态检查：`gofmt` + 护栏/Go 单测 + `go vet` + ESLint + `vue-tsc` |
| `make test-server` | 仅运行共享协议与服务端 Go 测试 |
| `make build-h5` | 构建手机 H5 到 `server/internal/webui/dist` |
| `make build-server` | 构建内嵌 H5 的服务端单二进制到 `build/bin/bangkaimen-server` |
| `make dist` / `bash scripts/build-all.sh` | 一键构建全部交付物到 `dist/`：自动递增 patch 版本、Linux/macOS Go 服务端（H5 已内嵌）、Windows 桌面客户端、macOS 通用 DMG 与部署样例 |
| `make dev-server` / `make dev-h5` | 本地启动 Go 服务端 / 手机 H5 开发服务 |
| `make dev` / `make build` | 开发运行 / 构建当前平台桌面客户端 |
| `make package os=macos\|windows\|linux` | 打包当前平台真安装包（macOS `.dmg` / Windows NSIS 安装器）；默认自动递增 patch 版本 |
| `bash scripts/set-version.sh --bump` | 仅递增版本号并渲染构建资源，不执行打包 |
| `make smoke-door` | 三端协议冒烟测试（临时端口 / DB / 头像目录，覆盖登录、WS、求助状态机、限流与优雅退出） |
| `make brand-assets` | 从 `assets/brand/logo.svg` 同步桌面图标、H5 图标、界面 SVG 与文档图 |
| `make smoke-brand` | 品牌资产冒烟测试（母版同步、图标存在、H5/桌面接线护栏） |

## 项目结构

```text
.
├── assets/brand/logo.svg        # 品牌标识唯一母版（门 + 声波门铃）
├── app.go                       # 桌面端 Wails 绑定方法（薄委托给 internal/door）
├── internal/
│   ├── door/                    # 桌面客户端控制器：WS、锁屏检测、提醒状态机、提示音
│   ├── config/                  # 桌面配置读写（服务器地址/令牌/英文名/通知偏好）
│   ├── appdir/                  # 桌面端数据目录（配置、日志、崩溃日志）
│   ├── logging/                 # 桌面端日志与轮转
│   ├── tray/                    # 系统托盘与窗口显隐
│   ├── dialog/                  # 原生对话框
│   └── guard/                   # 架构护栏（分层、依赖登记、前后端镜像、品牌资产等）
├── frontend/                    # 桌面客户端 Vue 3 + Vite + TypeScript 前端
│   └── src/components/BrandMark.vue
├── h5/                          # 手机 H5（Vue 3 + Vite + TypeScript，输出到服务端 webui）
│   ├── public/                  # favicon、apple-touch-icon、PWA manifest、192/512 图标
│   └── src/                     # 登录/求助/成员/最近记录与 WS 客户端
├── pkg/protocol/                # 三端共享协议（常量 / DTO / 错误码 / 头像 URL 拼接）
├── server/
│   ├── cmd/server/              # 服务端入口与真实服务端集成测试
│   └── internal/
│       ├── config/              # config.yaml 读取与校验
│       ├── auth/                # HMAC-SHA256 令牌、限流
│       ├── store/               # SQLite 模型与原子状态迁移
│       ├── hub/                 # WebSocket 连接表、在线状态聚合、求助路由
│       ├── httpapi/             # REST、鉴权中间件、头像静态目录
│       └── webui/               # 内嵌 H5 构建产物
├── deploy/                      # config.yaml.example / systemd / Caddy 部署样例
├── docs/                        # 部署说明、代码导航地图与图片
├── scripts/                     # 构建、打包、品牌同步、冒烟脚本
├── openspec/                    # 规格与变更记录（bangkaimen-mvp / bangkaimen-logo）
├── Makefile                     # 统一命令入口
└── README.md
```

更细的代码导航见 [`docs/map.md`](docs/map.md)。

## 测试与验收

```bash
# 静态检查 + 全量 Go 测试 + 前端类型/ESLint 检查
make test
make lint

# 三端协议冒烟（真实服务端二进制 + Node WebSocket/fetch 断言）
make smoke-door

# 品牌资产同步与接线护栏
make smoke-brand

# 桌面端控制器/服务端并发测试
go test -race ./pkg/... ./server/... ./internal/door/...
```

当前自动化验收覆盖：

- **逻辑层**：共享协议、服务端鉴权/限流/存储/Hub/HTTP API、桌面端控制器、真实服务端 + 控制器联调、品牌资产护栏。
- **三端联调**：`scripts/smoke-door.sh` 覆盖健康检查、错口令、成员登录、头像 404/200、WS 鉴权与 4001、桌面替换 4002、在线状态广播、点名/全员求助、接单/开门/取消/过期、权限 403、重复请求 409、无在线成员 409 以及 SIGTERM 优雅退出。
- **界面走查**：桌面端在 mock Wails 运行时下覆盖登录、主界面、设置、折叠侧栏、勿扰与重连提示；手机 H5 覆盖登录、顶栏品牌、成员与求助列表、窄屏无横向滚动。

待人工确认项：Windows 真实锁屏检测与系统通知、macOS 实际响铃/通知权限/Dock 图标缓存、手机微信内置浏览器 H5、真实域名 `door.example.com` 的 DNS/TLS/WSS 上线。

## 部署

生产环境推荐使用单二进制 + systemd + Caddy：

1. 按 [`deploy/config.yaml.example`](deploy/config.yaml.example) 准备 `/etc/bangkaimen/config.yaml`（属主 `bangkaimen`、权限 `600`，不要提交真实口令）。
2. 使用 [`deploy/bangkaimen.service`](deploy/bangkaimen.service) 以独立用户运行服务端（通过 `-config /etc/bangkaimen/config.yaml` 读取配置）。
3. 使用 [`deploy/Caddyfile`](deploy/Caddyfile) 将 `door.example.com` 反代到 `127.0.0.1:8080`，自动签发 HTTPS 证书并透传 WebSocket。
4. 通过 HTTPS 访问 H5，确认 `wss://door.example.com/ws` 可连接；桌面端构建前把 `release.config.yaml` 的 `door_server_url` 配成你的 HTTPS 域名，登录页会自动预填。

完整步骤、配置项、数据库备份、头像规则与常见问题见 [`docs/帮开门部署.md`](docs/帮开门部署.md)。

## 安全说明

- **共用口令即全团队凭证**：系统没有管理员和成员审批，请将口令作为团队共享密钥管理；疑似泄露或成员离开时立即修改 `config.yaml` 的 `auth.shared_password` 并重启服务端，旧令牌会全部失效。
- **必须使用 HTTPS**：口令只在登录请求中传输；桌面端不保存口令，H5 不把口令写入 `localStorage`。
- **令牌机制**：服务端签发 HMAC-SHA256 无状态令牌，密钥由口令派生；令牌包含成员 ID、英文名与过期时间。
- **只做提醒，不接门禁硬件**：开门动作始终由办公室同事人工完成，系统不控制门锁。
- 仓库中的部署样例只包含占位口令，请勿提交真实口令、令牌或生产数据库。

## 文档

- [帮开门部署与使用说明](docs/帮开门部署.md)
- [代码导航地图](docs/map.md)
- [OpenSpec 规格与变更](openspec/)
