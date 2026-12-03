#!/usr/bin/env bash
# F3 复核：外部独占 flock 期间提交必须在锁内完成 blob 校验；并复核在线运行 gc 子命令与同目录双进程两个缺口。
# 用法：bash probe-flock-gap.sh BASE DATA_DIR
set -uo pipefail
BASE=${1:?usage: probe-flock-gap.sh BASE DATA_DIR}
DATA=${2:?usage: probe-flock-gap.sh BASE DATA_DIR}
RW=sync_default_rw_2026a
APP=${APP:-/tmp/rev-7f92c9/app}
CONFIG=${CONFIG:-/tmp/rev-7f92c9/config.yaml}
TMP=$(mktemp -d /tmp/rev-flock-gap.XXXXXX)
trap 'rm -rf "$TMP"' EXIT

echo '== 场景 A：外部独占 flock + 手工 unlink（与 gc 独占段内删除等价）=='
python3 - "$BASE" "$RW" "$TMP" <<'PY'
import hashlib, json, pathlib, sys, urllib.request
base, rw, tmp = sys.argv[1], sys.argv[2], sys.argv[3]
def call(m, p, d=None):
    return urllib.request.urlopen(urllib.request.Request(
        base + p, data=d, method=m, headers={'Authorization': 'Bearer ' + rw})).read()
content = b'flock-victim-content'
digest = hashlib.sha256(content).hexdigest()
call('PUT', '/v1/blobs/' + digest, content)
lease = json.loads(call('POST', '/v1/lease'))['leaseId']
metas = json.loads(call('GET', '/v1/metadata'))['snapshots']
head = metas[0]['seq'] if metas else None
pathlib.Path(tmp + '/victim.json').write_text(json.dumps(
    {'hash': digest, 'lease': lease, 'head': head, 'size': len(content)}))
print('victim', digest, 'head', head)
PY
H=$(python3 -c "import json;print(json.load(open('$TMP/victim.json'))['hash'])")
echo "victim blob = $H"

python3 - "$DATA/.lock" "$TMP" <<'PY' &
import fcntl, os, sys, time
handle = open(sys.argv[1], 'r+')
fcntl.flock(handle, fcntl.LOCK_EX)
open(os.path.join(sys.argv[2], 'held'), 'w').write('1')
time.sleep(6)
fcntl.flock(handle, fcntl.LOCK_UN)
PY
GCPID=$!
for _ in $(seq 50); do [ -f "$TMP/held" ] && break; sleep 0.1; done
echo 'exclusive lock held'

python3 - "$BASE" "$RW" "$TMP" > "$TMP/commit.out" 2>&1 <<'PY' &
import json, sys, time, urllib.error, urllib.request
base, rw, tmp = sys.argv[1], sys.argv[2], sys.argv[3]
info = json.load(open(tmp + '/victim.json'))
body = json.dumps({'leaseId': info['lease'], 'parent': info['head'],
                   'manifest': {'files': [{'path': 'victim.txt', 'hash': info['hash'],
                                           'size': info['size'], 'mtime': 0}]}}).encode()
request = urllib.request.Request(base + '/v1/snapshots', data=body, method='POST',
                                 headers={'Authorization': 'Bearer ' + rw})
started = time.time()
try:
    with urllib.request.urlopen(request) as response:
        print('commit', response.status, response.read(), 'elapsed', round(time.time() - started, 2))
except urllib.error.HTTPError as exc:
    print('commit', exc.code, exc.read(), 'elapsed', round(time.time() - started, 2))
PY
CPID=$!
sleep 1.5
BLOB="$DATA/blobs/$(echo "$H" | cut -c1-2)/$(echo "$H" | cut -c3-4)/$H"
echo "等锁期间 blob 存在？$([ -f "$BLOB" ] && echo yes || echo no)"
rm -f "$BLOB"
wait "$CPID"; cat "$TMP/commit.out"
wait "$GCPID" 2>/dev/null
rm -f "$TMP/held"
echo "GET blob => $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $RW" "$BASE/v1/blobs/$H")"

echo '== 场景 B：子命令 gc 在线运行，期间提交的 blob 是否仍保留 =='
for i in 1 2 3 4 5; do
  ( DATA_DIR="$DATA" "$APP" gc > "$TMP/gc$i.out" 2>&1; echo "gc$i exit=$? $(tr -d '\n' < "$TMP/gc$i.out")" ) &
  GCCMDPID=$!
  sleep 0.2
  python3 - "$BASE" "$RW" "$i" <<'PY'
import hashlib, json, sys, urllib.error, urllib.request
base, rw, i = sys.argv[1], sys.argv[2], sys.argv[3]
def call(m, p, d=None):
    return urllib.request.urlopen(urllib.request.Request(
        base + p, data=d, method=m, headers={'Authorization': 'Bearer ' + rw})).read()
content = ('online-gc-%s' % i).encode()
digest = hashlib.sha256(content).hexdigest()
call('PUT', '/v1/blobs/' + digest, content)
lease = json.loads(call('POST', '/v1/lease'))['leaseId']
metas = json.loads(call('GET', '/v1/metadata'))['snapshots']
head = metas[0]['seq'] if metas else None
body = json.dumps({'leaseId': lease, 'parent': head, 'manifest': {'files': [
    {'path': 'g%s.txt' % i, 'hash': digest, 'size': len(content), 'mtime': 0}]}}).encode()
try:
    print('commit', call('POST', '/v1/snapshots', body))
except urllib.error.HTTPError as exc:
    print('commit', exc.code, exc.read())
PY
  wait "$GCCMDPID" 2>/dev/null
done

echo '== 场景 C：同一个 DATA_DIR 上再起一个服务进程，第二个进程是否拒绝启动 =='
PORT2=18129
mkdir -p "$TMP/second"; cp "$CONFIG" "$TMP/second/config.yaml"
timeout 5 env AUTH_TOKEN=sync_center_panel READYZ_TOKEN=readyz_token_2026_ops SESSION_SIGNING_KEY=session_signing_key_7f3a9c2e5b8d1f4a6c0e9b3d7a2f5c8e HOST=127.0.0.1 PORT=$PORT2 DATA_DIR="$DATA" CONFIG_FILE="$TMP/second/config.yaml" "$APP" > "$TMP/second.log" 2>&1
echo "second instance exit=$?（124 表示跑满 5 秒后被 timeout 杀掉，即没有拒绝启动）"
head -3 "$TMP/second.log" | sed 's/^/   /'
