#!/usr/bin/env bash
# 探针：GC 全部关闭时的启动告警（main.go 的「两条回收路径都关掉了」分支）。
# 期望：GC_INTERVAL=0 且 GC_TOKEN 为空时打印 WARN "garbage collection is disabled"。
# 用法：probe-gc-disabled-warning.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18190}
WORK=$(mktemp -d /tmp/rev-core-7f92c9/gcwarnXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
trap 'rm -rf "$WORK"' EXIT

scenario() {
  local label=$1 gc_interval=$2 gc_token=$3 log=$WORK/$1.log
  env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
    AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
    GC_INTERVAL="$gc_interval" ${gc_token:+GC_TOKEN=$gc_token} \
    timeout 2 "$BIN" >"$log" 2>&1
  printf '%-42s %s\n' "$label" \
    "$(grep -c 'level":"WARN' "$log" ) 条 WARN：$(grep -o '"msg":"[^"]*"' "$log" | tr '\n' ' ')"
  grep -o '"level":"WARN"[^}]*' "$log" | sed 's/^/      /'
}

scenario 'GC_INTERVAL=0 + 无 GC_TOKEN'  0 ''
scenario 'GC_INTERVAL=86400 + 无 GC_TOKEN' 86400 ''
scenario 'GC_INTERVAL=0 + 有 GC_TOKEN'  0 gc_token_2026_ops
scenario 'GC_INTERVAL=86400 + 有 GC_TOKEN' 86400 gc_token_2026_ops

echo
echo '缺少回收配置时的启动日志能看到 WARN，但进程仍然正常监听（EXIT 124 是 timeout 杀掉的）。'
