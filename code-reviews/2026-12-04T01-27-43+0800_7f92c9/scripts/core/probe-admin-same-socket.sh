#!/usr/bin/env bash
# 探针：主监听与 ADMIN 监听落在同一个 socket 时（HOST:PORT 与 ADMIN_HOST:ADMIN_PORT 文本不同、
# 但实际绑到同一 address:port），两个 *http.Server 抢同一个端口：
# 谁先 Listen 谁拿端口，另一个 ListenAndServe 返回 address already in use，main 立刻 os.Exit(1)。
# 用法：probe-admin-same-socket.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
PORT=${PORT:-18140}
WORK=$(mktemp -d /tmp/rev-core-7f92c9/samesockXXXXXX); DATA=$WORK/data; mkdir -p "$DATA"
trap 'rm -rf "$WORK"' EXIT

echo '场景 A：HOST=0.0.0.0 PORT=18140，ADMIN_HOST=127.0.0.1 ADMIN_PORT=18140（配置校验放行）'
env HOST=0.0.0.0 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  ADMIN_HOST=127.0.0.1 ADMIN_PORT=$PORT \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  timeout 4 "$BIN" >"$WORK/a.log" 2>&1
echo "  exit=$?"
grep -E 'server started|listen|shutdown' "$WORK/a.log" | cut -c1-220

echo
echo '场景 B：HOST=127.0.0.1 PORT=18140，ADMIN_HOST=::ffff:127.0.0.1 ADMIN_PORT=18140（IPv4 映射地址，同一个 socket）'
env HOST=127.0.0.1 PORT=$PORT DATA_DIR="$DATA" CONFIG_FILE="$CFG" \
  ADMIN_HOST=::ffff:127.0.0.1 ADMIN_PORT=$PORT \
  AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests \
  timeout 4 "$BIN" >"$WORK/b.log" 2>&1
echo "  exit=$?"
grep -E 'server started|listen|shutdown' "$WORK/b.log" | cut -c1-220

echo
echo '结论：配置层只比较字符串（cfg.AdminEnabled() && adminHost == cfg.Host && adminPort == cfg.Port），'
echo '      任何「文本不同但 socket 相同」的组合都会通过校验，然后在运行时因端口冲突退出。'
