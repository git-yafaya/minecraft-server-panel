#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname "$0")/.."
target=$(go env GOOS)
arch=$(go env GOARCH)
binary=mc-panel
case $target in
  darwin)
    platform=macOS
    export MACOSX_DEPLOYMENT_TARGET=13.0
    export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
    export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
    ;;
  linux) platform=Linux ;;
  windows) platform=Windows; binary=mc-panel.exe ;;
  *) echo "暂不支持为 $target 构建发行包" >&2; exit 1 ;;
esac
output=${1:-dist}
mkdir -p -- "$output"
output=$(cd -- "$output" && pwd)
stage=$(mktemp -d "$output/.package.XXXXXX")
trap 'rm -rf -- "$stage"' EXIT
payload="$stage"
if [[ $target == windows ]]; then payload="$stage/payload"; fi
folder="$payload/MC-Server-Panel"
mkdir -p "$folder/可选桥接" "$folder/licenses"
CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags="-s -w ${PANEL_LDFLAGS:-}" -o "$folder/$binary" ./backend
case $target in
  darwin) install -m 755 release/{启动面板,绑定服务端,退出面板}.command "$folder" ;;
  windows) install -m 644 release/start-panel.{cmd,ps1} "$folder" ;;
  linux) install -m 755 release/start-panel.sh "$folder" ;;
esac
install -m 644 release/使用说明.md "$folder"
install -m 644 bridges/player_network.js "$folder/可选桥接/panel_player_network.js"
install -m 644 bridges/rank_bridge.js "$folder/可选桥接/panel_rank_bridge.js"
install -m 644 bridges/chunky_bridge.js "$folder/可选桥接/panel_chunky.js"
goroot=$(go env GOROOT)
go_license="$goroot/LICENSE"
if [[ ! -f $go_license ]]; then go_license="$goroot/../LICENSE"; fi
install -m 644 "$go_license" "$folder/licenses/Go.txt"
install -m 644 "$(go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3)/LICENSE" "$folder/licenses/go-sqlite3.txt"
install -m 644 "$(go list -m -f '{{.Dir}}' github.com/pelletier/go-toml/v2)/LICENSE" "$folder/licenses/go-toml.txt"
yaml_dir=$(go list -m -f '{{.Dir}}' go.yaml.in/yaml/v3)
install -m 644 "$yaml_dir/LICENSE" "$folder/licenses/yaml.txt"
install -m 644 "$yaml_dir/NOTICE" "$folder/licenses/yaml-NOTICE.txt"
archive="MC-Server-Panel-$platform-$arch.zip"
if [[ $target == windows ]]; then
  GOOS="$(go env GOHOSTOS)" GOARCH="$(go env GOHOSTARCH)" go run ./scripts/zipdir.go "$payload" > "$stage/$archive"
elif [[ $(uname -s) == Darwin ]]; then
  LC_ALL=en_US.UTF-8 /usr/bin/tar --format zip --no-mac-metadata -cf "$stage/$archive" -C "$stage" MC-Server-Panel
else
  (cd "$stage" && zip -qr "$archive" MC-Server-Panel)
fi
mv -f -- "$stage/$archive" "$output/$archive"
echo "$output/$archive"
