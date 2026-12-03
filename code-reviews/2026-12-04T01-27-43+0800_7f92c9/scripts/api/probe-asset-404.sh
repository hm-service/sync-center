#!/bin/bash
# [P3][F-A2] 面板静态资源缺失时返回 JSON 错误体而不是 404 页面，浏览器里表现为资源加载失败无法识别。
# 以 favicon 为例：public 目录下只有 favicon.svg，请求 html/favicon.ico 落在 site() 的 default 分支。
. "$(dirname "$0")/common.sh"
build_binary
PORT=${1:-18094}
PID=$(start_server asset $PORT)
B=http://127.0.0.1:$PORT
trap 'stop_server "$PID"' EXIT
for p in /favicon.ico /favicon.svg /assets/missing.js /admin/favicon.ico; do
  printf '%-24s %s  %s\n' "$p" "$(code --path-as-is "$B$p")" "$(curl -s --path-as-is "$B$p" | head -c 120)"
done
echo '（/favicon.ico 是浏览器对未声明图标的默认探测；站点已声明 /favicon.svg，故影响有限）'
