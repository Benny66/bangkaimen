#!/usr/bin/env bash
# ==========================================================================
# sync-brand-assets.sh — 从唯一母版 assets/brand/logo.svg 生成全端品牌资产
#
# 唯一真相：assets/brand/logo.svg。
# 所有派生产物都由本脚本重写，禁止手改：
#   build/appicon.png（1024）→ wails3 生成 darwin/icons.icns、windows/icon.ico
#   frontend/src/assets/logo.svg、h5/src/assets/logo.svg
#   h5/public/favicon.svg、favicon-32.png、apple-touch-icon.png、icon-192/512.png
#   docs/images/logo.png（512）
#
# 用法：make brand-assets（或直接执行本脚本）
# 依赖：rsvg-convert、wails3（安装在 $(go env GOPATH)/bin 或 PATH 中）
# ==========================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

MASTER="assets/brand/logo.svg"
if [ ! -f "$MASTER" ]; then
  echo "错误：找不到品牌母版 $MASTER" >&2
  exit 1
fi

if ! command -v rsvg-convert >/dev/null 2>&1; then
  echo "错误：缺少 rsvg-convert（macOS: brew install librsvg）" >&2
  exit 1
fi

WAILS3="${WAILS3:-}"
if [ -z "$WAILS3" ]; then
  if command -v wails3 >/dev/null 2>&1; then
    WAILS3="$(command -v wails3)"
  else
    GOPATH_DIR="$(go env GOPATH 2>/dev/null || true)"
    for candidate in "${GOPATH_DIR:+$GOPATH_DIR/bin/wails3}" "$HOME/go/bin/wails3"; do
      if [ -n "$candidate" ] && [ -x "$candidate" ]; then
        WAILS3="$candidate"
        break
      fi
    done
  fi
fi
if [ -z "$WAILS3" ] || [ ! -x "$WAILS3" ]; then
  echo "错误：找不到 wails3（请安装到 PATH 或 \$(go env GOPATH)/bin）" >&2
  exit 1
fi

mkdir -p build/darwin build/windows frontend/src/assets h5/src/assets h5/public docs/images

echo "==> 生成桌面应用图标"
rsvg-convert -w 1024 -h 1024 "$MASTER" -o build/appicon.png
(cd build && "$WAILS3" generate icons -input appicon.png -macfilename darwin/icons.icns -windowsfilename windows/icon.ico)

echo "==> 同步前端 SVG 资产"
cp "$MASTER" frontend/src/assets/logo.svg
cp "$MASTER" h5/src/assets/logo.svg

echo "==> 生成 H5 图标与文档展示图"
cp "$MASTER" h5/public/favicon.svg
rsvg-convert -w 32 -h 32 "$MASTER" -o h5/public/favicon-32.png
rsvg-convert -w 180 -h 180 "$MASTER" -o h5/public/apple-touch-icon.png
rsvg-convert -w 192 -h 192 "$MASTER" -o h5/public/icon-192.png
rsvg-convert -w 512 -h 512 "$MASTER" -o h5/public/icon-512.png
rsvg-convert -w 512 -h 512 "$MASTER" -o docs/images/logo.png

echo "品牌资产已同步："
ls -lh build/appicon.png build/darwin/icons.icns build/windows/icon.ico \
  h5/public/favicon-32.png h5/public/apple-touch-icon.png h5/public/icon-192.png h5/public/icon-512.png \
  docs/images/logo.png
