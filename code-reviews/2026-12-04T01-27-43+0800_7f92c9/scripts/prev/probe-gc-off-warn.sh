#!/usr/bin/env bash
# F5 复核：GC_INTERVAL=0 且未配 GC_TOKEN 时的启动告警（以及三种开关组合下 /admin/api/gc 是否注册）。
# 用法：bash probe-gc-off-warn.sh
set -uo pipefail
APP=${APP:-/tmp/rev-7f92c9/app}
CONFIG=${CONFIG:-/tmp/rev-7f92c9/config.yaml}
SHARED_SESSION_KEY=session_signing_key_7f3a9c2e5b8d1f4a6c0e9b3d7a2f5c8e

run_case() {
  local port=$1 interval=$2 gctoken=$3 label=$4
  local dir; dir=$(mktemp -d /tmp/rev-warn.XXXXXX)
  local pid
  if [ -n "$gctoken" ]; then
    GC_TOKEN="$gctoken" AUTH_TOKEN=sync_center_panel READYZ_TOKEN=readyz_token_2026_ops SESSION_SIGNING_KEY="$SHARED_SESSION_KEY" \
      GC_INTERVAL="$interval" HOST=127.0.0.1 PORT="$port" DATA_DIR="$dir" CONFIG_FILE="$CONFIG" \
      "$APP" > "$dir/log" 2>&1 &
  else
    env -u GC_TOKEN AUTH_TOKEN=sync_center_panel READYZ_TOKEN=readyz_token_2026_ops SESSION_SIGNING_KEY="$SHARED_SESSION_KEY" \
      GC_INTERVAL="$interval" HOST=127.0.0.1 PORT="$port" DATA_DIR="$dir" CONFIG_FILE="$CONFIG" \
      "$APP" > "$dir/log" 2>&1 &
  fi
  pid=$!
  for _ in $(seq 40); do curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$port/livez" && break; sleep 0.1; done
  local code; code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Authorization: Bearer gc_token_2026_ops' "http://127.0.0.1:$port/admin/api/gc")
  kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null
  echo "-- $label (GC_INTERVAL=$interval GC_TOKEN=${gctoken:-<empty>})  gc 路由 => $code"
  grep -E 'garbage collection is disabled|gc api disabled' "$dir/log" | sed 's/^/   /'
  rm -rf "$dir"
}

run_case 18122 0 "" 'both off'
run_case 18123 0 gc_token_2026_ops 'interval 0, token set'
run_case 18124 86400 "" 'interval on, token empty'
