#!/bin/sh
set -eu
umask 077
binary=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)/mc-panel
[ "$#" -le 1 ] || { echo '用法：./start-panel.sh [服务端目录]' >&2; exit 1; }
game=${1:-}
set -- -manage -port "${MC_PANEL_PORT:-8765}"
if [ -n "$game" ]; then set -- "$@" -game "$game"; fi
if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] && [ "${MC_PANEL_NO_OPEN:-0}" != 1 ]; then
  set -- "$@" -open
fi
exec "$binary" "$@"
