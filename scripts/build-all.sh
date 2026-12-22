#!/usr/bin/env bash
# ==========================================================================
# build-all.sh — 一键构建帮开门全部交付物
# --------------------------------------------------------------------------
# 产物统一输出到 dist/：
#   1. Go 服务端可执行文件（已内嵌手机 H5；启动服务端即可直接访问 H5）
#      - 默认构建 Linux/amd64（服务器部署）与当前主机平台（本机直接运行）
#      - 可通过环境变量 SERVER_TARGETS 覆盖，如 SERVER_TARGETS=linux/amd64
#   2. Windows/amd64 桌面客户端
#      - 本机有 makensis 时产 NSIS 安装器；否则降级为可直接运行的单文件 .exe
#   3. macOS 通用桌面客户端（Intel + Apple Silicon）
#      - 仅在 macOS 主机上可构建（Wails 不支持交叉编译 macOS），产出 .dmg
#   4. deploy/ 部署样例与 dist/README.txt、SHA256SUMS.txt
#
# 用法：
#   bash scripts/build-all.sh            # 默认自动递增 patch 版本号
#   AUTO_BUMP_VERSION=0 make dist        # 使用 build/config.yml 当前版本，不递增
#   make dist
# ==========================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# shellcheck source=lib/wails3-common.sh
. "$ROOT/scripts/lib/wails3-common.sh"

APP_NAME="$(bc_read_info productName)"
if [ -z "$APP_NAME" ]; then
  echo "错误：build/config.yml 的 info 段未声明 productName" >&2
  exit 1
fi

DIST="$ROOT/dist"
HOST_OS="$(uname -s)"
HOST_GOOS="$(go env GOOS 2>/dev/null || true)"
HOST_GOARCH="$(go env GOARCH 2>/dev/null || true)"
if [ -z "$HOST_GOOS" ] || [ -z "$HOST_GOARCH" ]; then
  echo "错误：找不到 go 或无法读取 GOOS/GOARCH，请先安装 Go 1.25+ 并加入 PATH。" >&2
  exit 1
fi

# ---- 前置工具检查：早失败，避免构建到一半才发现缺依赖 ----
missing=0
for tool in go node npm make curl; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "错误：找不到 $tool，请先安装并加入 PATH。" >&2
    missing=1
  fi
done
if [ "$missing" = 1 ]; then
  exit 1
fi
# 提前校验 wails3 CLI（脚本内部通过 build.sh/package.sh 调用它）
wails3_cli >/dev/null

# 每次全平台打包默认自动递增 patch 版本，保证版本号随更新变化；
# 递增后锁住开关，避免嵌套调用 package.sh 时重复递增。
VERSION="$(bc_auto_bump_version)"
export AUTO_BUMP_VERSION=0

echo "==> 帮开门 ${VERSION} 全平台构建（主机 ${HOST_GOOS}/${HOST_GOARCH}）"

# 每次重新生成 dist，避免旧产物混入；build/bin 同样只放本次构建结果。
rm -rf "$DIST"
mkdir -p "$DIST"
rm -rf build/bin

# ---- 1. 手机 H5：构建后会被 //go:embed 内嵌进 Go 服务端 ----
echo ""
echo "==> [1/4] 构建手机 H5（供 Go 服务端内嵌）"
make build-h5
if [ ! -f server/internal/webui/dist/index.html ]; then
  echo "错误：H5 构建产物缺失：server/internal/webui/dist/index.html" >&2
  exit 1
fi
if ! grep -q 'id="app"' server/internal/webui/dist/index.html || ! grep -q '/assets/' server/internal/webui/dist/index.html; then
  echo "错误：H5 构建产物不是预期的生产 index.html，请检查 h5/ 构建。" >&2
  exit 1
fi

