#!/bin/bash
set -euo pipefail
cd -P -- "$(dirname "$0")"
export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
export MC_PANEL_BINARY="$PWD/.build/mc-panel"
if command -v go >/dev/null; then
  mkdir -p .build
  go build -trimpath -o "$MC_PANEL_BINARY" .
elif [[ ! -x $MC_PANEL_BINARY ]]; then
  echo '首次构建需要 Go 和 Xcode 命令行工具，或直接打开分发包。' >&2
  exit 1
fi
# 从旧版源码启动器迁移时沿用原服的历史库和恢复点。
export MC_PANEL_LEGACY_GAME="$(dirname "$PWD")/[1.21.1]新生异土服务端"
export MC_PANEL_LEGACY_DB="$PWD/performance.sqlite3"
exec "$PWD/release/启动面板.command" "$@"
