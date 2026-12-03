#!/usr/bin/env bash
# 探针：错误码大写化后，客户端若按旧协议读 error 字段会拿不到任何错误码；
# 同时核对每个 code 是否有对应的 i18n 文案（Accept-Language 两种都要）。
# 用法：probe-error-codes.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18121}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/errcodesXXXXXX)
DATA="$WORK/data"; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT

HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

check() {
  local label=$1 lang=$2; shift 2
  local body status
  body=$(curl -s -w '\n%{http_code}' -H "Accept-Language: $lang" "$@")
  status=$(printf '%s' "$body" | tail -1)
  body=$(printf '%s' "$body" | sed '$d')
  local code key
  code=$(printf '%s' "$body" | jq -r '.code // "<无 code>"' 2>/dev/null)
  key=$(printf '%s' "$body" | jq -r '.error // "<无 error 字段>"' 2>/dev/null)
  printf '%-34s %-6s %-3s %-18s %-14s %s\n' "$label" "$lang" "$status" "$code" "$key" "$(printf '%s' "$body" | jq -r '.detail' 2>/dev/null)"
}

printf '%-34s %-6s %-3s %-18s %-14s %s\n' '请求' '语言' '码' 'body.code' 'body.error' 'detail'
check 'GET /v1/metadata 无 token'          zh-CN "$BASE/v1/metadata"
check 'GET /v1/metadata 无 token'          en-US "$BASE/v1/metadata"
check 'GET /v1/blobs/xxx 坏摘要'           zh-CN -H 'Authorization: Bearer sync_default_ro_2026a' "$BASE/v1/blobs/zzz"
check 'POST /v1/snapshots 只读 token'      zh-CN -X POST -H 'Authorization: Bearer sync_default_ro_2026a' "$BASE/v1/snapshots"
check 'GET /v1/metadata?limit=0'           en-US -H 'Authorization: Bearer sync_default_rw_2026a' "$BASE/v1/metadata"
check 'GET /v1/unknown'                    zh-CN "$BASE/v1/unknown"
check 'PATCH /v1/lease'                    en-US -X PATCH "$BASE/v1/lease"
check 'GET /readyz 错 token'               zh-CN "$BASE/readyz?token=wrong"

echo
echo '错误体统一是 {"code":...,"detail":...}；旧协议为 {"error":...,"message":...}。'
echo '客户端若仍读 .error 分支，上面 body.error 一列全部是 <无 error 字段>。'
