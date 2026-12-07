#!/bin/bash
set -euo pipefail
[[ $(uname -s) == Darwin && $(go env GOOS) == darwin ]] || { echo '请在 macOS 上构建。' >&2; exit 1; }
exec bash "$(dirname "$0")/package.sh" "$@"
