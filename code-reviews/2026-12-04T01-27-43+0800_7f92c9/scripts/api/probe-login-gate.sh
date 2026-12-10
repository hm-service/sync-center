#!/bin/bash
# [P2][F-A3] authGate 在读出请求体之前获取：慢发请求体的连接即可占满 MAX_AUTH_CONCURRENCY，
#            合法登录在闸门外排队 10 s 后得到 503。
# 用法：probe-login-gate.sh [PORT] [holdCount]   holdCount 默认 34（= 默认 MAX_AUTH_CONCURRENCY 32 + 2）
. "$(dirname "$0")/common.sh"
build_binary
PORT=${1:-18096}
HOLD=${2:-34}
PID=$(start_server lingate $PORT)
B=http://127.0.0.1:$PORT
trap 'stop_server "$PID"' EXIT

HOSTPORT=$(printf '%s' "$B" | sed -E 's#http://##')
python3 - "$HOSTPORT" "$HOLD" <<'PY'
import socket, sys, threading, time, urllib.request, urllib.error
host, port = sys.argv[1].rsplit(':', 1)
hold = int(sys.argv[2])
socks = []
for _ in range(hold):
    s = socket.create_connection((host, int(port)))
    # 声明 100 字节请求体却只发 1 个字节：handler 已占用 authGate 槽位，卡在 JSON 解码上
    s.sendall(b'POST /api/auth HTTP/1.1\r\nHost: h\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{')
    socks.append(s)
time.sleep(0.5)
started = time.time()
req = urllib.request.Request('http://%s:%s/api/auth' % (host, port),
                             data=b'{"token":"panel_token_for_probe_01"}',
                             headers={'Content-Type': 'application/json'})
try:
    code = urllib.request.urlopen(req, timeout=30).status
except urllib.error.HTTPError as e:
    code = e.code
print('合法登录（%d 条慢请求体占位中）: %s @ %.2fs' % (hold, code, time.time() - started))
for s in socks:
    s.close()
PY
echo '对应服务端日志：'
grep -E '"path":"/api/auth"' "$WORK/lingate/server.log" | tail -1
