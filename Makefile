# 统一命令入口——AI 与人只记 make <target>，不记零散脚本路径。
# 未实现的能力显式失败（exit 1），而非静默通过，避免误导。

# wails3 CLI 装在 $GOPATH/bin 下（可能不在 PATH），动态解析而非硬编码。
# 注意可执行名是 wails3（v2 的 CLI 叫 wails），见 go install .../v3/cmd/wails3。
WAILS := $(shell go env GOPATH)/bin/wails3

# 项目自身的 Go 包（排除 node_modules 里被 npm 拉进来的 Go 代码，如 flatted）。
#
# 刻意用递归展开（=）而非立即展开（:=）：go list 会编译根包，而根包依赖
# frontend/dist；干净检出里该目录不存在，立即展开会让**任何** make 目标
# （包括 make help）都先喷一句 `pattern all:frontend/dist: no matching files found`。
# 递归展开只在使用到它的 recipe 里求值，那时 require-dist 前置检查已通过。
GO_PKGS = $(shell go list ./... | grep -v node_modules)

.PHONY: help dev dev-mcp build test lint smoke package gen verify-gen require-dist \
	build-h5 dev-server dev-h5 build-server test-server smoke-door brand-assets smoke-brand dist build-all

help: ## 列出所有命令及用途
	@echo "可用命令："
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  make %-12s %s\n", $$1, $$2}'

dev: ## 启动开发态（wails3 dev，含前端热更新）
	$(WAILS) dev

# AI 基座：带 MCP 服务的开发态。跑起来后应用会在 127.0.0.1:9099 暴露 MCP，
# Agent 可以 eval 页面 JS、调绑定方法、读 DOM——「改完代码自动验收」靠它。
#
# 【刻意独立成一个 target，不合并进 dev】：mcp 标签会开一个能执行 JS、
# 调用任意绑定方法的本机端口，绝不能是默认行为。唯一受认可的启用方式就是下面
# 这个环境变量——wails3 见到 WAILS_MCP=1 才追加 mcp 标签。
#
# 【这条通道的边界，v3 beta.23 实测】WAILS_MCP=1 只在 `wails3 build` 与 `wails3 dev`
# 上生效——它们分别经由 internal/commands/task_wrapper.go 的 Build() 与 dev.go 读
# envTags() 并导出 EXTRA_TAGS。`wails3 package` **不读**（Package() 只是
# wrapTask("package", …)，不调用 envTags()）。后果：本仓 darwin 的交付路径走 package，
# 所以 `WAILS_MCP=1 make build` 在 macOS 上会【静默地】产出不含 MCP 的产物。
# 要验 MCP 就用本 target；要造带 MCP 的产物请用 `WAILS_MCP=1 wails3 build`。
#
# 该约束由 internal/guard/wiring_test.go 的 TestMCPTagNotInDefaultBuild（源码层）
# 与 TestMCPNotCompiledIntoDefaultBuild（机制层）、scripts/smoke.sh 第 6 步（产物层）共同强制。
dev-mcp: ## 启动开发态并打开 MCP 服务（AI 可操作运行中的应用）
	WAILS_MCP=1 $(WAILS) dev

# 走 scripts/build.sh 而非裸 wails build：版本号需同时注入产物（Info.plist /
# Windows 版本资源）与应用内（app.log / GetAppInfo），后者只能靠 ldflags，
# 且两者必须同源。见 scripts/build.sh 头部说明。
build: ## 编译当前平台产物（快速，.app 不封装 dmg）
	bash scripts/build.sh

# 前置条件：根包（main.go）用 //go:embed 嵌入前端产物，而 frontend/dist 被 gitignore
# ——干净检出里没有它，于是编译根包会失败。报错原文是
#   `main.go:24:12: pattern all:frontend/dist: no matching files found`
# 再配上 `FAIL <模块名> [setup failed]`，看不出真正原因（CI 因此长期红着，
# 本地首次 clone 也会撞上）。故在此显式拦一道并给出修复命令。
require-dist:
	@test -d frontend/dist || { \
	  echo "错误：frontend/dist 不存在。"; \
	  echo "      根包用 //go:embed 嵌入前端产物，编译它需要先构建前端。"; \
	  echo "      修复：cd frontend && npm install && npm run build"; \
	  exit 1; \
	}

test: require-dist ## 运行 Go 测试（含架构护栏、共享协议与服务端）
	go test $(GO_PKGS)

# 前端类型检查不可省：开发态 vite 只剥离类型不做检查，缺了这步类型错误会漂到打包才炸。
# 注意 recipe 内的 `cd frontend` 只影响该行（每行一个 shell），不会泄漏给后续行。
lint: require-dist ## 静态检查（gofmt + Go 护栏与服务端测试 + go vet + 前端 ESLint + TS 类型）
	@test -z "$$(gofmt -l . | grep -v node_modules)" || (echo "gofmt 未通过，请运行 gofmt -w 修复:" && gofmt -l . | grep -v node_modules && exit 1)
	go test ./internal/guard/ ./pkg/... ./server/... && go vet $(GO_PKGS)
	cd frontend && npx eslint "src/**/*.{vue,ts,js}" && npm run typecheck

smoke: ## 冒烟测试（构建 → 启动 → 断言 → 清理）
	bash scripts/smoke.sh

# ---- 帮开门（手机 H5 + Go 服务端 + 桌面客户端）----
build-h5: ## 构建手机 H5 到 server/internal/webui/dist
	cd h5 && { [ -d node_modules ] || npm install --no-audit --no-fund; } && npm run build

dev-server: ## 本地启动帮开门 Go 服务端（默认读取根目录 config.yaml）
	@test -f config.yaml || { echo "请先准备 config.yaml：cp deploy/config.yaml.example config.yaml，并修改 auth.shared_password"; exit 1; }
	go run ./server/cmd/server -config config.yaml

dev-h5: ## 本地启动手机 H5 开发服务（Vite 代理 /api 与 /ws 到 127.0.0.1:8080）
	cd h5 && { [ -d node_modules ] || npm install --no-audit --no-fund; } && npm run dev

build-server: build-h5 ## 构建内嵌 H5 的单二进制服务端到 build/bin/bangkaimen-server
	mkdir -p build/bin
	go build -o build/bin/bangkaimen-server ./server/cmd/server

test-server: ## 运行共享协议与服务端 Go 测试
	go test ./pkg/... ./server/...

smoke-door: ## 帮开门三端冒烟测试（构建 H5 + 服务端 → 启动 → 协议断言 → 清理）
	bash scripts/smoke-door.sh

package: ## 打包真安装包（make package os=windows|macos|linux [scope=user|machine]）
	bash scripts/package.sh $(os) $(scope)

brand-assets: ## 从 assets/brand/logo.svg 同步桌面图标/前端/H5/文档品牌资产
	bash scripts/sync-brand-assets.sh

smoke-brand: ## 品牌资产冒烟测试（母版同步 + 图标存在 + H5/桌面接线护栏）
	bash scripts/smoke-brand.sh

gen: ## 生成新模块（锚点注入 + 幂等）—— make gen name=<module>
	bash scripts/gen.sh $(name)

verify-gen: ## 生成器端到端验证（临时沙箱：生成 2 个模块 → 编译 → 护栏）
	bash scripts/verify-gen.sh

dist: ## 一键构建全部交付物到 dist/（Go 服务端含内嵌 H5 + Windows/macOS 桌面客户端）
	bash scripts/build-all.sh

build-all: dist ## dist 的别名
