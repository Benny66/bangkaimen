#!/usr/bin/env bash
# ==========================================================================
# smoke-windows-fix.sh — Windows 客户端「状态恒暂离 / 点名只弹控制台」修复冒烟
# --------------------------------------------------------------------------
# 一条命令验证：
#   1. WTSINFOEXW 固定偏移解析回归（解锁活跃会话不得误判为锁屏）
#   2. internal/door 定向单测（锁屏状态机 / 提示音准备）
#   3. internal/door 源码不再通过 PowerShell 等控制台进程播放提示音
#   4. Windows 桌面端交叉编译通过（保留 -H windowsgui 构建入口）
# 用法：bash scripts/smoke-windows-fix.sh
# ==========================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

GO_BIN="${GO_BIN:-go}"
if ! command -v "$GO_BIN" >/dev/null 2>&1; then
  echo "错误：找不到 go 命令，请先安装 Go 或把 go 加入 PATH" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT
LOG="$TMP_DIR/smoke.log"

echo "==> 1/4 WTS 解析与锁屏/提示音定向单测 ..."
"$GO_BIN" test ./internal/door/... \
  -run 'TestParseWTSInfoEx|TestWTSInfoExOffsets|TestLockState|TestControllerPollScreen|TestEmbeddedAlertSound' \
  -v >"$LOG" 2>&1 || { cat "$LOG"; exit 1; }
grep -E '^(=== RUN|--- PASS|--- FAIL|PASS|FAIL|ok)' "$LOG" | tail -n 8

echo "==> 2/4 检查 internal/door 不含 powershell 调用 ..."
if grep -RIn --include='*.go' -i 'powershell' internal/door >"$TMP_DIR/powershell.log" 2>&1; then
  cat "$TMP_DIR/powershell.log" >&2
  echo "错误：internal/door 仍存在 powershell 引用，Windows 上会弹出控制台窗口" >&2
  exit 1
fi
echo "  ✓ 未发现 powershell 引用"

echo "==> 3/4 Windows 桌面端交叉编译（-H windowsgui）..."
if [ ! -d frontend/dist ]; then
  echo "错误：frontend/dist 不存在，请先执行 cd frontend && npm install && npm run build" >&2
  exit 1
fi
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 "$GO_BIN" build \
  -tags production -trimpath -buildvcs=false \
  -ldflags='-w -s -H windowsgui' \
  -o "$TMP_DIR/bangkaimeng.exe" . >"$LOG" 2>&1 || { cat "$LOG"; exit 1; }
if [ ! -s "$TMP_DIR/bangkaimeng.exe" ]; then
  echo "错误：Windows 交叉编译产物为空" >&2
  exit 1
fi
SIZE="$(wc -c < "$TMP_DIR/bangkaimeng.exe" | tr -d ' ')"
echo "  ✓ Windows 产物编译通过（${SIZE} 字节）"

echo "==> 4/4 internal/door 全量测试 ..."
"$GO_BIN" test ./internal/door/... >"$LOG" 2>&1 || { cat "$LOG"; exit 1; }
echo "  ✓ internal/door 全部测试通过"

echo "冒烟通过：Windows 锁屏解析、无控制台提示音与 Windows 构建检查全部通过"