#!/usr/bin/env bash
# ==========================================================================
# smoke-brand.sh — 「帮开门」品牌资产冒烟测试
# --------------------------------------------------------------------------
# 用一条命令校验：
#   1. 唯一母版 assets/brand/logo.svg 与前端/H5 派生 SVG 逐字节一致
#   2. 桌面图标、H5 图标、文档展示图全部存在
#   3. H5 index/manifest 与桌面 BrandMark 接线未丢失（由 Go 护栏复核）
# 不依赖 rsvg-convert / wails3；派生产物已入库，常规验收无需重新生成。
# ==========================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if ! command -v go >/dev/null 2>&1; then
  echo "错误：找不到 go 命令，无法执行品牌护栏测试" >&2
  exit 1
fi

MASTER="assets/brand/logo.svg"
if [ ! -f "$MASTER" ]; then
  echo "错误：找不到品牌母版 $MASTER" >&2
  exit 1
fi

echo "==> 1/3 校验派生 SVG 与母版同步 ..."
for copy in frontend/src/assets/logo.svg h5/src/assets/logo.svg h5/public/favicon.svg; do
  if [ ! -f "$copy" ]; then
    echo "错误：缺少派生 SVG $copy（请运行 make brand-assets）" >&2
    exit 1
  fi
  if ! cmp -s "$MASTER" "$copy"; then
    echo "错误：$copy 与母版 $MASTER 不一致（请运行 make brand-assets）" >&2
    exit 1
  fi
done

echo "==> 2/3 校验必需品牌资产存在 ..."
required_files=(
  build/appicon.png
  build/darwin/icons.icns
  build/windows/icon.ico
  h5/public/favicon.svg
  h5/public/favicon-32.png
  h5/public/apple-touch-icon.png
  h5/public/icon-192.png
  h5/public/icon-512.png
  h5/public/manifest.webmanifest
  docs/images/logo.png
  scripts/sync-brand-assets.sh
)
for file in "${required_files[@]}"; do
  if [ ! -s "$file" ]; then
    echo "错误：品牌资产 $file 不存在或为空（请运行 make brand-assets）" >&2
    exit 1
  fi
done

echo "==> 3/3 运行品牌接线护栏 ..."
go test ./internal/guard/ -run 'TestBrandAssetsStayInSync|TestH5BrandAssetsWired|TestDesktopBrandAssetsWired' -count=1 -v

echo "品牌冒烟通过：母版、派生图标、H5/桌面接线一致。"
