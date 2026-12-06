#!/bin/bash
set -euo pipefail
base=$(cd -P -- "$(dirname "$0")" && pwd)
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
export MC_PANEL_BINARY="$base/.build/mc-panel"
if command -v go >/dev/null; then
  (cd -- "$base" && mkdir -p .build && go build -trimpath -o "$MC_PANEL_BINARY" ./backend)
elif [[ ! -x $MC_PANEL_BINARY ]]; then
  echo '首次构建需要 Go 和 Xcode 命令行工具，或直接打开分发包。' >&2
  exit 1
fi
exec "$base/release/启动面板.command" "$@"
