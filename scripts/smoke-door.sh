#!/usr/bin/env bash
# ==========================================================================
# smoke-door.sh — 「帮开门」三端冒烟测试
# --------------------------------------------------------------------------
# 目标：构建 H5 + Go 服务端，用临时端口 / 临时 DB / 短 TTL / 临时头像目录
# 启动真实二进制，覆盖登录、头像、WS 鉴权与快照、在线状态、点名与全员路由、
# 接单/已开门、权限、重复请求、取消、过期与无在线成员广播。
# 结束后清理进程与临时目录；任何断言失败非 0 退出。
# ==========================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

for cmd in go node npm; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "错误：找不到 $cmd 命令，无法执行冒烟测试" >&2
    exit 1
  fi
done

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/bangkaimen-smoke.XXXXXX")"
SERVER_PID=""
cleanup() {
  if [ -n "${SERVER_PID:-}" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

echo "==> 1/4 构建 H5 ..."
(
  cd "$ROOT/h5"
  if [ ! -d node_modules ]; then
    npm install --no-audit --no-fund
  fi
  npm run build >/dev/null
)

echo "==> 2/4 构建服务端 ..."
mkdir -p "$TMP_DIR/data" "$TMP_DIR/avatars"
go build -o "$TMP_DIR/bangkaimen-server" ./server/cmd/server

echo "==> 3/4 启动服务端（临时 config.yaml / 端口 / DB / 头像目录）..."
PASSWORD="smoke-pass-$$"
PORT=$((18000 + RANDOM % 20000))
cat > "$TMP_DIR/config.yaml" <<YAML
server:
  host: "127.0.0.1"
  port: $PORT
  db_path: "$TMP_DIR/data/bang.db"
auth:
  shared_password: "$PASSWORD"
  session_ttl: "720h"
door:
  request_ttl: "30s"
avatar:
  base_url: "/avatars/"
  dir: "$TMP_DIR/avatars"
  ext: "png"
YAML
"$TMP_DIR/bangkaimen-server" -config "$TMP_DIR/config.yaml" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!

BASE_URL=""
for _ in $(seq 1 100); do
  ADDR="$(grep -oE 'addr=127\.0\.0\.1:[0-9]+' "$TMP_DIR/server.log" | head -1 || true)"
  if [ -n "$ADDR" ]; then
    BASE_URL="http://${ADDR#addr=}"
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    echo "错误：服务端启动后立即退出，日志如下：" >&2
    cat "$TMP_DIR/server.log" >&2
    exit 1
  fi
  sleep 0.1
done
if [ -z "$BASE_URL" ]; then
  echo "错误：等待服务端监听地址超时，日志如下：" >&2
  cat "$TMP_DIR/server.log" >&2
  exit 1
fi
echo "    服务端监听 $BASE_URL"

echo "==> 4/4 执行协议断言 ..."
if ! BASE_URL="$BASE_URL" PASSWORD="$PASSWORD" AVATAR_DIR="$TMP_DIR/avatars" node --input-type=module <<'NODE'
import fs from 'node:fs'
import path from 'node:path'

const BASE = process.env.BASE_URL
const PASSWORD = process.env.PASSWORD
const AVATAR_DIR = process.env.AVATAR_DIR

let checks = 0
function ok(step) {
  checks += 1
  console.log(`  ✓ ${step}`)
}
function assert(cond, message) {
  if (!cond) throw new Error(`断言失败：${message}`)
}

async function request(method, pathname, { token, body } = {}) {
  const headers = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (token) headers.Authorization = `Bearer ${token}`
  const res = await fetch(BASE + pathname, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let data = null
  const text = await res.text()
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    data = text
  }
  return { status: res.status, data, headers: res.headers }
}

async function login(name) {
  const res = await request('POST', '/api/auth/login', {
    body: { english_name: name, password: PASSWORD },
  })
  assert(res.status === 200, `登录 ${name} 期望 200，实际 ${res.status}: ${JSON.stringify(res.data)}`)
  return res.data
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function waitFor(fn, { timeout = 3000, interval = 20, label = '条件' } = {}) {
  const deadline = Date.now() + timeout
  let lastErr
  while (Date.now() < deadline) {
    try {
      const value = await fn()
      if (value) return value
    } catch (err) {
      lastErr = err
    }
    await sleep(interval)
  }
  throw new Error(`等待 ${label} 超时${lastErr ? `：${lastErr.message}` : ''}`)
}

async function openWS(token, { client = 'desktop', screenLocked = false, manual = 'auto', waitSnapshot = true } = {}) {
  const ws = new WebSocket(BASE.replace(/^http/, 'ws') + '/ws')
  const conn = { ws, frames: [], closeCode: null, closed: false }
  ws.addEventListener('message', (ev) => {
    try {
      conn.frames.push(JSON.parse(typeof ev.data === 'string' ? ev.data : Buffer.from(ev.data).toString()))
    } catch {
      // 忽略非 JSON 帧
    }
  })
  ws.addEventListener('close', (ev) => {
    conn.closeCode = ev.code
    conn.closed = true
  })
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('WS 打开超时')), 3000)
    ws.addEventListener('open', () => {
      clearTimeout(timer)
      resolve()
    })
    ws.addEventListener('error', () => {
      clearTimeout(timer)
      reject(new Error('WS 连接失败'))
    })
  })
  ws.send(
    JSON.stringify({
      type: 'auth',
      data: { token, client, screen_locked: screenLocked, manual_status: manual },
    }),
  )
  if (!waitSnapshot) return conn
  const frame = await waitFor(
    () => conn.frames.find((f) => f.type === 'snapshot'),
    { label: 'snapshot 帧' },
  )
  conn.snapshot = frame.data
  return conn
}

