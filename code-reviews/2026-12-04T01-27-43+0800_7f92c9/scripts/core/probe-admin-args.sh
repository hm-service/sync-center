#!/usr/bin/env bash
# 探针：KEEP=/tmp/rev-core-7f92c9/demo 起一个不自动删除的数据目录，并用两组环境变量各起一次，
# 用来观察 ADMIN_HOST/ADMIN_PORT 的合法组合与错误组合；结束后保留数据目录供人工检查。
# 用法：probe-admin-args.sh <场景>
#   场景：ok | host-only | port-only | bad-host | same | wildcard
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18130}
ADMIN_PORT=${ADMIN_PORT:-18131}
WORK=$(mktemp -d /tmp/rev-core-7f92c9/adminargsXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
trap 'rm -rf "$WORK"' EXIT

case ${1:-ok} in
  ok)        ARGS=(ADMIN_HOST=127.0.0.1 ADMIN_PORT=$ADMIN_PORT) ;;
  host-only) ARGS=(ADMIN_HOST=localhost) ;;
  port-only) ARGS=(ADMIN_PORT=$ADMIN_PORT) ;;
  bad-host)  ARGS=(ADMIN_HOST=localhost ADMIN_PORT=$ADMIN_PORT) ;;
  same)      ARGS=(ADMIN_HOST=127.0.0.1 ADMIN_PORT=$PORT) ;;
  wildcard)  ARGS=(ADMIN_HOST=0.0.0.0 ADMIN_PORT=$PORT) ;;
  *)         echo unknown scenario; exit 2 ;;
esac

env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests "${ARGS[@]}" \
  timeout 3 "$BIN" >"$WORK/log" 2>&1 &
PID=$!
sleep 1.2
printf '%-10s main/livez=%s admin/auth=%s\n' "${1:-ok}" \
  "$(curl -s -o /dev/null -m 2 -w '%{http_code}' "http://127.0.0.1:$PORT/livez")" \
  "$(curl -s -o /dev/null -m 2 -w '%{http_code}' "http://127.0.0.1:$ADMIN_PORT/auth")"
kill $PID 2>/dev/null; wait $PID 2>/dev/null
echo '--- 日志（前 3 行）---'
head -3 "$WORK/log"
