#!/usr/bin/env bash
# 探针：adminEnv 的成对校验顺序。ADMIN_HOST 已给、ADMIN_PORT 为空时，
# 应当报「必须成对」还是「ADMIN_HOST 必须是 IP」？—— 实际总是报前者，IP 字面量校验不可达。
# 用法：probe-admin-env-order.sh
set -uo pipefail
BIN=${BIN:-/tmp/rev-core-7f92c9/app/sync-center}
CFG=${CFG:-/tmp/rev-core-7f92c9/config.yaml}
WORK=$(mktemp -d /tmp/rev-core-7f92c9/envorderXXXXXX)
SRC=$(cd "$(dirname "$0")/../../../.." && pwd)
trap 'rm -rf "$WORK"' EXIT

run() {
  local label=$1; shift
  HOST=127.0.0.1 PORT=18112 DATA_DIR="$WORK" CONFIG_FILE="$CFG" \
    AUTH_TOKEN=sync_center_panel_token READYZ_TOKEN=readyz_token_for_tests "$@" \
    timeout 5 "$BIN" >"$WORK/out" 2>&1
  printf '%-58s %s\n' "$label" "$(jq -r '.error // .msg' <"$WORK/out" 2>/dev/null | head -1)"
}

echo '生产二进制（只能看到最终那一句）：'
run 'ADMIN_HOST=localhost（ADMIN_PORT 未设）'      env ADMIN_HOST=localhost
run 'ADMIN_HOST=localhost ADMIN_PORT=18113'        env ADMIN_HOST=localhost ADMIN_PORT=18113
run 'ADMIN_HOST=127.0.0.1（ADMIN_PORT 未设）'      env ADMIN_HOST=127.0.0.1
run 'ADMIN_HOST=127.0.0.1 ADMIN_PORT=18113'        env ADMIN_HOST=127.0.0.1 ADMIN_PORT=18113

echo
echo '直接调 adminEnv（与 core/adminprobe_test.go 同一份探针源码，见同目录 adminprobe_test.go.txt）：'
if command -v go >/dev/null; then
  cd "${SRC}" && \
  cp "code-reviews/2026-12-04T01-27-43+0800_7f92c9/scripts/core/adminprobe_test.go.txt" core/zz_adminprobe_review_test.go && \
  go test ./core -run TestReviewAdminEnv -v -count=1 2>&1 | grep -E 'ADMIN|PASS|FAIL|ok' ; \
  rm -f core/zz_adminprobe_review_test.go
fi
