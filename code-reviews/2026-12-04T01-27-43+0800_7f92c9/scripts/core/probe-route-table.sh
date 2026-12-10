#!/usr/bin/env bash
# 探针：新建 panel/admin/blob 路由没被旧客户端或未知请求击穿；同时验证
#  - 主监听上 /admin/api/* 在 AdminEnabled 时的响应；
#  - HEAD/GET /v1/snapshots 的 Allow 头；
#  - 405 的 code 与 i18n 文案。只是给 REVIEW 附一个协议快照。
# 用法：probe-route-table.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18170}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/routesXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT
env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

show() { local label=$1; shift; local out; out=$(curl -s -i -m 5 "$@");
  printf '%-46s %s  %s\n' "$label" "$(printf '%s' "$out" | head -1 | tr -d '\r')" "$(printf '%s' "$out" | grep -i '^allow:' | tr -d '\r')"; }

show 'GET /v1/snapshots (registered)'    "$BASE/v1/snapshots"
show 'HEAD /v1/snapshots'                -I "$BASE/v1/snapshots"
show 'POST /v1/snapshots (405)'          -X POST "$BASE/v1/snapshots"
show 'GET /v1/blobs/<hash> (401)'        "$BASE/v1/blobs/$(printf x | sha256sum | cut -d' ' -f1)"
show 'PUT /v1/blobs/<hash> bad hash'     -X PUT --data 'x' "$BASE/v1/blobs/zzz"
show 'GET /admin/api/gc (GC_TOKEN 空，404)' "$BASE/admin/api/gc"
show 'POST /admin/api/gc'                -X POST "$BASE/admin/api/gc"
show 'GET /admin/api/blob/<digest> (401)' "$BASE/admin/api/blob/$(printf x | sha256sum | cut -d' ' -f1)"
show 'GET /admin (302 -> /auth)'         "$BASE/admin"
show 'GET /auth (200)'                   "$BASE/auth"
