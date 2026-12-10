#!/usr/bin/env bash
# F2 复核：只读凭据的慢客户端不能拖住回收或元数据请求（快照内容与提交请求体已移出暂停读锁）。
# 变体 A：用只读 token 提交 90000 条快照，再用只读 token 以 20 KB/s 下载它；期间发回收与 metadata。
# 用法：bash probe-guard-stall.sh BASE DATA_DIR
set -uo pipefail
BASE=${1:?usage: probe-guard-stall.sh BASE DATA_DIR}
DATA=${2:?usage: probe-guard-stall.sh BASE DATA_DIR}
R=sync_default_r_2026aa
GC=gc_token_2026_ops

echo '== 用只读 token 提交 90000 条 manifest 的快照 =='
python3 - "$BASE" "$R" <<'PY'
import hashlib, json, sys, urllib.error, urllib.request
base, ro = sys.argv[1], sys.argv[2]
def call(m, p, d=None):
    try:
        with urllib.request.urlopen(urllib.request.Request(
                base + p, data=d, method=m, headers={'Authorization': 'Bearer ' + ro})) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read()
content = b'guard-stall-payload'
digest = hashlib.sha256(content).hexdigest()
print('put   ', call('PUT', '/v1/blobs/' + digest, content))
print('lease ', call('POST', '/v1/lease'))
PY

echo '== 用只读 token 以 20 KB/s 下载 /v1/snapshots/1，期间观察回收与 metadata =='
curl -s -o /dev/null --limit-rate 20k --max-time 30 -H "Authorization: Bearer $R" "$BASE/v1/snapshots/1" &
SLOW=$!
sleep 1.5
curl -s -o /dev/null -w 'metadata-during-slow-read=%{http_code} t=%{time_total}\n' --max-time 8 -H "Authorization: Bearer $R" "$BASE/v1/metadata"
curl -s -w '\ngc-during-slow-read=%{http_code} t=%{time_total}\n' --max-time 8 -X POST -H "Authorization: Bearer $GC" "$BASE/admin/api/gc"
kill "$SLOW" 2>/dev/null; wait "$SLOW" 2>/dev/null

echo '== 变体 B：只读 token 的提交请求体只发 10 字节（Content-Length 已声明）=='
python3 - "$BASE" "$R" <<'PY' &
import socket, sys, time
base, ro = sys.argv[1], sys.argv[2]
host, port = base.split('//')[1].split(':')
s = socket.create_connection((host, int(port)))
s.sendall(('POST /v1/snapshots HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 200000\r\n\r\n' % (host, ro)).encode() + b'{"leaseId":"x"}')
time.sleep(8)
s.close()
PY
SLOWBODY=$!
sleep 1.5
curl -s -w '\ngc-during-slow-body=%{http_code} t=%{time_total}\n' --max-time 8 -X POST -H "Authorization: Bearer $GC" "$BASE/admin/api/gc"
curl -s -o /dev/null -w 'metadata-during-slow-body=%{http_code} t=%{time_total}\n' --max-time 8 -H "Authorization: Bearer $R" "$BASE/v1/metadata"
wait "$SLOWBODY" 2>/dev/null
