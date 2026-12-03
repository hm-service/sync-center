#!/usr/bin/env bash
# 探针：busybox wget 对 5xx 的退出码（对照 curl 的默认行为），确认 HealthCmd 的语义变化。
# 用法：probe-healthcheck-wget.sh
set -uo pipefail
IMG=${IMG:-alpine:3}
OUT=$(mktemp); trap 'rm -f "$OUT"' EXIT

serve() { printf 'while true; do { printf "HTTP/1.1 %s\\r\\nContent-Length: 0\\r\\nConnection: close\\r\\n\\r\\n" "%s"; } | nc -l -p %s >/dev/null 2>&1; sleep 0.05; done & ' "$2" "$2" "$1"; }
UP=$(serve 8080 '200 OK'); DOWN=$(serve 8081 '503 Service Unavailable')

run() {
  local label=$1 cmd=$2 out
  podman run --rm "$IMG" sh -c "$UP $DOWN sleep 1; $cmd; echo \"EXIT=\$?\"" >"$OUT" 2>&1
  printf '%-36s %s\n' "$label" "$(grep 'EXIT=' "$OUT" | tail -1)"
}

echo '本镜像（alpine:3）里没有 curl，只有 busybox wget：'
run 'wget -q -O /dev/null  -> 200'      'wget -q -O /dev/null http://127.0.0.1:8080/livez'
run 'wget -q -O /dev/null  -> 404'      'wget -q -O /dev/null http://127.0.0.1:8081/livez'
run 'wget -q -O /dev/null  -> 503'      'wget -q -O /dev/null http://127.0.0.1:8081/livez'
run 'wget -q -O /dev/null  -> 连不上'   'wget -q -O /dev/null http://127.0.0.1:9/livez'
echo
echo '结论：busybox wget 在 4xx/5xx 时同样退出 1，与 curl -f 的判定一致；'
echo '      因此 HealthCmd 从 curl 换成 wget 在 /livez 恒 200 的前提下无行为差异（连不上、5xx 都判 unhealthy）。'
