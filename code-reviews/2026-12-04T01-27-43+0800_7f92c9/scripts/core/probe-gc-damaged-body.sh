#!/usr/bin/env bash
# 探针：GC 对「正文损坏」快照的盲区。
#
# 场景：快照文件首行合法、后续行不可解析（磁盘截断、误改、备份恢复不完整都可能造成）。
#  - List 只读首行 -> 该文件被当成正常 head，不在 damaged 里；
#  - EachManifest（回收）只依据 List 的 damaged 判断，读正文失败时直接 return err，
#    既不是 DamagedError，也不经过「有一个损坏就整体拒绝」的保护。
# 本脚本用真实二进制上线跑一遍，观察 HTTP 回收接口与 gc 子命令的返回。
set -uo pipefail

BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18120}
BASE="http://127.0.0.1:$PORT"
WORK=$(mktemp -d /tmp/rev-core-7f92c9/bodymarkXXXXXX)
DATA="$WORK/data"
mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT

RW='Authorization: Bearer sync_default_rw_2026a'
GCAUTH='Authorization: Bearer gc_token_2026_ops'

HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  GC_TOKEN=gc_token_2026_ops \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "$BASE/livez" >/dev/null 2>&1 && break; sleep 0.1; done

put_blob() {
  local body=$1 hash
  hash=$(printf '%s' "$body" | sha256sum | cut -d' ' -f1)
  printf '%s' "$body" | curl -s -o /dev/null -X PUT --data-binary @- -H "$RW" "$BASE/v1/blobs/$hash"
  echo "$hash"
}

# 两个 blob：b1 只被要被弄坏的快照引用，b2 被正常 head 引用
H1=$(put_blob 'content-one')
H2=$(put_blob 'content-two')
echo "blob1=$H1 blob2=$H2"

lease() { curl -s -X POST -H "$RW" "$BASE/v1/lease" | jq -r .leaseId; }
commit() {
  local lease=$1 parent=$2 hash=$3 size=$4 path=$5 body
  body=$(jq -nc --arg l "$lease" --argjson p "$parent" --arg h "$hash" --argjson s "$size" --arg pa "$path" \
    '{leaseId:$l, parent:$p, manifest:{files:[{path:$pa, hash:$h, size:$s, mode:420, mtime:1700000000000}]}}')
  curl -s -X POST -H "$RW" -H 'Content-Type: application/json' -d "$body" "$BASE/v1/snapshots"
}

L=$(lease); commit "$L" null "$H1" 11 "one.txt"; echo
L=$(lease); commit "$L" 1 "$H2" 11 "two.txt"; echo
echo '--- 快照目录 ---'; ls -l "$DATA/namespaces/default"

# 把 seq1 的正文弄坏（首行保持合法，追加一行不可解析的内容）
printf 'this-line-is-not-json\n' >> "$DATA/namespaces/default/00000001.jsonl"
echo '--- 损坏后 ---'; cat "$DATA/namespaces/default/00000001.jsonl"
echo
echo '1) 列表 / 元数据 / 最新版本（只读首行，看不到损坏）'
printf '   GET /v1/snapshots      -> %s\n' "$(curl -s -o /dev/null -w '%{http_code}' -H "$RW" "$BASE/v1/snapshots")"
printf '   GET /v1/metadata      -> %s\n' "$(curl -s -o /dev/null -w '%{http_code}' -H "$RW" "$BASE/v1/metadata")"
printf '   GET /v1/snapshots/1   -> %s  ' "$(curl -s -o /dev/null -w '%{http_code}' -H "$RW" "$BASE/v1/snapshots/1")"
echo '(响应中夹着原始坏行，见下)'
curl -s -H "$RW" "$BASE/v1/snapshots/1" | head -c 400; echo

echo
echo '2) POST /admin/api/gc（期望按 DESIGN 第 8 节返回 409 DAMAGED_SNAPSHOT）'
curl -s -w '  <- HTTP %{http_code}\n' -X POST -H "$GCAUTH" "$BASE/admin/api/gc"

echo '3) gc 子命令（期望 exit 1 且指出损坏文件）'
DATA_DIR="$DATA" "$BIN" gc; echo "   exit=$?"

echo '4) 服务日志里与快照相关的行'
grep -E 'damaged|collect|warn' "$WORK/server.log" | head -10
