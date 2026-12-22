# docs/map.md — 代码导航地图

> 目的：告诉 AI「哪类代码在哪个文件」，先读这里再动手，避免 `find` 全库盲扫。

## 顶层

| 路径 | 内容 |
|---|---|
| `main.go` | 应用入口，wails 启动配置（窗口/绑定/assets/错误格式化） |
| `app.go` | App 结构体与绑定方法（前端可直接调用的 Go 方法都在这） |
| `AGENTS.md` | 跨端通用铁律 |
| `CLAUDE.md` | Go 域规范 |
| `frontend/CLAUDE.md` | Vue 域规范 |
| `Makefile` | 统一命令入口（含 `build-h5`/`dev-server`/`dev-h5`/`build-server`/`test-server`/`smoke-door`/`brand-assets`/`smoke-brand`） |
| `pkg/protocol/` | 帮开门三端共享协议（常量 / DTO / 错误码 / 头像 URL 拼接，唯一真相） |
| `server/` | 帮开门 Go 服务端（REST + WebSocket + SQLite + 内嵌 H5 + 头像静态目录） |
| `h5/` | 帮开门手机 H5（Vue3 + Vite + TS，构建输出到 `server/internal/webui/dist`） |
| `deploy/` | 帮开门部署样例（env、systemd、Caddyfile） |
| `assets/brand/` | 品牌标识唯一母版 `logo.svg`（门 + 声波门铃） |
| `wails.json` | wails 打包/构建配置 |
| `deps.yaml` | 依赖登记清单（依赖唯一真相，护栏双向校验） |

## Go 侧（`internal/`）

| 路径 | 内容 |
|---|---|
| `internal/model/` | 数据模型 + `AllModels()` 注册表（模型唯一真相） |
| `internal/database/` | gorm + SQLite 连接、迁移执行 |
| `internal/service/` | 业务服务层（绑定方法经此访问数据库） |
| `internal/appdir/` | **单一真相**：应用数据目录（数据库/配置/日志/崩溃日志同目录） |
| `internal/appinfo/` | 版本/平台/关键路径（版本注入目标见 `scripts/package.sh`） |
| `internal/config/` | `config.json` 读写（主题、窗口几何、帮开门服务器地址/令牌/英文名/手动状态/通知偏好；不存口令） |
| `internal/door/` | 帮开门桌面客户端控制器：WS 客户端、锁屏检测、提醒编排、内嵌提示音与提醒状态机 |
| `internal/logging/` | 日志初始化（文件轮转 + 分级）+ Wails logger 适配器 |
| `internal/dialog/` | 原生对话框封装 |
| `internal/reveal/` | 在系统文件管理器中打开目录（跨平台） |
| `internal/tray/` | 系统托盘（macOS 为 no-op，见其包注释） |
| `internal/crash/` | panic 落盘（供业务显式包裹长驻 goroutine） |
| `internal/apperr/` | **契约**：错误协议（code/message + `Format`） |
| `internal/page/` | **契约**：分页协议（`Request` / `Result[T]`） |
| `internal/event/` | **契约**：事件协议（`<domain>:<action>` + payload） |
| `internal/guard/` | 架构护栏（以 go test 形式运行，含契约护栏与**前端镜像一致性**护栏） |

## 前端（`frontend/src/`）

| 路径 | 内容 |
|---|---|
| `main.ts` | 前端入口 |
| `App.vue` | 根组件 |
| `components/` | 通用组件（TitleBar 等） |
| `layouts/` | 布局（AppShell：标题栏 + 侧栏 + 内容区） |
| `stores/` | Pinia 状态 |
| `router/` | 路由（hash 模式） |
| `lib/invoke.ts` | **契约**：绑定调用包装（错误归一化 + 耗时采样，镜像 Go 的错误码） |
| `lib/error-report.ts` | **契约**：异常上报（全局兜底 + Vue 错误钩子） |
| `lib/event.ts` | **契约**：事件协议前端镜像（事件名 / payload / `onEvent` 订阅） |
| `lib/page.ts` | **契约**：分页协议前端镜像（类型 / 页大小常量） |
| `lib/app.ts` | **契约**：应用级事件（`onSecondInstance`）与启动参数 |
| `lib/log.ts` | **契约**：前端日志出口 + 全局错误兜底（唯一正确出口） |
| `lib/door.ts` | 帮开门前端事件/类型镜像、成员排序、状态与求助文案 |
| `stores/door.ts` | 帮开门 Pinia 状态（绑定调用 + Wails 事件订阅） |
| `views/DoorDashboard.vue`、`views/DoorLogin.vue` | 帮开门主界面与登录页 |
| `components/DoorAvatar.vue`、`DoorAlertBanner.vue`、`DoorSettingsPanel.vue` | 帮开门头像兜底、顶部求助横幅、设置页面板 |
| `components/BrandMark.vue` | 帮开门品牌标识（引用派生 `assets/logo.svg`） |
| `composables/` | 组合式函数（`useEvent` 自动解绑、`usePagedList` 列表加载） |
| `styles/` | 设计令牌与主题（tokens / theme / element 覆盖） |
| `views/` | 页面（`make gen` 生成的模块页面落在此处） |