# ---- 2. Windows/amd64 桌面客户端 ----
echo ""
echo "==> [2/4] 构建 Windows 桌面客户端（amd64）"
WIN_FILE=""
if command -v makensis >/dev/null 2>&1; then
  WAILS_ACTION=package INSTALL_SCOPE=user GOOS=windows GOARCH=amd64 bash scripts/build.sh
  WIN_SRC="build/bin/${APP_NAME}-amd64-installer.exe"
  WIN_FILE="${APP_NAME}-${VERSION}-windows-amd64-setup.exe"
  cp "$WIN_SRC" "$DIST/$WIN_FILE"
else
  echo "提示：未找到 makensis（NSIS），生成可直接运行的 Windows 64 位 .exe（非安装器）。"
  echo "      需要安装器时请先安装：macOS → brew install makensis"
  GOOS=windows GOARCH=amd64 bash scripts/build.sh
  WIN_SRC="build/bin/${APP_NAME}.exe"
  WIN_FILE="${APP_NAME}-${VERSION}-windows-amd64.exe"
  cp "$WIN_SRC" "$DIST/$WIN_FILE"
fi

# ---- 3. macOS 通用桌面客户端 ----
echo ""
echo "==> [3/4] 构建 macOS 桌面客户端"
MAC_FILE=""
if [ "$HOST_OS" = "Darwin" ]; then
  bash scripts/package.sh macos
  MAC_SRC="build/bin/${APP_NAME}.dmg"
  MAC_FILE="${APP_NAME}-${VERSION}-macos-universal.dmg"
  cp "$MAC_SRC" "$DIST/$MAC_FILE"
else
  echo "⚠ 当前主机不是 macOS，跳过 macOS 客户端（Wails 不支持交叉编译 macOS）。" >&2
fi

# ---- 4. Go 服务端可执行文件（H5 已内嵌）----
echo ""
echo "==> [4/4] 构建 Go 服务端（内嵌 H5）"
SERVER_TARGETS="${SERVER_TARGETS:-}"
declare -a TARGETS
if [ -n "$SERVER_TARGETS" ]; then
  IFS=',' read -r -a TARGETS <<< "$SERVER_TARGETS"
else
  TARGETS=("linux/amd64")
  if [ "${HOST_GOOS}/${HOST_GOARCH}" != "linux/amd64" ]; then
    TARGETS+=("${HOST_GOOS}/${HOST_GOARCH}")
  fi
fi

HOST_SERVER_BIN=""
for target in "${TARGETS[@]}"; do
  target="$(printf '%s' "$target" | tr -d '[:space:]')"
  [ -n "$target" ] || continue
  goos="${target%/*}"
  goarch="${target#*/}"
  if [ "$goos" = "$target" ] || [ -z "$goarch" ]; then
    echo "错误：SERVER_TARGETS 中的目标格式应为 os/arch，收到 '$target'" >&2
    exit 1
  fi
  ext=""
  [ "$goos" = "windows" ] && ext=".exe"
  out="$DIST/bangkaimen-server-${VERSION}-${goos}-${goarch}${ext}"
  echo "  → ${goos}/${goarch}: $(basename "$out")"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
    go build -trimpath -ldflags="-s -w" -o "$out" ./server/cmd/server
  if [ "$goos" = "$HOST_GOOS" ] && [ "$goarch" = "$HOST_GOARCH" ]; then
    HOST_SERVER_BIN="$out"
  fi
done

