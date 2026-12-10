#!/usr/bin/env bash
# F1 复核：登录只取一次 authGate；5/8 并发登录应当全部 200 且都在槽位外完成。
# 另观察日志里 "login" 记录的条数（用于判断坏 JSON 是否也写了一条 success=false）。
set -uo pipefail
BASE=${1:?usage: probe-login.sh BASE}
TOKEN=${AUTH_TOKEN:-sync_center_panel}

echo "== 单个登录 =="
curl -s -o /dev/null -w 'single=%{http_code} t=%{time_total}\n' -X POST "$BASE/api/auth" -d "{\"token\":\"$TOKEN\"}"

for n in 2 5 8; do
  echo "== $n 个并发登录（期望全部 200，耗时约 1 秒）=="
  for i in $(seq "$n"); do
    ( curl -s -o /dev/null -w "%{http_code}@%{time_total} " -X POST "$BASE/api/auth" -d "{\"token\":\"$TOKEN\"}" ) &
  done
  wait
  echo
done

echo "== 错误口令并发 3 路（期望全部 401，不能出现 503）=="
for i in 1 2 3; do
  ( curl -s -o /dev/null -w "%{http_code}@%{time_total} " -X POST "$BASE/api/auth" -d '{"token":"wrong_token_value"}' ) &
done
wait; echo