## 模板与工具

| 路径 | 内容 |
|---|---|
| `_example/` | 模块生成器模板 + 契约用法范例（**非产品页面**） |
| `scripts/set-version.sh` | **版本写入唯一实现**（支持 `--bump` 自动递增；本地发布与 CI 发布共用） |
| `scripts/build.sh` | **版本注入唯一入口**：读 `wails.json` 的 `info.productVersion`，同时喂给产物与 `-ldflags` |
| `.github/workflows/` | `build.yml`（检查 + 编译矩阵）、`release.yml`（tag 触发自动发布） |
| `scripts/gen.sh` | 模块生成器（`make gen name=<module>`） |
| `scripts/verify-gen.sh` | 生成器端到端验证（`make verify-gen`） |
| `scripts/package.sh` | 打包（dmg / NSIS 安装器） |
| `scripts/release.sh` | 指定版本号 + 打包 + release 说明（不自动递增） |
| `scripts/smoke.sh` | 桌面端冒烟测试（构建 → 启动 → 断言 → 清理） |
| `scripts/smoke-door.sh` | 帮开门三端冒烟测试（H5 + 服务端临时实例 → 协议断言 → 清理） |
| `scripts/sync-brand-assets.sh` | 品牌资产同步：母版 → appicon/icns/ico、前端/H5 SVG、H5 图标、文档图 |
| `scripts/smoke-brand.sh` | 品牌资产冒烟测试（母版同步、图标存在、页面接线护栏） |
| `build/darwin/` | macOS 打包资源（Info.plist、dmg 背景模板） |
| `build/windows/` | Windows 打包资源（manifest、NSIS 脚本） |

## 自动生成（勿手改）

| 路径 | 内容 |
|---|---|
| `frontend/bindings/` | wails v3 自动生成的 Go↔TS 绑定，由 `wails3 generate bindings` 重新生成 |
| `frontend/dist/` | 前端构建产物 |
| `frontend/src/assets/logo.svg`、`h5/src/assets/logo.svg`、`h5/public/favicon.svg` | 母版派生 SVG（`make brand-assets` 同步，勿手改） |

## 帮开门服务端与 H5（`server/`、`h5/`）

| 路径 | 内容 |
|---|---|
| `server/cmd/server/main.go` | 服务端入口：装配 config / store / auth / hub / httpapi / webui 并优雅退出 |
| `server/internal/config/` | `config.yaml` 读取与校验（`server` / `auth` / `door` / `avatar`） |
| `server/internal/auth/` | HMAC-SHA256 令牌、共用口令常量时间比较、登录限流 |
| `server/internal/store/` | SQLite 表与原子状态迁移 |
| `server/internal/hub/` | WebSocket 连接表、在线状态聚合、求助路由与过期广播 |
| `server/internal/httpapi/` | REST 路由、鉴权中间件、头像静态目录与统一错误信封 |
| `server/internal/webui/` | 内嵌 H5 构建产物（`//go:embed all:dist`） |
| `h5/src/App.vue` | 手机 H5 主界面（登录、成员、求助） |
| `h5/src/protocol.ts` | 协议常量/枚举 TS 镜像（与 `pkg/protocol` 由测试双向校验） |
| `h5/public/` | H5 favicon、apple-touch-icon、PWA manifest 与 192/512 图标（由 `make brand-assets` 同步） |
| `h5/src/lib/{api,ws,display}.ts` | H5 REST/WS 客户端与展示辅助 |

## 规约与规格

| 路径 | 内容 |
|---|---|
| `openspec/specs/` | 能力规格基线（唯一真相） |
| `openspec/changes/` | 进行中的变更提案 |
| `docs/代码规范.md` | 命名与管道契约的编码约定 |
| `docs/帮开门部署.md` | 帮开门架构、构建、config.yaml 配置、头像、口令边界与上线运维 |
| `docs/脚手架搭建经验.md` | 基座方法论（从零搭新基座时读） |
