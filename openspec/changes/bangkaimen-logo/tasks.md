# bangkaimen-logo — 实施任务

> 模式：standard｜档位：L（跨端品牌资产，4 批 / 8 条）
> 依赖顺序：批次 1 → 批次 2 → 批次 3 → 批次 4。
> 每批完成后先核对 `wbspec status bangkaimen-logo --json`，再进入下一批。
> 证据日志：`/tmp/workbuddy-bangkaimen-logo-<批次>.log`，报告只引用路径与结论。

## 批次 1：品牌母版与跨端派生（主文件 `assets/brand/logo.svg`，2 条）

- [x] 1.1 设计并新增 `assets/brand/logo.svg`（门 + 声波门铃，蓝色渐变圆角方块、白色图形）；新增 `scripts/sync-brand-assets.sh` 与 Makefile `brand-assets` 目标，生成 `build/appicon.png`、`build/darwin/icons.icns`、`build/windows/icon.ico`、`frontend/src/assets/logo.svg`、`h5/src/assets/logo.svg`、H5 favicon/apple-touch-icon/192/512 图标、`docs/images/logo.png`。
  验证：`make brand-assets` 退出码 0；`file` 检查 appicon 为 1024×1024 PNG、icns/ico 存在、H5 各尺寸 PNG 可读。
- [x] 1.2 新增 `internal/guard/brand_test.go`：校验母版存在、派生 SVG 与母版内容一致、必需图标文件存在、appicon/H5 图标尺寸符合约定；解析/读取失败必须报错（不得静默放行）。
  验证：`go test ./internal/guard/...` 通过；临时改动派生 SVG 时测试能指出漂移文件。

## 批次 2：桌面客户端品牌应用（主文件 `frontend/src/components/BrandMark.vue`，2 条）

- [x] 2.1 新增 `BrandMark.vue`，在 `DoorLogin.vue`、`DoorDashboard.vue`、`DoorSettingsPanel.vue`、`AppShell.vue` 应用新 logo，移除 emoji 门/占位标识；保证折叠侧栏与 499px 窄窗口不溢出。
  验证：`cd frontend && npm run typecheck`、`npx eslint "src/**/*.{vue,ts,js}"`、`npm run build` 通过；mock UI 走查截图确认登录页/主界面/设置页/折叠侧栏显示正常。
- [x] 2.2 用 `make build` 构建桌面产物并核验 `build/bin/bangkaimeng.app/Contents/Resources/icons.icns` 与构建输出图标为新母版派生；记录版本注入校验成功。
  验证：`make build` 退出码 0；对比 `build/appicon.png` 与产物 `icons.icns` 的修改时间/画面预览。

## 批次 3：手机 H5 品牌应用（主文件 `h5/index.html`，2 条）

- [x] 3.1 更新 `h5/index.html` 的 favicon/apple-touch-icon/manifest 链接，新增 `h5/public/manifest.webmanifest`；在 `h5/src/components/LoginView.vue` 与 `h5/src/App.vue` 顶栏替换为派生 logo。
  验证：`make build-h5` 退出码 0；`server/internal/webui/dist/index.html` 含三个资源链接，构建目录含 manifest 与图标文件。
- [x] 3.2 启动服务端浏览 H5 登录页与主界面（375px/窄屏），确认 logo 显示、无横向滚动、用户名与退出按钮不挤压；记录截图/走查结果。
  验证：浏览器走查记录写入 `/tmp/workbuddy-bangkaimen-logo-批次3.log`，无布局回归。

## 批次 4：文档、冒烟与验收（主文件 `scripts/smoke-brand.sh`，2 条）

- [x] 4.1 更新 `README.md`、`docs/帮开门部署.md`、`docs/map.md`：展示 logo 图，写明母版位置、`make brand-assets` 同步方式与 `make smoke-brand`。
  验证：文档引用图片路径存在；`git diff -- docs README.md` 仅品牌相关改动。
- [x] 4.2 **提交品牌冒烟脚本** `scripts/smoke-brand.sh`，新增 Makefile `smoke-brand` 目标；执行 `make test`、`make lint`、`make build`、`make build-h5`、`make smoke-brand`、`make smoke-door` 完成验收并写日志。
  验证：命令退出码均为 0；日志写入 `/tmp/workbuddy-bangkaimen-logo-verify.log`，待人工确认项逐条列出（macOS/Windows 真实图标缓存、真机 H5 图标显示）。