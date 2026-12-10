#!/usr/bin/env bash
# 本轮（rev-core）探针的统一入口。
# 每个探针在独立临时 DATA_DIR + 空闲端口上起一个自建实例，退出时 kill，不碰 18080 主服务。
# 依赖：curl、jq、python3、podman（仅 probe-healthcheck-wget.sh）、项目源码里的 go 工具链。
# 二进制默认 /tmp/rev-core-7f92c9/app/sync-center；不存在时用 go build 现场编译。
set -uo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
SRC=$(cd "$HERE/../../../.." && pwd)
APPDIR=/tmp/rev-core-7f92c9/app
BIN=$APPDIR/sync-center
mkdir -p "$APPDIR"

if [ ! -x "$BIN" ]; then
  echo "building $BIN from $SRC"
  ( cd "$SRC" && CGO_ENABLED=0 go build -ldflags='-w -s' -trimpath -o "$BIN" . ) || exit 1
fi
if [ ! -f /tmp/rev-core-7f92c9/config.yaml ]; then
  cat > /tmp/rev-core-7f92c9/config.yaml <<'EOF'
namespaces:
  - name: "default"
    tokens:
      - "sync_default_rw_2026a:rw"
      - "sync_default_ro_2026a:r"
  - name: "work"
    tokens:
      - "sync_work_rw_2026a:rw"
EOF
  chmod 600 /tmp/rev-core-7f92c9/config.yaml
fi

for probe in \
  probe-admin-listen.sh \
  probe-admin-env-order.sh \
  probe-admin-args.sh \
  probe-admin-same-socket.sh \
  probe-admin-frontend-paths.sh \
  probe-gc-damaged-body.sh \
  probe-damaged-head-gc.sh \
  probe-empty-blob-commit.sh \
  probe-error-codes.sh \
  probe-gc-disabled-warning.sh \
  probe-commit-fds.sh \
  probe-route-table.sh \
; do
  echo "=================== $probe ==================="
  bash "$HERE/$probe" 2>&1
  echo
done
echo "=================== probe-healthcheck-wget.sh（需要 podman） ==================="
bash "$HERE/probe-healthcheck-wget.sh" 2>&1
