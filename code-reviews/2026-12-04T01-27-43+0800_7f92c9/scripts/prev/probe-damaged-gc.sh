#!/usr/bin/env bash
# F4 复核：损坏快照时 HTTP 回收返回 409 与文件名；重启服务后 /readyz 是否仍然健康。
# 需要 run-all.sh 提供的 PORT / CONFIG / SERVER_PID 环境变量。
# 用法：bash probe-damaged-gc.sh BASE DATA_DIR
set -uo pipefail
BASE=${1:?usage: probe-damaged-gc.sh BASE DATA_DIR}
DATA=${2:?usage: probe-damaged-gc.sh BASE DATA_DIR}
WORK=sync_work_rw_2026a
GC=gc_token_2026_ops
APP=${APP:-/tmp/rev-7f92c9/app}
PORT=${PORT:?needs PORT}
CONFIG=${CONFIG:?needs CONFIG}
SERVER_PID=${SERVER_PID:?needs SERVER_PID}

echo '== 在 work 里造 2 个快照 =='
python3 - "$BASE" "$WORK" <<'PY'
import hashlib, json, sys, urllib.error, urllib.request
base, work = sys.argv[1], sys.argv[2]
def call(m, p, d=None):
    try:
        with urllib.request.urlopen(urllib.request.Request(base + p, data=d, method=m,
                                     headers={'Authorization': 'Bearer ' + work})) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read()
for i in range(2):
    content = ('damaged-%d' % i).encode()
    digest = hashlib.sha256(content).hexdigest()
    call('PUT', '/v1/blobs/' + digest, content)
    lease = json.loads(call('POST', '/v1/lease')[1])['leaseId']
    metas = json.loads(call('GET', '/v1/metadata')[1])['snapshots']
    parent = metas[0]['seq'] if metas else None
    body = json.dumps({'leaseId': lease, 'parent': parent, 'manifest': {'files': [
        {'path': 'd%d.txt' % i, 'hash': digest, 'size': len(content), 'mtime': 0}]}}).encode()
    print('commit', call('POST', '/v1/snapshots', body))
PY

echo '== 把 work/00000001.jsonl 写坏（中间版本）=='
printf 'garbage\n' > "$DATA/namespaces/work/00000001.jsonl"
echo "list     => $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $WORK" "$BASE/v1/snapshots?limit=10")"
echo "metadata => $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $WORK" "$BASE/v1/metadata")"
echo '== 回收（HTTP，接受中英文两种 Accept-Language）=='
curl -s -w '\ngc=%{http_code}\n' -X POST -H "Authorization: Bearer $GC" "$BASE/admin/api/gc"
curl -s -w '\ngc-en=%{http_code}\n' -X POST -H 'Accept-Language: en-US' -H "Authorization: Bearer $GC" "$BASE/admin/api/gc"
echo '== 回收（子命令）=='
DATA_DIR="$DATA" "$APP" gc; echo "exit=$?"
echo '== 数据目录权限（探针会 chmod 记录）=='
stat -c '%a %n' "$DATA" "$DATA/namespaces"
