#!/usr/bin/env bash
# 探针：Empty manifest（整目录删除 / 首次推送空目录）会不会成为「已被回收的 blob」的复活路径。
#
#  1. 客户端上传 blob B，但还没有引用它；
#  2. 回收按 mtime 超过 GarbageGrace、且无人引用把 B 删掉；
#  3. 客户端提交一个 manifest，其中某条路径的 size 为 0（内容寻址下 sha256("") 永远是同一个 hash）。
# 如果提交能返回 201 并落盘，就说明快照引用了一个磁盘上不存在的 blob，且快照不可变。
# 用法：probe-empty-blob-commit.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18150}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/emptylobXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT
RW='Authorization: Bearer sync_default_rw_2026a'
GCAUTH='Authorization: Bearer gc_token_2026_ops'

env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests GC_TOKEN=gc_token_2026_ops \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

EMPTY_HASH=$(printf '' | sha256sum | cut -d' ' -f1)
echo "空文件 hash = $EMPTY_HASH"
printf '' | curl -s -o /dev/null -w 'PUT empty blob -> %{http_code}\n' -X PUT --data-binary @- -H "$RW" "$BASE/v1/blobs/$EMPTY_HASH"

# 让 blob 满足回收条件：mtime 早于 GarbageGrace（默认 1h）
BLOBPATH="$DATA/blobs/${EMPTY_HASH:0:2}/${EMPTY_HASH:2:2}/$EMPTY_HASH"
touch -d '3 hours ago' "$BLOBPATH"
echo "回收前 blob 存在：$( [ -f "$BLOBPATH" ] && echo yes || echo no )"
curl -s -X POST -H "$GCAUTH" "$BASE/admin/api/gc"; echo
echo "回收后 blob 存在：$( [ -f "$BLOBPATH" ] && echo yes || echo no )"

LEASE=$(curl -s -X POST -H "$RW" "$BASE/v1/lease" | jq -r .leaseId)
BODY=$(jq -nc --arg l "$LEASE" --arg h "$EMPTY_HASH" \
  '{leaseId:$l, parent:null, manifest:{files:[{path:"empty.txt", hash:$h, size:0, mode:420, mtime:1700000000000}]}}')
echo '提交引用已被回收的空 blob：'
curl -s -w '  <- HTTP %{http_code}\n' -X POST -H "$RW" -H 'Content-Type: application/json' -d "$BODY" "$BASE/v1/snapshots"

echo '最新快照：'
curl -s -H "$RW" "$BASE/v1/snapshots/latest"; echo
echo '取该 blob：'
curl -s -o /dev/null -w '  GET /v1/blobs/<hash> -> %{http_code}\n' -H "$RW" "$BASE/v1/blobs/$EMPTY_HASH"
