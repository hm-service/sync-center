#!/usr/bin/env bash
# 探针：ADMIN_HOST:ADMIN_PORT 独立监听时的分区语义与面板可用性。
# 用法：probe-admin-listen.sh            —— 启动一个独立实例并逐项断言，退出时 kill。
# 依赖：curl、ss、jq。二进制默认 /tmp/rev-core-7f92c9/app/sync-center，配置 /tmp/rev-core-7f92c9/config.yaml。
set -uo pipefail

BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18110}
ADMIN_PORT=${ADMIN_PORT:-18111}
HOST=${ADMIN_HOST_VALUE:-127.0.0.1}
BASE="http://127.0.0.1:$PORT"
ADMIN_BASE="http://$HOST:$ADMIN_PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/adminXXXXXX)
DATA="$WORK/data"
mkdir -p "$DATA"

cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT

AUTH_TOKEN=sync_center_panel_token
READYZ_TOKEN=readyz_token_for_tests
GC_TOKEN=gc_token_2026_ops
GC_GAP=gc_token_2026_ops

start() {
  HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  ADMIN_HOST="$HOST" ADMIN_PORT=$ADMIN_PORT \
  AUTH_TOKEN=$AUTH_TOKEN READYZ_TOKEN=$READYZ_TOKEN GC_TOKEN=$GC_TOKEN \
  SESSION_SIGNING_KEY=session_signing_key_7f3a9c2e5b8d1f4a6c0e9b3d7a2f5c8e \
  "$BIN" >>"$WORK/server.log" 2>&1 &
  PID=$!
  for _ in $(seq 100); do
    if curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && curl -fsS -m 1 "$ADMIN_BASE/auth" >/dev/null 2>&1; then return 0; fi
    sleep 0.1
  done
  echo "server did not become ready"; cat "$WORK/server.log"; return 1
}

code() { curl -s -o "$WORK/body" -w '%{http_code}' -m 5 "$@"; }

echo "== 分区：主监听 $BASE，面板监听 $ADMIN_BASE =="
start || exit 1

printf '%-52s %s\n' 'GET /livez (main)'              "$(code "$BASE/livez")"
printf '%-52s %s\n' 'GET /readyz?token= (main)'       "$(code "$BASE/readyz?token=$READYZ_TOKEN")"
printf '%-52s %s\n' 'GET /v1/metadata w/ token (main)' "$(code -H 'Authorization: Bearer sync_default_rw_2026a' "$BASE/v1/metadata")"
printf '%-52s %s\n' 'GET /auth (main)  [期望 404]'      "$(code "$BASE/auth")"
printf '%-52s %s\n' 'GET /admin (main) [期望 404]'      "$(code "$BASE/admin")"
printf '%-52s %s\n' 'POST /api/auth (main) [期望 404]'  "$(code -X POST -d '{"token":"x"}' "$BASE/api/auth")"
printf '%-52s %s\n' 'GET /admin/api/namespaces (main) [期望 404]' "$(code "$BASE/admin/api/namespaces")"
printf '%-42s %s\n' 'POST /admin/api/gc (main)   [期望 404]' "$(code -X POST -H "Authorization: Bearer $GC_TOKEN" "$BASE/admin/api/gc")"
echo
printf '%-52s %s\n' 'GET /auth (admin)'                 "$(code "$ADMIN_BASE/auth")"
printf '%-52s %s\n' 'POST /api/auth (admin)'            "$(code -X POST -d "{\"token\":\"$AUTH_TOKEN\"}" "$ADMIN_BASE/api/auth")"
SESS=$(jq -r '.token // empty' < "$WORK/body")
printf '%-52s %s\n' 'GET /admin/api/namespaces (admin, session)' "$(code -H "Authorization: Bearer $SESS" "$ADMIN_BASE/admin/api/namespaces")"
printf '%-52s %s\n' 'GET /v1/metadata (admin) [期望 404]'        "$(code -H 'Authorization: Bearer sync_default_rw_2026a' "$ADMIN_BASE/v1/metadata")"
printf '%-52s %s\n' 'GET /livez (admin) [期望 404]'              "$(code "$ADMIN_BASE/livez")"
printf '%-52s %s\n' 'POST /admin/api/gc (admin)'                 "$(code -X POST -H "Authorization: Bearer $GC_TOKEN" "$ADMIN_BASE/admin/api/gc")"

echo
echo "== 面板前端（浏览器视角）=="
echo "index.js 里出现的 API 路径："
curl -s "$ADMIN_BASE/auth" | grep -o 'src="[^"]*"' | sed 's/^/  /' | while read -r tag; do
  src=$(echo "$tag" | sed 's/src="//;s/"$//')
  echo "  asset: $src"
  curl -s "$ADMIN_BASE$src" | grep -oE '"/?(api/auth|admin/api/[a-z]+|v1/[a-z]+)"' | sort -u | sed 's/^/    path: /'
done
echo "前端只发相对路径，没有把面板地址写进构建产物；因此浏览器必须从 $ADMIN_BASE 打开页面才可用。"

echo
echo "== 只配一个 / 与主监听相同 时的启动结果 =="
kill $PID 2>/dev/null; wait $PID 2>/dev/null; PID=

# 每次场景单独起进程：2 秒内没退出 = 配置被接受、服务已起来（124）；否则是配置错误（1）
try_start() {
  local label=$1 host=$2 port=$3
  env HOST=127.0.0.1 PORT="$PORT" DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
    AUTH_TOKEN="$AUTH_TOKEN" READYZ_TOKEN="$READYZ_TOKEN" GC_TOKEN="$GC_TOKEN" \
    ADMIN_HOST="$host" ADMIN_PORT="$port" \
    timeout 2 "$BIN" >"$WORK/try.log" 2>&1
  local rc=$? note
  note=$(jq -r '.error // .msg // empty' < "$WORK/try.log" 2>/dev/null | head -1)
  [ "$rc" = 124 ] && note="$note（进程存活，配置被接受）"
  grep -q 'address already in use' "$WORK/try.log" 2>/dev/null && note="listen: address already in use"
  printf '%-46s exit=%-4s %s\n' "$label" "$rc" "$note"
}
try_start '都不给（面板与 /v1 共用监听）'            ''              ''
try_start '只给 ADMIN_HOST'                          '127.0.0.1'     ''
try_start '只给 ADMIN_PORT'                          ''              "$ADMIN_PORT"
try_start 'ADMIN_HOST 非 IP'                         'localhost'     "$ADMIN_PORT"
try_start 'ADMIN_HOST:PORT 与 HOST:PORT 相同'        '127.0.0.1'     "$PORT"
try_start 'ADMIN_HOST=::1 同端口（文本不同，socket 冲突）' '::1'      "$PORT"
try_start '合法：ADMIN_HOST=::1 ADMIN_PORT=18112'    '::1'           '18112'
try_start '合法：ADMIN_HOST=127.0.0.1 ADMIN_PORT=18112' '127.0.0.1'  '18112'
try_start 'ADMIN_HOST 为通配 0.0.0.0 + 同端口'       '0.0.0.0'       "$PORT"
echo
echo '--- 最后一条的完整日志 ---'
cat "$WORK/try.log"
