#!/usr/bin/env bash
# 观察：只读 token 持有租约（能拿租约，不能提交）期间，该 namespace 的写者全部 423，until 租约到期或过期。
# 说明提交路径是否可能对同一 namespace 并发执行（影响"共享 flock 是否真的能在校验与落盘之间挡住回收"的推理）。
# 用法：bash probe-readonly-lease.sh BASE
set -uo pipefail
BASE=${1:?usage: probe-readonly-lease.sh BASE}
R=sync_default_r_2026aa
RW=sync_default_rw_2026a

echo '== 只读 token 申请租约 =='
LEASE=$(curl -s -X POST -H "Authorization: Bearer $R" "$BASE/v1/lease")
echo "$LEASE"
ID=$(python3 -c 'import json,sys;print(json.loads(sys.argv[1])["leaseId"])' "$LEASE")

echo '== 写者申请租约（期望 423 LEASED）=='
curl -s -w '\nwriter-lease=%{http_code}\n' -X POST -H "Authorization: Bearer $RW" "$BASE/v1/lease"

echo '== 写者直接提交同一个 leaseId（权限检查应在租约之外，观察返回码）=='
curl -s -w '\nwriter-commit=%{http_code}\n' -X POST -H "Authorization: Bearer $R" -H 'Content-Type: application/json' \
  -d "{\"leaseId\":\"$ID\",\"parent\":null,\"manifest\":{\"files\":[]}}" "$BASE/v1/snapshots"

echo '== 只读 token 自己提交（无 blob 的快照，期望 201：提交是唯一写入路径却不检查写权限）=='
curl -s -w '\nreadonly-commit=%{http_code}\n' -X POST -H "Authorization: Bearer $R" -H 'Content-Type: application/json' \
  -d "{\"leaseId\":\"$ID\",\"parent\":null,\"manifest\":{\"files\":[]}}" "$BASE/v1/snapshots"
curl -s -H "Authorization: Bearer $R" "$BASE/v1/metadata"; echo

curl -s -o /dev/null -w 'release=%{http_code}\n' -X DELETE -H "Authorization: Bearer $R" "$BASE/v1/lease/$ID"
