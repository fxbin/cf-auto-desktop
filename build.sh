#!/usr/bin/env bash
# [INPUT]: Go、Command Line Tools、图标与应用清单
# [OUTPUT]: build/bin 下的独立 macOS 应用
# [POS]: 本地与 CI 共用的构建入口
# [PROTOCOL]: Update this header on change, then check AGENTS.md
set -euo pipefail
cd "$(dirname "$0")"
[[ "$(uname -s)" == Darwin ]] || { echo "请在 macOS 构建" >&2; exit 1; }
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0
mode=${1:-$(go env GOARCH)}
case "$mode" in
  dev) exec go run . ;;
  arm64|amd64|universal) ;;
  *) echo "用法 ./build.sh [arm64|amd64|universal|dev]" >&2; exit 1 ;;
esac

name='CF Auto Desktop'
mkdir -p build/bin
stage=$(mktemp -d build/bin/.stage.XXXXXX)
trap 'rm -rf "$stage"' EXIT
bundle="$stage/$name.app"
contents="$bundle/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources"
cp build/darwin/Info.plist "$contents/"
plutil -lint "$contents/Info.plist"
bin="$contents/MacOS/$name"

compile() {
  GOARCH="$1" go build -trimpath -tags nethttpomithttp2 -ldflags="-s -w" -o "$2" .
}
if [[ "$mode" == universal ]]; then
  compile arm64 "$stage/arm64"
  compile amd64 "$stage/amd64"
  lipo -create "$stage/arm64" "$stage/amd64" -output "$bin"
else
  compile "$mode" "$bin"
fi

icons="$stage/icon.iconset"
mkdir "$icons"
for n in 16 32 128 256 512; do
  sips -z "$n" "$n" build/appicon.png --out "$icons/icon_${n}x${n}.png" >/dev/null
  sips -z "$((2*n))" "$((2*n))" build/appicon.png --out "$icons/icon_${n}x${n}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$contents/Resources/iconfile.icns"
codesign --force --sign - "$bundle"
codesign --verify --strict "$bundle"
rm -rf "build/bin/$name.app"
mv "$bundle" build/bin/
du -sh "build/bin/$name.app"
