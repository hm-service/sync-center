#!/usr/bin/env bash
# F1 补充：坏 JSON 的登录请求先取 authGate、再等满 1 秒恒定等待，期间仍占槽位；
# 并且它在返回 400 之前就写了一条 "login" success=false 日志（无法区分"口令错误"与"请求体坏了"）。
# 用法：bash probe-login-body.sh BASE
set -uo pipefail
BASE=${1:?usage: probe-login-body.sh BASE}
TOKEN=${AUTH_TOKEN:-sync_center_panel}

echo '== 8 路并发坏 JSON：期望立即 400；实测各占满约 1 秒才返回 =='
for i in $(seq 1 8); do
  ( curl -s -o /dev/null -w '%{http_code}@%{time_total} ' --max-time 15 -X POST "$BASE/api/auth" -d 'not-json' ) &
done
wait; echo

echo '== 紧接着的两次合法登录：应仍为 200 且约 1 秒 =='
for i in 1 2; do
  ( curl -s -o /dev/null -w '%{http_code}@%{time_total} ' --max-time 15 -X POST "$BASE/api/auth" -d "{\"token\":\"$TOKEN\"}" ) &
done
wait; echo
echo '== 日志核对：每条 status=400 的请求都对应一条 login success=false =='
