#!/bin/bash
# 依次执行本轮 api 评审的探针。端口从 18094 起，每个探针自带实例并在退出时 kill。
set -u
cd "$(dirname "$0")" || exit 1
for probe in probe-error-contract.sh probe-login-gate.sh probe-asset-404.sh; do
  echo "======== $probe ========"
  bash "./$probe" "${1:-}" || echo "FAILED: $probe"
  echo
done
