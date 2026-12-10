#!/usr/bin/env bash
# 起一个独立实例（全新 DATA_DIR、非 18080 端口），依次跑本轮复核用的探针。
# 用法：bash scripts/prev/run-all.sh [PORT]
set -uo pipefail

PORT=${1:-18121}
REPO_ROOT=$(cd "$(dirname "$0")/../../../.." && pwd)
APP=${APP:-/tmp/rev-7f92c9/app}
DATA=${DATA_DIR:-$(mktemp -d /tmp/rev-7f92c9-data.XXXXXX)}
CONFIG=${CONFIG_FILE:-/tmp/rev-7f92c9/config.yaml}
BASE="http://127.0.0.1:$PORT"

echo "repo     = $REPO_ROOT"
echo "binary   = $APP"
echo "data_dir = $DATA"
echo "base     = $BASE"

mkdir -p "$(dirname "$APP")" "$(dirname "$CONFIG")"
export APP DATA CONFIG
if [ ! -x "$APP" ]; then
  ( cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$APP" . ) || exit 1
fi
cat > "$CONFIG" <<'YAML'
namespaces:
  - name: "default"
    tokens:
      - "sync_default_rw_2026a:rw"
      - "sync_default_r_2026aa:r"
  - name: "work"
    tokens:
      - "sync_work_rw_2026a:rw"
YAML

# 让 git 子命令在探针里可用
GIT_COMMIT=$(cd "$REPO_ROOT" && git rev-parse HEAD)
export GIT_COMMIT
echo "commit   = $GIT_COMMIT"

mkdir -p "$DATA"
AUTH_TOKEN=sync_center_panel READYZ_TOKEN=readyz_token_2026_ops \
SESSION_SIGNING_KEY=session_signing_key_7f3a9c2e5b8d1f4a6c0e9b3d7a2f5c8e \
GC_TOKEN=gc_token_2026_ops \
HOST=127.0.0.1 PORT="$PORT" DATA_DIR="$DATA" CONFIG_FILE="$CONFIG" \
  "$APP" > "$DATA/server.log" 2>&1 &
SERVER_PID=$!
cleanup() { kill "$SERVER_PID" 2>/dev/null; wait "$SERVER_PID" 2>/dev/null; }
trap cleanup EXIT

for _ in $(seq 60); do
  if curl -s -o /dev/null --max-time 1 "$BASE/livez"; then break; fi
  sleep 0.1
done
curl -s -o /dev/null -w 'livez=%{http_code}\n' "$BASE/livez"

here=$(cd "$(dirname "$0")" && pwd)
bash "$here/probe-login.sh" "$BASE"
bash "$here/probe-login-body.sh" "$BASE"
bash "$here/probe-guard-stall.sh" "$BASE" "$DATA"
bash "$here/probe-flock-gap.sh" "$BASE" "$DATA"
# 只读租约会占用 default 的租约（写者随后 423），放在需要写 default 的探针之后
bash "$here/probe-readonly-lease.sh" "$BASE"
bash "$here/probe-subcmd-online.sh" "$BASE" "$DATA"
# 损坏快照会让后续回收一直 409，放最后
PORT="$PORT" CONFIG="$CONFIG" SERVER_PID="$SERVER_PID" bash "$here/probe-damaged-gc.sh" "$BASE" "$DATA"
echo "== server log =="
cat "$DATA/server.log"
