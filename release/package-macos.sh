#!/bin/bash
set -euo pipefail
cd -- "$(dirname "$0")/.."
[[ $(uname -s) == Darwin ]] || { echo '请在 macOS 上构建。' >&2; exit 1; }
arch=$(go env GOARCH)
[[ $(go env GOOS) == darwin && $arch == "$(go env GOHOSTARCH)" ]] || { echo '请使用本机 macOS 架构构建。' >&2; exit 1; }
mkdir -p dist
stage=$(/usr/bin/mktemp -d "$PWD/dist/.package.XXXXXX")
trap 'rm -rf -- "$stage"' EXIT
folder="$stage/MC-Server-Panel"
mkdir -p "$folder/可选桥接" "$folder/licenses"
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags='-s -w -X main.defaultGameDirectory=.' -o "$folder/mc-panel" .
install -m 755 release/{启动面板,绑定服务端,退出面板}.command "$folder"
install -m 644 release/使用说明.md "$folder"
install -m 644 player_network.js "$folder/可选桥接/panel_player_network.js"
install -m 644 rank_bridge.js "$folder/可选桥接/panel_rank_bridge.js"
install -m 644 chunky_bridge.js "$folder/可选桥接/panel_chunky.js"
goroot=$(go env GOROOT)
go_license="$goroot/LICENSE"
if [[ ! -f $go_license ]]; then go_license="$goroot/../LICENSE"; fi
install -m 644 "$go_license" "$folder/licenses/Go.txt"
install -m 644 "$(go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3)/LICENSE" "$folder/licenses/go-sqlite3.txt"
archive="MC-Server-Panel-macOS-$arch.zip"
LC_ALL=en_US.UTF-8 /usr/bin/tar --format zip --no-mac-metadata -cf "$stage/$archive" -C "$stage" MC-Server-Panel
/bin/mv -f "$stage/$archive" "dist/$archive"
echo "$PWD/dist/$archive"
