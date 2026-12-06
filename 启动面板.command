#!/bin/bash
set -euo pipefail
cd -P -- "$(dirname "$0")"
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
export MC_PANEL_BINARY="$PWD/.build/mc-panel"
if command -v go >/dev/null; then
  mkdir -p .build
  go build -trimpath -o "$MC_PANEL_BINARY" ./backend
elif [[ ! -x $MC_PANEL_BINARY ]]; then
  echo '首次构建需要 Go 和 Xcode 命令行工具，或直接打开分发包。' >&2
  exit 1
fi
workspace=$(dirname "$PWD")
server_name='[1.21.1]新生异土服务端'
export MC_PANEL_LEGACY_PREVIOUS_GAME="$workspace/$server_name"
export MC_PANEL_LEGACY_GAME="$workspace/服务端/$server_name"
export MC_PANEL_LEGACY_DB="$PWD/data/performance.sqlite3"
export MC_PANEL_LEGACY_BACKUPS="$workspace/备份/存档恢复点"
if [[ ! -d $MC_PANEL_LEGACY_GAME && -d $MC_PANEL_LEGACY_PREVIOUS_GAME ]]; then
  MC_PANEL_LEGACY_GAME="$MC_PANEL_LEGACY_PREVIOUS_GAME"
  MC_PANEL_LEGACY_BACKUPS="$workspace/存档恢复点"
  if [[ ! -f $MC_PANEL_LEGACY_DB && -f $PWD/performance.sqlite3 ]]; then
    MC_PANEL_LEGACY_DB="$PWD/performance.sqlite3"
  fi
fi
exec "$PWD/release/启动面板.command" "$@"
