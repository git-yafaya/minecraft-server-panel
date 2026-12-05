#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
game=$(cd -P -- "../[1.21.1]新生异土服务端" && pwd -P)
url=http://127.0.0.1:8765
ready() {
  local bound
  bound=$(/usr/bin/curl --noproxy '*' -fsS --max-time 3 "$url/api/binding" 2>/dev/null | /usr/bin/plutil -extract game raw -o - - 2>/dev/null) && [[ $bound == "$game" ]]
}
if ! ready; then
  if /usr/sbin/lsof -nP -iTCP:8765 -sTCP:LISTEN >/dev/null; then
    echo '8765 端口已被其他面板或程序占用，请先核对正在管理的服务端。'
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
  /usr/bin/screen -dmS tno-panel "$binary" -game "$game"
  for i in {1..20}; do ready && break; sleep 0.3; done
  ready || { echo '管理面板启动失败。'; exit 1; }
fi
/usr/bin/open "$url"
