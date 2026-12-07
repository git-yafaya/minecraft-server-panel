#!/bin/bash
set -euo pipefail
umask 077
base=$(cd -P -- "$(dirname "$0")" && pwd)
binary="${MC_PANEL_BINARY:-$base/mc-panel}"
port="${MC_PANEL_PORT:-8765}"
fail() { echo "$*" >&2; exit 1; }
[[ $port =~ ^[1-9][0-9]{0,4}$ ]] && ((port <= 65535)) || fail '面板端口须为 1–65535。'
url="http://127.0.0.1:$port"
binding() { /usr/bin/curl --noproxy '*' -fsS --max-time 2 "$url/api/binding" 2>/dev/null; }
field() { /usr/bin/plutil -extract "$1" raw -o - - <<<"$2"; }
live=$(binding) || live=''
if [[ -n $live ]]; then
  pid=$(field pid "$live") || fail "端口 $port 上的程序无法识别。"
  [[ $pid =~ ^[1-9][0-9]*$ ]] || fail '无法确认面板进程。'
elif /usr/sbin/lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null; then
  fail "端口 $port 已被其他程序占用。"
fi
if [[ ${1:-} == --quit ]]; then
  if [[ -z $live ]]; then echo '面板已退出。'; exit 0; fi
  [[ $(field canQuit "$live") == true ]] || fail '请等面板操作完成，或先取消等待中的维护、备份计划。'
  [[ $(/usr/sbin/lsof -nP -t -iTCP:"$port" -sTCP:LISTEN) == "$pid" ]] || fail '无法核对面板监听进程。'
  /bin/kill -TERM "$pid"
  for i in {1..50}; do
    if ! /bin/kill -0 "$pid" 2>/dev/null; then echo '管理面板已退出。'; exit 0; fi
    sleep 0.2
  done
  fail '面板正在完成退出，请稍后重试。'
fi
address="$url/"
if [[ ${1:-} == --bind ]]; then address="$url/?setup=1"; shift; fi
(( $# <= 1 )) || fail '一次只能选择一个服务端目录。'
args=(-manage -port "$port")
if (( $# == 1 )); then
  dir=$1
  [[ $dir == /* ]] || dir="$PWD/$dir"
  args+=(-game "$dir")
  encoded=$(/usr/bin/osascript -l JavaScript -e 'function run(args) { return encodeURIComponent(args[0]); }' "$dir")
  address="$url/?setup=1&dir=$encoded"
fi
if [[ -z $live ]]; then
  /usr/bin/nohup "$binary" "${args[@]}" </dev/null >/dev/null 2>&1 &
  child=$!
  for i in {1..40}; do
    if live=$(binding); then break; fi
    if ! /bin/kill -0 "$child" 2>/dev/null; then break; fi
    sleep 0.2
  done
  [[ -n $live ]] || fail "面板启动失败，请检查端口 $port 和用户配置目录的写入权限。"
fi
/usr/bin/curl --noproxy '*' -fsS --max-time 3 "$url/api/instances" >/dev/null || fail '该端口运行着旧版面板，请先运行「退出面板.command」再打开新版。'
echo "管理面板：$address"
if [[ ${MC_PANEL_NO_OPEN:-0} != 1 ]]; then /usr/bin/open "$address"; fi
