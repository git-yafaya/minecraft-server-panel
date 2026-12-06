#!/bin/sh
set -eu
umask 077
binary=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)/mc-panel
record=${XDG_CONFIG_HOME:-"$HOME/.config"}/mc-panel/current
game=${1:-}
if [ -z "$game" ] && [ -r "$record" ]; then
  IFS= read -r game < "$record" || :
  [ -d "$game" ] || game=
fi
if [ -z "$game" ]; then
  printf '请输入服务端根目录：' >&2
  IFS= read -r game || { echo '用法：./start-panel.sh "/path/to/server"' >&2; exit 1; }
fi
game=$(CDPATH='' cd -- "$game" && pwd -P)
"$binary" -setup -game "$game"
mkdir -p -- "$(dirname "$record")"
tmp=$(mktemp "$record.XXXXXX")
trap 'rm -f -- "$tmp"' EXIT
printf '%s\n' "$game" > "$tmp"
mv -f -- "$tmp" "$record"
if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] && [ "${MC_PANEL_NO_OPEN:-0}" != 1 ]; then
  exec "$binary" -game "$game" -port "${MC_PANEL_PORT:-8765}" -open
fi
exec "$binary" -game "$game" -port "${MC_PANEL_PORT:-8765}"
