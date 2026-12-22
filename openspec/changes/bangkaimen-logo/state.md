# 变更状态

mode: standard
档位: L
形态: 跨端品牌资产（桌面客户端图标/界面 + 手机 H5 + README/文档）
技术栈: SVG 母版 + rsvg-convert + wails3 generate icons + Vue 3/Vite + Wails v3
验收方式: `make brand-assets` + `make test` + `make lint` + `make build` + `make build-h5` + `make smoke-brand` + 浏览器/界面视觉走查（人工确认项留档）
更新: 2026-12-22