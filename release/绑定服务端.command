#!/bin/bash
set -eu
exec "$(dirname "$0")/启动面板.command" --bind "$@"