function waitFrame(conn, predicate, label, timeout = 3000) {
  return waitFor(() => conn.frames.find(predicate), { label, timeout })
}

function sendClientState(conn, screenLocked, manual) {
  conn.ws.send(JSON.stringify({ type: 'client_state', data: { screen_locked: screenLocked, manual_status: manual } }))
}

let aliceWS
let bobWS
try {
  // ---------- 健康检查与静态页面 ----------
  const health = await request('GET', '/healthz')
  assert(health.status === 200 && health.data?.ok === true, `/healthz 返回 ${health.status} ${JSON.stringify(health.data)}`)
  const index = await request('GET', '/')
  assert(index.status === 200 && typeof index.data === 'string' && /<div id="app">/.test(index.data), '根路径未返回 H5 页面')
  ok('健康检查 200 与内嵌 H5 首页 200')

  // ---------- 登录与错误口令 ----------
  const bad = await request('POST', '/api/auth/login', {
    body: { english_name: 'alice', password: 'wrong-password' },
  })
  assert(bad.status === 401 && bad.data?.error?.code === 'INVALID_CREDENTIALS', `错口令期望 401 INVALID_CREDENTIALS，实际 ${bad.status} ${JSON.stringify(bad.data)}`)
  const alice = await login('alice')
  const bob = await login('bob')
  assert(alice.token && bob.token && alice.member.id !== bob.member.id, '登录令牌或成员 ID 异常')
  assert(alice.member.avatar_url === '/avatars/alice.png', `头像 URL 异常：${alice.member.avatar_url}`)
  ok('错误口令 401、登录两个成员（alice / bob）与头像 URL 拼接')

  // ---------- 头像静态目录 ----------
  const avatarMissing = await request('GET', '/avatars/alice.png')
  assert(avatarMissing.status === 404, `不存在的头像期望 404，实际 ${avatarMissing.status}`)
  const listDir = await request('GET', '/avatars/')
  assert(listDir.status === 404, `头像目录列表期望 404，实际 ${listDir.status}`)
  fs.writeFileSync(path.join(AVATAR_DIR, 'alice.png'), Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64'))
  const avatarExists = await request('GET', '/avatars/alice.png')
  assert(avatarExists.status === 200, `存在的头像期望 200，实际 ${avatarExists.status}`)
  ok('头像 404 / 目录 404 / 放置文件后 200')

  // ---------- WS 鉴权失败 ----------
  const badWS = await openWS('bad-token', { waitSnapshot: false })
  const badFrame = await waitFor(() => badWS.frames.find((f) => f.type === 'error'), { label: 'UNAUTHORIZED 错误帧' })
  assert(badFrame.data?.code === 'UNAUTHORIZED', `错误帧 code 期望 UNAUTHORIZED，实际 ${JSON.stringify(badFrame.data)}`)
  await waitFor(() => badWS.closed, { label: 'WS 4001 关闭' })
  assert(badWS.closeCode === 4001, `WS 关闭码期望 4001，实际 ${badWS.closeCode}`)
  ok('WS 非法令牌收到 UNAUTHORIZED 错误帧并以 4001 关闭')

  // ---------- 桌面连接、快照与在线状态 ----------
  aliceWS = await openWS(alice.token, { client: 'desktop', screenLocked: false, manual: 'auto' })
  assert(aliceWS.snapshot.me.english_name === 'alice' && aliceWS.snapshot.me.presence === 'at_desk', 'alice 初始快照状态异常')
  bobWS = await openWS(bob.token, { client: 'desktop', screenLocked: false, manual: 'auto' })
  const bobMember = bobWS.snapshot.members.find((m) => m.english_name === 'bob')
  assert(bobMember?.presence === 'at_desk', `bob 初始快照状态异常：${JSON.stringify(bobMember)}`)
  await waitFrame(
    aliceWS,
    (f) => f.type === 'presence.changed' && f.data?.english_name === 'bob' && f.data?.presence === 'at_desk',
    'alice 收到 bob at_desk 广播',
  )
  ok('两个桌面客户端鉴权成功、收到 snapshot，并广播成员 at_desk')

  // ---------- 锁屏与手动勿扰状态变化 ----------
  sendClientState(bobWS, true, 'auto')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'presence.changed' && f.data?.english_name === 'bob' && f.data?.presence === 'away',
    'bob 锁屏后广播 away',
  )
  sendClientState(bobWS, false, 'auto')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'presence.changed' && f.data?.english_name === 'bob' && f.data?.presence === 'at_desk',
    'bob 解锁后广播 at_desk',
  )
  sendClientState(bobWS, false, 'dnd')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'presence.changed' && f.data?.english_name === 'bob' && f.data?.presence === 'dnd',
    'bob 切换勿扰后广播 dnd',
  )
  sendClientState(bobWS, false, 'auto')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'presence.changed' && f.data?.english_name === 'bob' && f.data?.presence === 'at_desk',
    'bob 恢复自动后广播 at_desk',
  )
  ok('锁屏/解锁/手动勿扰/恢复自动均实时广播 presence.changed')

  // ---------- 点名求助：重复活跃、权限、接单、开门 ----------
  const created = await request('POST', '/api/requests', {
    token: alice.token,
    body: { scope: 'member', target_member_id: bob.member.id, message: '冒烟点名求助' },
  })
  assert(created.status === 201 && created.data?.status === 'pending', `创建点名求助异常：${created.status} ${JSON.stringify(created.data)}`)
  const memberReqId = created.data.id
  await waitFrame(
    bobWS,
    (f) => f.type === 'request.created' && f.data?.id === memberReqId,
    'bob 收到点名 request.created',
  )
  const dup = await request('POST', '/api/requests', {
    token: alice.token,
    body: { scope: 'all', message: '重复请求' },
  })
  assert(dup.status === 409 && dup.data?.error?.code === 'ACTIVE_REQUEST_EXISTS', `重复活跃请求期望 409 ACTIVE_REQUEST_EXISTS，实际 ${dup.status} ${JSON.stringify(dup.data)}`)
  const forbiddenAccept = await request('POST', `/api/requests/${memberReqId}/accept`, { token: alice.token })
  assert(forbiddenAccept.status === 403 && forbiddenAccept.data?.error?.code === 'FORBIDDEN', `发起人接单期望 403 FORBIDDEN，实际 ${forbiddenAccept.status} ${JSON.stringify(forbiddenAccept.data)}`)
  const forbiddenOpen = await request('POST', `/api/requests/${memberReqId}/open`, { token: alice.token })
  assert(forbiddenOpen.status === 403 && forbiddenOpen.data?.error?.code === 'FORBIDDEN', `发起人开门期望 403 FORBIDDEN，实际 ${forbiddenOpen.status} ${JSON.stringify(forbiddenOpen.data)}`)
  const accepted = await request('POST', `/api/requests/${memberReqId}/accept`, { token: bob.token })
  assert(accepted.status === 200 && accepted.data?.status === 'accepted' && accepted.data?.accepted_by === bob.member.id, `bob 接单异常：${accepted.status} ${JSON.stringify(accepted.data)}`)
  const acceptedAgain = await request('POST', `/api/requests/${memberReqId}/accept`, { token: bob.token })
  assert(acceptedAgain.status === 200 && acceptedAgain.data?.status === 'accepted', 'bob 重复接单应幂等 200')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'request.updated' && f.data?.id === memberReqId && f.data?.status === 'accepted',
    'alice 收到 accepted 更新',
  )
  const opened = await request('POST', `/api/requests/${memberReqId}/open`, { token: bob.token })
  assert(opened.status === 200 && opened.data?.status === 'opened' && opened.data?.opened_by === bob.member.id, `bob 开门异常：${opened.status} ${JSON.stringify(opened.data)}`)
  const openedAgain = await request('POST', `/api/requests/${memberReqId}/open`, { token: bob.token })
  assert(openedAgain.status === 200 && openedAgain.data?.status === 'opened', 'bob 重复开门应幂等 200')
  await waitFrame(
    aliceWS,
    (f) => f.type === 'request.updated' && f.data?.id === memberReqId && f.data?.status === 'opened',
    'alice 收到 opened 更新',
  )
  const acceptAfterOpen = await request('POST', `/api/requests/${memberReqId}/accept`, { token: bob.token })
  assert(acceptAfterOpen.status === 409 && acceptAfterOpen.data?.error?.code === 'INVALID_STATE', `终态接单期望 409 INVALID_STATE，实际 ${acceptAfterOpen.status} ${JSON.stringify(acceptAfterOpen.data)}`)
  ok('点名求助：重复活跃 409、发起人 403、目标接单/开门幂等与 WS 更新')

  // ---------- 全员求助：非发起人可接单/开门、取消权限 ----------
  const allReq = await request('POST', '/api/requests', {
    token: bob.token,
    body: { scope: 'all', message: '' },
  })
  assert(allReq.status === 201 && allReq.data?.status === 'pending', `创建全员求助异常：${allReq.status} ${JSON.stringify(allReq.data)}`)
  assert(allReq.data.message === '我在门外，帮我开一下门', `默认求助文案异常：${allReq.data.message}`)
  const allReqId = allReq.data.id
  await waitFrame(
    aliceWS,
    (f) => f.type === 'request.created' && f.data?.id === allReqId,
    'alice 收到全员 request.created',
  )
  const allAccepted = await request('POST', `/api/requests/${allReqId}/accept`, { token: alice.token })
  assert(allAccepted.status === 200 && allAccepted.data?.status === 'accepted' && allAccepted.data?.accepted_by === alice.member.id, `全员求助接单异常：${allAccepted.status} ${JSON.stringify(allAccepted.data)}`)
  const allOpened = await request('POST', `/api/requests/${allReqId}/open`, { token: alice.token })
  assert(allOpened.status === 200 && allOpened.data?.status === 'opened', `全员求助开门异常：${allOpened.status} ${JSON.stringify(allOpened.data)}`)
  ok('全员求助：默认文案、非发起人接单与开门')

  const cancelReq = await request('POST', '/api/requests', {
    token: alice.token,
    body: { scope: 'all', message: '待取消求助' },
  })
  assert(cancelReq.status === 201, `创建取消测试求助异常：${cancelReq.status} ${JSON.stringify(cancelReq.data)}`)
  const cancelId = cancelReq.data.id
  const cancelByOther = await request('POST', `/api/requests/${cancelId}/cancel`, { token: bob.token })
  assert(cancelByOther.status === 403 && cancelByOther.data?.error?.code === 'FORBIDDEN', `非发起人取消期望 403 FORBIDDEN，实际 ${cancelByOther.status} ${JSON.stringify(cancelByOther.data)}`)
  const cancelled = await request('POST', `/api/requests/${cancelId}/cancel`, { token: alice.token })
  assert(cancelled.status === 200 && cancelled.data?.status === 'cancelled', `发起人取消失败：${cancelled.status} ${JSON.stringify(cancelled.data)}`)
  const cancelledAgain = await request('POST', `/api/requests/${cancelId}/cancel`, { token: alice.token })
  assert(cancelledAgain.status === 200 && cancelledAgain.data?.status === 'cancelled', '重复取消应幂等 200')
  const acceptCancelled = await request('POST', `/api/requests/${cancelId}/accept`, { token: bob.token })
  assert(acceptCancelled.status === 409 && acceptCancelled.data?.error?.code === 'INVALID_STATE', `已取消后再接单期望 409 INVALID_STATE，实际 ${acceptCancelled.status} ${JSON.stringify(acceptCancelled.data)}`)
  ok('取消求助：非发起人 403、发起人取消幂等、终态再接单 409')

  // ---------- 过期 ----------
  const expireReq = await request('POST', '/api/requests', {
    token: bob.token,
    body: { scope: 'all', message: '等待过期' },
  })
  assert(expireReq.status === 201, `创建过期测试求助异常：${expireReq.status} ${JSON.stringify(expireReq.data)}`)
  const expireId = expireReq.data.id
  await waitFrame(
    aliceWS,
    (f) => f.type === 'request.updated' && f.data?.id === expireId && f.data?.status === 'expired',
    'alice 收到 expired 更新',
    40000,
  )
  const history = await request('GET', '/api/requests?limit=10', { token: alice.token })
  assert(history.status === 200, `查询最近记录异常：${history.status}`)
  const historyList = Array.isArray(history.data) ? history.data : history.data?.requests || []
  assert(historyList.some((r) => r.id === expireId && r.status === 'expired'), '最近记录中未找到已过期求助')
  ok('求助到期自动置为 expired 并广播、进入最近记录')

  // ---------- 无在线桌面成员时全员广播 409 ----------
  aliceWS.ws.close()
  bobWS.ws.close()
  await waitFor(() => aliceWS.closed && bobWS.closed, { label: 'WS 关闭' })
  const noOnline = await waitFor(
    async () => {
      const res = await request('POST', '/api/requests', {
        token: alice.token,
        body: { scope: 'all', message: '无人在线' },
      })
      if (res.status === 409 && res.data?.error?.code === 'NO_ONLINE_MEMBERS') return res
      if (res.status === 201) {
        await request('POST', `/api/requests/${res.data.id}/cancel`, { token: alice.token })
      }
      return null
    },
    { timeout: 5000, interval: 100, label: 'NO_ONLINE_MEMBERS 409' },
  )
  assert(noOnline.status === 409, '无在线成员广播未返回 409')
  ok('无在线桌面连接时全员广播返回 409 NO_ONLINE_MEMBERS')

  console.log(`冒烟断言全部通过（${checks} 组）`)
} finally {
  try {
    aliceWS?.ws.close()
    bobWS?.ws.close()
  } catch {
    // ignore
  }
}
NODE
then
  echo "错误：协议断言失败，服务端日志如下：" >&2
  tail -n 80 "$TMP_DIR/server.log" >&2 || true
  exit 1
fi

echo "==> 校验服务端优雅退出 ..."
kill -TERM "$SERVER_PID"
set +e
wait "$SERVER_PID"
EXIT_CODE=$?
set -e
SERVER_PID=""
if [ "$EXIT_CODE" -ne 0 ]; then
  echo "错误：服务端收到 SIGTERM 后退出码为 $EXIT_CODE（期望 0），日志如下：" >&2
  tail -n 80 "$TMP_DIR/server.log" >&2 || true
  exit 1
fi
if grep -Eq "$PASSWORD" "$TMP_DIR/server.log"; then
  echo "错误：服务端日志泄露了共用口令" >&2
  exit 1
fi
echo "  ✓ 服务端 SIGTERM 优雅退出（exit 0）且日志未输出口令"
echo ""
echo "帮开门冒烟测试通过 ✓"