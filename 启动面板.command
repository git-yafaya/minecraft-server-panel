#!/bin/bash
set -eu
cd "$(dirname "$0")"
url=http://127.0.0.1:8765
ready() { /usr/bin/curl --noproxy '*' -fsS --max-time 3 "$url/api/state" >/dev/null 2>&1; }
if ! ready; then
  if /usr/sbin/lsof -nP -iTCP:8765 -sTCP:LISTEN >/dev/null; then
    echo '8765 端口已被其他程序占用。'
    exit 1
  fi
  export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"
  binary="$PWD/.build/mc-panel"
  if command -v go >/dev/null; then
    mkdir -p .build
    go build -trimpath -o "$binary" .
  elif [[ ! -x "$binary" ]]; then
    echo '首次构建需要 Go 1.24 或更高版本和 Xcode 命令行工具。'
    exit 1
  fi
  /usr/bin/screen -dmS tno-panel "$binary"
  for i in {1..20}; do ready && break; sleep 0.3; done
  ready || { echo '管理面板启动失败。'; exit 1; }
fi
/usr/bin/open "$url"
