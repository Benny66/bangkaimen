## Why

「帮开门」三端已经实现并跑通，但品牌视觉还停留在占位状态：桌面客户端仍使用 Wails 默认的字母 W 图标，桌面登录页用 emoji 门代替 logo，手机 H5 顶栏和登录页只有临时线条 SVG，README/部署文档也没有统一品牌标识。需要设计一枚可识别的「帮开门」logo，并让桌面图标、桌面界面、手机 H5 与文档使用同一套品牌资产。

## What Changes

- 设计并落地唯一矢量 logo 母版：「门 + 声波门铃」图形，延续现有蓝渐变视觉；同时生成桌面应用图标（PNG/ICNS/ICO）和 H5 所需尺寸（favicon、apple-touch-icon、192/512 图标）。
- 桌面端：登录页、主界面、设置页与侧栏使用新 logo，替换 emoji 与占位标记；重新生成并验证 macOS/Windows 应用图标。
- 手机 H5：登录页、顶栏使用新 logo，补充 favicon、apple-touch-icon、PWA manifest 与图标资源。
- README 与部署文档展示新 logo，并补充品牌资产的位置与同步方式。
- 增加品牌资产同步脚本、Makefile 目标、架构护栏与品牌冒烟脚本，防止母版与派生产物漂移。

## Capabilities

### New Capabilities
- `brand-identity`: 帮开门品牌标识的唯一母版、跨端派生规则、桌面端与 H5 应用位置及验收约束。

### Modified Capabilities
（无：登录、求助、头像、实时状态等既有需求不变。）

## Impact

- 构建与图标：`build/appicon.png`、`build/darwin/icons.icns`、`build/windows/icon.ico`
- 桌面前端：`frontend/src/` 下的品牌组件、登录页、主界面、设置页与侧栏
- 手机 H5：`h5/index.html`、`h5/public/`、`h5/src/` 下的登录页与顶栏
- 资产与脚本：`assets/brand/`、`scripts/`、`Makefile`
- 文档：`README.md`、`docs/帮开门部署.md`、`docs/images/`
- 护栏：`internal/guard/`