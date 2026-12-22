## Context

「帮开门」现有三端（手机 H5、Go 服务端、Wails v3 桌面客户端）已完成功能交付：H5 顶栏/登录页使用临时内联门形 SVG，桌面登录页使用 `🚪` emoji，`build/appicon.png` 仍是 Wails 模板的字母 W。项目已确立「共用口令 + 英文名 + 头像按路径拼接」口径，品牌名固定为「帮开门」。

## Goals / Non-Goals

**Goals:**
- 设计一枚清晰、可缩放、适合应用图标的「门 + 声波门铃」logo。
- 以单一 SVG 母版派生桌面图标、桌面界面和手机 H5 资源，避免多份手绘漂移。
- 新品牌在桌面登录页/主界面/设置页/侧栏和 H5 登录页/顶栏一致呈现。
- 通过脚本、护栏和冒烟命令保证可重复验证。

**Non-Goals:**
- 不改登录、求助、头像、WebSocket、数据库和部署架构。
- 不做完整 VI 手册、商标检索或注册承诺。
- 不新增自定义中文字体；界面名称继续使用现有系统字体排版。
- 不改动 Wails 产品名、bundle id 或应用版本号。

## Decisions

1. **唯一母版用 SVG 手工矢量绘制，不用位图生成。**
   - 位置：`assets/brand/logo.svg`。
   - 画布 1024×1024，外围透明留白，蓝色渐变圆角方块（`#2563EB` → `#38BDF8`，延续 H5 现有主视觉），白色门形（圆角描边 + 门把手）与右上角两道声波弧线。
   - 选择理由：logo 需要 20px 到 1024px 多尺寸使用，矢量可无限缩放且颜色/几何可审查；生成位图难以保证应用图标边缘和小尺寸清晰度。
2. **派生产物统一由 `scripts/sync-brand-assets.sh` 生成，`make brand-assets` 是唯一入口。**
   - 输出：
     - `build/appicon.png` 1024×1024；再用 `wails3 generate icons` 生成 `build/darwin/icons.icns` 与 `build/windows/icon.ico`；
     - `frontend/src/assets/logo.svg`、`h5/src/assets/logo.svg`；
     - `h5/public/favicon.svg`、`favicon-32.png`、`apple-touch-icon.png`（180）、`icon-192.png`、`icon-512.png`；
     - `docs/images/logo.png`（512×512，文档预览）。
   - 脚本检查 `rsvg-convert` 与 `wails3`，缺失时给出明确错误；已入库的派生产物不依赖构建机临时生成。
   - 说明：`build/appicon.png` 仍作为 Wails 图标输入；`internal/guard/brand_test.go` 对母版与派生 SVG 做哈希比对，并检查 PNG 尺寸与必需文件存在。
3. **桌面端新增轻量 `BrandMark.vue` 组件。**
   - 组件引用 `frontend/src/assets/logo.svg`，只负责尺寸与 `alt`，避免在多个页面复制 `<img>` 细节。
   - 替换 `DoorLogin.vue` 的 emoji、主界面标题与 `DoorSettingsPanel.vue` 标题旁标识；在 `AppShell.vue` 侧栏的「帮开门」导航项使用 BrandMark，折叠时只显示图形。
   - 不改页面业务逻辑与绑定接口。
4. **H5 直接在登录页与顶栏引用派生的 logo。**
   - `h5/index.html` 增加 favicon、apple-touch-icon、manifest 链接；`h5/public/manifest.webmanifest` 声明 `name`/`short_name`「帮开门」、`display: standalone`、`theme_color` 与 `background_color`。
   - 顶栏仍保留「帮开门」文字，logo 使用固定正方形避免窄屏挤压用户区。
5. **文档与验证。**
   - `README.md` 顶部和 `docs/帮开门部署.md` 品牌章节展示 `docs/images/logo.png`；文档写明母版与 `make brand-assets`。
   - 新增 `scripts/smoke-brand.sh`（Makefile `smoke-brand`）：检查品牌文件、SHA 同步、HTML 引用与 `go test ./internal/guard/ -run TestBrandAssets`。
   - 最终执行 `make test`、`make lint`、`make build`、`make build-h5`、`make smoke-brand`，并做一次桌面端 mock 与 H5 浏览器视觉走查。

## Risks / Trade-offs

- **图标缓存/构建未更新**：Wails 的 `generate:icons` 依赖 `build/appicon.png`；通过 `make brand-assets` 每次先写 appicon 再调用 `wails3 generate icons`，并在 `make build` 前人工执行同步，确保时间戳更新。`make build` 仍只负责构建，不隐式改资源。
- **跨端视觉不一致**：统一引用同一母版；颜色固定为现有 H5 蓝渐变，桌面浅色卡片上的蓝色图标对比度足够；若桌面主题偏暗，图标自带背景底板保持可见。
- **CI/其他机器缺 `rsvg-convert`**：仅修改母版时才需要该工具；派生产物已入库，常规 `make test/lint/build` 不依赖它。
- **小尺寸辨识度**：图形仅保留门轮廓、门把手与两道声波，避免细节堆叠；走查 20px/34px/72px/1024px 预览。
- **待人工确认**：真实 macOS Dock/Finder 图标缓存刷新与 Windows 安装包图标展示需要用户在本机确认。