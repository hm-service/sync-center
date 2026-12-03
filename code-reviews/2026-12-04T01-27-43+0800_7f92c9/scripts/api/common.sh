#!/bin/bash
# 公共函数：编译受审二进制、起一个独立实例、收尾 kill。
# 用法：. "$(dirname "$0")/common.sh"
set -u

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../.." && pwd)   # sync-center 根目录
WORK=${REVIEW_WORK:-/tmp/sc-review-7f92c9}
BIN=$WORK/sc

build_binary() {
  mkdir -p "$WORK"
  if [ ! -x "$BIN" ] || [ "${REVIEW_REBUILD:-0}" = 1 ]; then
    ( cd "$REPO" && go build -o "$BIN" . ) || { echo "build failed"; exit 1; }
  fi
}

# write_config <dir>：写入包含 default(读写+只读) 与 work(rw) 两个 namespace 的配置
write_config() {
  mkdir -p "$1"
  cat > "$1/config.yaml" <<'EOF'
namespaces:
  - name: "default"
    tokens:
      - "sync_default_rw_2026a:rw"
      - "sync_default_ro_2026a:r"
  - name: "work"
    tokens:
      - "sync_work_rw_2026a:rw"
EOF
}

# start_server <tag> <port> [env...]：起一个实例，输出 pid 到 stdout
start_server() {
  local tag=$1 port=$2; shift 2
  local dir=$WORK/$tag
  mkdir -p "$dir/data"
  write_config "$dir"
  ( set -a
    HOST=127.0.0.1 PORT=$port DATA_DIR=$dir/data CONFIG_FILE=$dir/config.yaml \
    AUTH_TOKEN=panel_token_for_probe_01 READYZ_TOKEN=readyz_token_for_probe01 \
    SESSION_SIGNING_KEY=session_key_for_probe_0123456789abcd \
    GC_TOKEN= TRUSTED_PROXIES=127.0.0.1/32,::1/128 TZ=Asia/Shanghai \
    env "$@" "$BIN" > "$dir/server.log" 2>&1 & echo $! > "$dir/pid" )
  sleep 1.5
  cat "$dir/pid"
}

stop_server() { kill "$1" 2>/dev/null; wait "$1" 2>/dev/null; true; }

# code <curl args...>：打印 HTTP 状态码
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }

RW='Authorization: Bearer sync_default_rw_2026a'
RO='Authorization: Bearer sync_default_ro_2026a'
GC='Authorization: Bearer gc_token_for_probe_0123'
