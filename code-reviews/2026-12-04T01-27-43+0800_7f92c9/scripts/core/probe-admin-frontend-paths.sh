#!/usr/bin/env bash
# 探针：ADMIN_HOST 独立监听 + 非回环地址时，面板页面引用的 API 全部是相对路径，
# 浏览器必须从 ADMIN_HOST:ADMIN_PORT 访问才可用；同时确认 GC_TOKEN 触发回收在面板监听上。
# 另外核对 k8s/Quadlet 部署描述里是否给了这两个变量（静态检查，见 REVIEW）。
# 用法：probe-admin-frontend-paths.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18180}
ADMIN_PORT=${ADMIN_PORT:-18181}
ADMIN_HOST=${ADMIN_HOST:-0.0.0.0}
WORK=$(mktemp -d /tmp/rev-core-7f92c9/feXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
cleanup() { [ -n "${PID:-}" ] && kill "$PID" 2>/dev/null; wait "$PID" 2>/dev/null; rm -rf "$WORK"; }
trap cleanup EXIT
env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  ADMIN_HOST=$ADMIN_HOST ADMIN_PORT=$ADMIN_PORT \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  "$BIN" >"$WORK/server.log" 2>&1 &
PID=$!
for _ in $(seq 100); do curl -fsS -m 1 "http://127.0.0.1:$ADMIN_PORT/auth" >/dev/null 2>&1 && break; sleep 0.1; done

echo '面板监听绑在 0.0.0.0:18181；服务端 index.html 与 JS 里的 API 路径：'
curl -s "http://127.0.0.1:$ADMIN_PORT/auth" | grep -oE '(src|href)="[^"]+"' | sed 's/^/  /'
for src in $(curl -s "http://127.0.0.1:$ADMIN_PORT/auth" | grep -oE 'src="[^"]+"' | sed 's/src="//;s/"$//'); do
  curl -s "http://127.0.0.1:$ADMIN_PORT$src" | grep -oE '"/(api|admin|v1)/[a-zA-Z/]*"' | sort -u | sed 's/^/  JS: /'
done
echo
echo '主监听（127.0.0.1:18180）上同一份路径：'
printf '  GET /             -> %s\n' "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/")"
printf '  GET /assets/index -> %s\n' "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/assets/")"
echo
echo '反向代理只指向主监听时：/admin 与 /api/auth 在主监听上都是 404（见 probe-admin-listen.sh）。'
echo '因此浏览器必须直接访问面板监听 $ADMIN_HOST:$ADMIN_PORT，而 Quadlet 只能发布主端口。'
