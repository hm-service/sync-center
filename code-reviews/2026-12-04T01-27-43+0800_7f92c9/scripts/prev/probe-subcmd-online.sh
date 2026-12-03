#!/usr/bin/env bash
# 观察服务在线时 gc 子命令的耗时与结果（是否在 1 秒 grace 窗口内就结束，而不是等 flock）。
# 用法：bash probe-subcmd-online.sh BASE DATA_DIR
set -uo pipefail
BASE=${1:?usage: probe-subcmd-online.sh BASE DATA_DIR}
DATA=${2:?usage: probe-subcmd-online.sh BASE DATA_DIR}
APP=${APP:-/tmp/rev-7f92c9/app}
RW=sync_default_rw_2026a

echo '== 服务在线时并行发 6 个 gc 子命令，统计耗时与退出码 =='
for i in 1 2 3 4 5 6; do
  ( start=$(date +%s%N); DATA_DIR="$DATA" "$APP" gc > "/tmp/rev-gc-online.$i" 2>&1; code=$?; end=$(date +%s%N);
    ms=$(( (end - start) / 1000000 ));
    printf 'gc#%d exit=%d t=%dms %s\n' "$i" "$code" "$ms" "$(tr -d '\n' < "/tmp/rev-gc-online.$i" | cut -c1-90)"; rm -f "/tmp/rev-gc-online.$i" ) &
done
wait

echo '== 期望（若子命令拒绝在线运行）：exit!=0 并给出明确原因 =='
