#!/bin/bash
set -euo pipefail
umask 077
cd -P -- "$(dirname "$0")"
binary="${MC_PANEL_BINARY:-$PWD/mc-panel}"
settings="${MC_PANEL_HOME:-$HOME/Library/Application Support/MC Server Panel}"
current="$settings/当前服务端"
port="${MC_PANEL_PORT:-8765}"
fail() { echo "$*" >&2; exit 1; }
[[ $port =~ ^[1-9][0-9]{0,4}$ ]] && ((port <= 65535)) || fail '面板端口须为 1–65535。'
url="http://127.0.0.1:$port"
session=tno-panel
[[ $port == 8765 ]] || session="tno-panel-$port"
live_binding() { /usr/bin/curl --noproxy '*' -fsS --max-time 2 "$url/api/binding" 2>/dev/null; }
field() { /usr/bin/plutil -extract "$1" raw -o - - <<<"$2"; }
write_setting() {
  local tmp
  tmp=$(/usr/bin/mktemp "$1.XXXXXX")
  printf '%s\n' "$2" > "$tmp"
  /bin/mv -f "$tmp" "$1"
}

active_json=$(live_binding) || active_json=''
active=''
if [[ -n $active_json ]]; then
  active=$(field game "$active_json") || fail "端口 $port 上的程序没有提供服务端绑定信息。"
elif /usr/sbin/lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null; then
  fail "端口 $port 已被占用。请先退出使用该端口的旧面板或应用。"
fi
if [[ ${1:-} == --quit ]]; then
  if [[ -z $active ]]; then echo '面板已退出。'; exit 0; fi
  [[ $(field canQuit "$active_json") == true ]] || fail '请等面板操作完成，或先取消等待中的维护、备份计划。'
  pid=$(field pid "$active_json")
  [[ $pid =~ ^[1-9][0-9]*$ && $(/usr/sbin/lsof -nP -t -iTCP:"$port" -sTCP:LISTEN) == "$pid" ]] || fail '未能确认面板进程，请重新打开退出器。'
  /bin/kill -TERM "$pid"
  for i in {1..50}; do
    if ! /bin/kill -0 "$pid" 2>/dev/null; then echo '管理面板已退出。'; exit 0; fi
    sleep 0.2
  done
  fail '面板正在完成退出，请稍后重试。'
fi
bind_only=false
if [[ ${1:-} == --bind ]]; then bind_only=true; shift; fi
if (( $# > 1 )); then fail '一次只能绑定一个服务端目录。'; fi
if (( $# == 1 )); then
  selected=$1
elif ! "$bind_only" && [[ -f $current ]]; then
  selected=$(<"$current")
  if [[ ! -d $selected && $selected == "${MC_PANEL_LEGACY_PREVIOUS_GAME:-}" && -d ${MC_PANEL_LEGACY_GAME:-} ]]; then
    selected=$MC_PANEL_LEGACY_GAME
  fi
elif ! "$bind_only" && [[ -n $active ]]; then
  selected=$active
elif ! "$bind_only" && [[ -d ${MC_PANEL_LEGACY_GAME:-} ]]; then
  selected=$MC_PANEL_LEGACY_GAME
else
  selected=$(/usr/bin/osascript -e 'POSIX path of (choose folder with prompt "选择包含开服程序的 Minecraft 服务端目录")') || exit 1
fi
game=$(cd -P -- "$selected" 2>/dev/null && pwd -P) || fail '服务端目录不存在，请重新打开「绑定服务端.command」选择。'
if [[ -n $active && $active != "$game" ]]; then
  fail "当前面板正在管理 ${active}。请双击「退出面板.command」后再重新绑定。"
fi
"$binary" -setup -game "$game"
/bin/mkdir -p "$settings/servers"
key=$(printf '%s' "$game" | /usr/bin/shasum -a 256)
record="$settings/servers/${key%% *}.json"
if [[ -n $active_json ]]; then
  # 接手同一台正在运行的面板时，保留它原来的历史库和存档恢复点。
  database=$(field database "$active_json")
  backups=$(field backups "$active_json")
  [[ $database == /* && $backups == /* ]] || fail '现有面板未提供有效的数据目录。'
elif [[ -f $record ]]; then
  saved=$(<"$record")
  [[ $(field game "$saved") == "$game" ]] || fail '已保存的服务端绑定记录不匹配。'
  database=$(field database "$saved")
  backups=$(field backups "$saved")
  [[ $database == /* && $backups == /* ]] || fail '已保存的面板数据路径无效。'
elif [[ -n ${MC_PANEL_LEGACY_GAME:-} && $game == "$MC_PANEL_LEGACY_GAME" && ${MC_PANEL_LEGACY_DB:-} == /* ]]; then
  database="$MC_PANEL_LEGACY_DB"
  backups="${MC_PANEL_LEGACY_BACKUPS:-$(dirname "$game")/存档恢复点}"
else
  database="$game/.mc-panel/performance.sqlite3"
  backups="$game/.mc-panel/存档恢复点"
fi
if "$bind_only"; then
  if [[ -n $active_json ]]; then write_setting "$record" "$active_json"; fi
  write_setting "$current" "$game"
  echo "已绑定。双击「启动面板.command」即可管理这份服务端。"
  exit 0
fi
if [[ -z $active ]]; then
  /bin/mkdir -p -- "$(dirname "$database")"
  /usr/bin/screen -dmS "$session" "$binary" -game "$game" -db "$database" -backups "$backups" -port "$port"
  for i in {1..30}; do
    if active_json=$(live_binding); then break; fi
    sleep 0.2
  done
  [[ -n $active_json ]] || fail "面板启动失败。请检查 $database 所在目录的写入权限及端口 ${port}。"
  [[ $(field game "$active_json") == "$game" ]] || fail '此端口正在管理另一份服务端，请重新绑定。'
fi
write_setting "$record" "$active_json"
write_setting "$current" "$game"
echo "服务端：$game"
echo "管理面板：$url"
if [[ ${MC_PANEL_NO_OPEN:-0} != 1 ]]; then /usr/bin/open "$url"; fi
