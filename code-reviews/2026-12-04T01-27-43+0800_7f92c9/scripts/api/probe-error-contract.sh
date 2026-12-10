#!/bin/bash
# [P2][F-A1] 同一状态码下 code 被折叠成同一个值：UNAUTHORIZED / NOT_FOUND 失去区分度。
# [P3][F-A7] 401 的 WWW-Authenticate 在 fail() 里统一补上，/readyz（token 查询参数鉴权）也带上 Bearer。
. "$(dirname "$0")/common.sh"
build_binary
PORT=${1:-18094}
PID=$(start_server errc "$PORT" GC_TOKEN=gc_token_for_probe_0123)
B=http://127.0.0.1:$PORT
trap 'stop_server "$PID"' EXIT

MISSING=0000000000000000000000000000000000000000000000000000000000000000
H=$(printf hello | sha256sum | cut -d' ' -f1)
curl -s -o /dev/null -X PUT -H "$RW" --data-binary hello "$B/v1/blobs/$H"
L=$(curl -s -X POST -H "$RW" "$B/v1/lease"); ID=$(echo "$L" | sed -E 's/.*"leaseId":"([^"]+)".*/\1/')
curl -s -o /dev/null -X POST -H "$RW" --data-binary '{"leaseId":"'"$ID"'","parent":null,"manifest":{"files":[]}}' "$B/v1/snapshots"
CK=$(curl -s -i -X POST -H 'Content-Type: application/json' --data-binary '{"token":"panel_token_for_probe_01"}' "$B/api/auth" | grep -i '^set-cookie' | sed -E 's/.*(session=[^;]+).*/\1/')

# 打印：说明、状态码、错误体；HEAD 只取状态码
row() { local desc=$1; shift; printf '%-44s %-4s %s\n' "$desc" "$(code "$@")" "$(curl -s "$@")"; }
rowhead() { local desc=$1; shift; printf '%-44s %-4s\n' "$desc" "$(code "$@")"; }

echo '== F-A1: 401 全部折叠为 UNAUTHORIZED =='
row 'no token           GET /v1/metadata'              "$B/v1/metadata"
row 'wrong token        GET /v1/metadata'              -H 'Authorization: Bearer nope' "$B/v1/metadata"
row 'wrong readyz token GET /readyz?token=bad'         "$B/readyz?token=bad"
row 'no session         GET /admin/api/namespaces'     "$B/admin/api/namespaces"
row 'wrong GC token     POST /admin/api/gc'            -X POST "$B/admin/api/gc"
echo
echo '== F-A1: 404 全部折叠为 NOT_FOUND =='
rowhead 'blob absent        HEAD /v1/blobs/{hash}'     -I -H "$RW" "$B/v1/blobs/$MISSING"
row 'snapshot absent    GET /v1/snapshots/99'          -H "$RW" "$B/v1/snapshots/99"
row 'no snapshot yet    GET /v1/snapshots/latest'      -H 'Authorization: Bearer sync_work_rw_2026a' "$B/v1/snapshots/latest"
row 'route absent       GET /nope'                     "$B/nope"
row 'blob absent(admin) GET /admin/api/blob/{hash}'    -H "Cookie: $CK" "$B/admin/api/blob/$MISSING"
echo
echo '== F-A1: 仍保留的细分 code =='
echo '   401 UNAUTHORIZED (detail=invalid token)，422 MISSING_BLOB / BLOB_SIZE_MISMATCH'
echo
echo '== F-A7: /readyz 的 401 也带 WWW-Authenticate: Bearer =='
curl -s -i "$B/readyz" | grep -i -E '^(HTTP|www-authenticate)'
