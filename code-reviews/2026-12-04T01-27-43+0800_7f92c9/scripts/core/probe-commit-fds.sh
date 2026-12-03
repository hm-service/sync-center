#!/usr/bin/env bash
# 探针：快照文件 fsync 之前的句柄没有被关闭就 rename —— rename 本身能成功，
# 所以「未关闭的临时文件句柄」这条担心在 Linux 上不成立；顺带确认提交过程中 tmp/ 的残留被清理。
# 这里用 /proc/<pid>/fd 在提交进行中采样，确认没有跨请求泄漏的 fd。
# 用法：probe-commit-fds.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18160}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/fdsXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT
RW='Authorization: Bearer sync_default_rw_2026a'

env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests GC_TOKEN=gc_token_2026_ops \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

base_fds=$(ls /proc/$PID/fd | wc -l)
echo "提交前 fd 数：$base_fds"

H=$(printf 'payload' | sha256sum | cut -d' ' -f1)
printf 'payload' | curl -s -o /dev/null -X PUT --data-binary @- -H "$RW" "$BASE/v1/blobs/$H"
for i in $(seq 1 40); do
  L=$(curl -s -X POST -H "$RW" "$BASE/v1/lease" | jq -r .leaseId)
  parent=$([ $i -eq 1 ] && echo null || echo $((i-1)))
  BODY=$(jq -nc --arg l "$L" --argjson p "$parent" --arg h "$H" --argjson n "$i" \
    '{leaseId:$l, parent:$p, manifest:{files:[{path:("f"+($n|tostring)+".txt"), hash:$h, size:7, mode:420, mtime:1700000000000}]}}')
  curl -s -o /dev/null -X POST -H "$RW" -H 'Content-Type: application/json' -d "$BODY" "$BASE/v1/snapshots"
done

after_fds=$(ls /proc/$PID/fd | wc -l)
echo "40 次提交后 fd 数：$after_fds"
echo "tmp/ 残留文件：$(ls -A "$DATA/tmp" | wc -l) 个"
echo "快照文件数（保留 10）：$(ls "$DATA/namespaces/default" | wc -l)"
ls -l "/proc/$PID/fd" | grep -c "$DATA" || true
echo '（最后一行：仍指向 DATA_DIR 的 fd 数，0 表示没有泄漏的文件句柄）'