# ---- 运行本机服务端，验证「执行 Go 服务即可打开内嵌 H5」 ----
verify_embedded_h5() {
  local bin="$1"
  local tmpdir port pid ok=0 i
  tmpdir="$(mktemp -d)"
  port=$((18000 + RANDOM % 20000))

  cat > "$tmpdir/config.yaml" <<YAML
server:
  host: "127.0.0.1"
  port: $port
  db_path: "$tmpdir/bang.db"
auth:
  shared_password: "build-all-verify-password"
  session_ttl: "720h"
door:
  request_ttl: "120s"
avatar:
  base_url: "/avatars/"
  dir: "$tmpdir/avatars"
  ext: "png"
YAML
  "$bin" -config "$tmpdir/config.yaml" >"$tmpdir/server.log" 2>&1 &
  pid=$!

  for i in $(seq 1 50); do
    if curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; then
      ok=1
      break
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      break
    fi
    sleep 0.2
  done

  if [ "$ok" != 1 ]; then
    echo "错误：本机服务端启动失败，日志如下：" >&2
    cat "$tmpdir/server.log" >&2 || true
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
    rm -rf "$tmpdir"
    return 1
  fi

  local page
  page="$(curl -fsS "http://127.0.0.1:$port/")"
  printf '%s' "$page" | grep -q 'id="app"' || { echo "错误：服务端根路径未返回内嵌 H5 页面" >&2; kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -rf "$tmpdir"; return 1; }
  printf '%s' "$page" | grep -q '/assets/' || { echo "错误：H5 页面未引用构建后的 /assets/ 资源" >&2; kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -rf "$tmpdir"; return 1; }
  curl -fsS "http://127.0.0.1:$port/favicon.svg" >/dev/null || { echo "错误：内嵌 H5 favicon.svg 无法访问" >&2; kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -rf "$tmpdir"; return 1; }
  curl -fsS "http://127.0.0.1:$port/manifest.webmanifest" >/dev/null || { echo "错误：内嵌 H5 manifest.webmanifest 无法访问" >&2; kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -rf "$tmpdir"; return 1; }

  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  rm -rf "$tmpdir"
  echo "  ✓ 已启动本机服务端验证：/ 返回内嵌 H5，/assets/ 资源与 PWA 文件可访问"
}

if [ -n "$HOST_SERVER_BIN" ]; then
  echo ""
  echo "==> 验证内嵌 H5（本机服务端）"
  verify_embedded_h5 "$HOST_SERVER_BIN"
else
  echo "提示：SERVER_TARGETS 未包含当前主机平台，跳过本机运行验证。" >&2
fi

# ---- 附带部署样例与说明 ----
if [ -d deploy ]; then
  cp -R deploy "$DIST/deploy"
fi

{
  echo "帮开门 ${VERSION} 构建产物"
  echo "生成时间：$(date '+%Y-%m-%d %H:%M:%S %z')"
  echo "构建主机：${HOST_GOOS}/${HOST_GOARCH}"
  echo ""
  echo "文件说明："
  for f in "$DIST"/bangkaimen-server-*; do
    [ -f "$f" ] || continue
    echo "  $(basename "$f")    Go 服务端可执行文件（已内嵌手机 H5）"
  done
  [ -n "$WIN_FILE" ] && echo "  $WIN_FILE    Windows/amd64 桌面客户端"
  [ -n "$MAC_FILE" ] && echo "  $MAC_FILE    macOS 通用桌面客户端（Intel + Apple Silicon）"
  echo "  deploy/     config.yaml.example / systemd / Caddy 部署样例"
  echo ""
  echo "启动服务端（以 Linux 部署为例）："
  echo "  cp deploy/config.yaml.example config.yaml"
  echo "  # 编辑 config.yaml：修改 auth.shared_password，按需修改 server.host / server.port"
  echo "  ./bangkaimen-server-${VERSION}-linux-amd64 -config config.yaml"
  echo ""
  echo "手机 H5 已内嵌在 Go 服务端中：启动服务端后访问 http://<server.host>:<server.port>（默认 8080）即可，无需单独部署 h5/。"
  echo "生产环境请按 deploy/ 与 docs/帮开门部署.md 配置 HTTPS、systemd 与 Caddy。"
} > "$DIST/README.txt"

# SHA256 校验（不包含 README.txt 与校验文件自身）
(
  cd "$DIST"
  : > SHA256SUMS.txt
  for f in *; do
    [ -f "$f" ] || continue
    [ "$f" = "SHA256SUMS.txt" ] && continue
    [ "$f" = "README.txt" ] && continue
    if command -v shasum >/dev/null 2>&1; then
      shasum -a 256 "$f" >> SHA256SUMS.txt
    else
      sha256sum "$f" >> SHA256SUMS.txt
    fi
  done
)

echo ""
echo "✓ 构建完成，产物目录：$DIST"
ls -lh "$DIST"
