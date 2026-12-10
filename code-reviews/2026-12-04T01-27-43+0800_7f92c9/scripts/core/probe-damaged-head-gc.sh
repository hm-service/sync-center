#!/usr/bin/env bash
# 探针：损坏快照的 seq 恰好等于 head 时，latest 与 metadata 是否按 DESIGN 4 返回 500，
# 以及此时 POST /admin/api/gc 的行为（对照「中间版本损坏」）。
# 用法：probe-damaged-head-gc.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18191}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/dmgheadXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT
RW='Authorization: Bearer sync_default_rw_2026a'
GCAUTH='Authorization: Bearer gc_token_2026_ops'

env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests GC_TOKEN=gc_token_2026_ops \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

put() { local b=$1; local h; h=$(printf '%s' "$b" | sha256sum | cut -d' ' -f1); printf '%s' "$b" | curl -s -o /dev/null -X PUT --data-binary @- -H "$RW" "$BASE/v1/blobs/$h"; echo "$h"; }
commit() { local h=$1 n=$2 p=$3; local L; L=$(curl -s -X POST -H "$RW" "$BASE/v1/lease" | jq -r .leaseId); local body; body=$(jq -nc --arg l "$L" --argjson p "$p" --arg h "$h" --arg f "f$n.txt" '{leaseId:$l,parent:$p,manifest:{files:[{path:$f,hash:$h,size:7,mode:420,mtime:1700000000000}]}}'); curl -s -o /dev/null -X POST -H "$RW" -H 'Content-Type: application/json' -d "$body" "$BASE/v1/snapshots"; }

H1=$(put alpha); H2=$(put bravo); H3=$(put charly)
commit "$H1" 1 null; commit "$H2" 2 1; commit "$H3" 3 2
echo '三个版本已提交'; ls "$DATA/namespaces/default"

printf 'broken\n' > "$DATA/namespaces/default/00000003.jsonl"
echo '把 seq3（head）首行写坏后：'
printf '  GET /v1/snapshots        -> %s\n' "$(curl -s -o /dev/null -w '%{http_code}' -H "$RW" "$BASE/v1/snapshots")"
printf '  GET /v1/snapshots/latest -> %s  %s\n' "$(curl -s -o "$WORK/b" -w '%{http_code}' -H "$RW" "$BASE/v1/snapshots/latest")" "$(cat "$WORK/b")"
printf '  GET /v1/metadata         -> %s  %s\n' "$(curl -s -o "$WORK/c" -w '%{http_code}' -H "$RW" "$BASE/v1/metadata")" "$(jq -c '.snapshots' < "$WORK/c" 2>/dev/null)"
printf '  POST /admin/api/gc       -> %s  %s\n' "$(curl -s -o "$WORK/d" -w '%{http_code}' -X POST -H "$GCAUTH" "$BASE/admin/api/gc")" "$(cat "$WORK/d")"
DATA_DIR="$DATA" "$BIN" gc 2>&1 | tail -1; echo "  gc 子命令 exit=${PIPESTATUS[0]}"
