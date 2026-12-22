## ADDED Requirements

### Requirement: 唯一 Logo 母版与跨端派生
仓库 MUST 在 `assets/brand/logo.svg` 维护唯一 logo 矢量母版。母版采用「门 + 声波门铃」图形：蓝色渐变圆角方块内为白色门形与右上角声波弧线；品牌名称固定为「帮开门」。桌面应用图标、H5 图标、前端界面资源和文档展示图 MUST 由该母版生成或直接引用，不得手工重画或各自维护一套近似图形。

#### Scenario: 同步生成品牌资产
- **WHEN** 维护者修改母版后执行 `make brand-assets`
- **THEN** 生成 `build/appicon.png`（1024×1024）、`build/darwin/icons.icns`、`build/windows/icon.ico`、前端引用 SVG、H5 favicon/apple-touch-icon/192/512 图标以及文档展示图，命令退出码为 0

#### Scenario: 派生产物与母版漂移被拦截
- **WHEN** 母版或已入库的派生 SVG/图标被单独修改但未重新同步
- **THEN** `go test ./internal/guard/...` 失败并指出不一致的品牌资产路径，禁止静默通过

### Requirement: 桌面客户端品牌应用
桌面客户端 MUST 在登录页、主界面、设置页与侧栏展示新 logo，替换现有 emoji 门和占位标识；小尺寸场景（侧栏/窄窗口）MUST 保持清晰且不造成横向溢出。macOS 与 Windows 构建产物 MUST 使用由母版生成的新应用图标。

#### Scenario: 桌面登录页显示新品牌
- **WHEN** 用户未登录打开桌面客户端
- **THEN** 登录卡片显示「帮开门」logo 与名称，不再显示 emoji 门

#### Scenario: 桌面侧栏与主界面显示品牌
- **WHEN** 用户已登录并处于主界面、设置页或折叠侧栏状态
- **THEN** 品牌标识在对应位置可见，499px 宽窗口下不出现文字竖排或横向滚动条

#### Scenario: 桌面构建产物包含新图标
- **WHEN** 在 macOS 执行 `make build`
- **THEN** 生成的 `build/bin/bangkaimeng.app` 使用 `build/darwin/icons.icns`，且命令退出码为 0

### Requirement: 手机 H5 品牌应用
手机 H5 MUST 在登录页 hero 与主界面顶栏展示新 logo；`h5/index.html` MUST 引用 favicon、apple-touch-icon 与 PWA manifest；构建产物 MUST 包含对应图标文件，并保持 375px 宽度下无横向滚动。

#### Scenario: H5 登录页与顶栏显示新品牌
- **WHEN** 用户在手机宽度打开 H5 登录页或登录后的主界面
- **THEN** 页面显示新 logo 与「帮开门」名称，logo 加载成功且不挤压用户名/退出按钮

#### Scenario: H5 静态资源可访问
- **WHEN** 执行 `make build-h5` 后访问构建产物或服务端首页
- **THEN** HTML 中可找到 favicon、apple-touch-icon、manifest 链接，对应图标与 manifest 文件存在于构建输出

### Requirement: 文档展示与可重复验收
README 与 `docs/帮开门部署.md` MUST 展示新 logo，并说明母版位置与 `make brand-assets` 同步方式。仓库 MUST 提供一条可重复执行的品牌冒烟命令，验证母版、派生资源、页面引用与护栏测试。

#### Scenario: 文档展示品牌标识
- **WHEN** 打开仓库 README 或部署文档
- **THEN** 能看到「帮开门」logo 与品牌名称，且文档中的资源路径在仓库内真实存在

#### Scenario: 一条命令完成品牌冒烟
- **WHEN** 执行 `make smoke-brand`
- **THEN** 脚本校验品牌资产文件、SVG 同步关系、H5 引用和 Go 品牌护栏，退出码为 0