#!/bin/sh
# Build the NSGo client's executable with the app's identity from its
# manifest (cmd/pocket-nsgo/nsgo.yaml). The app ID is also the namespace of
# NSGo's desktop launch handoff.
set -eu
out=${1:?usage: build-nsgo-native.sh output}
case "$out" in
    /*) ;;
    *) out="$PWD/$out" ;;
esac
cd "$(dirname "$0")/../cmd/pocket-nsgo"
id=$(sed -n 's/^id: //p' nsgo.yaml)
name=$(sed -n 's/^name: //p' nsgo.yaml)
version=$(sed -n 's/^version: //p' nsgo.yaml)
: "${id:?missing NSGo app ID}" "${name:?missing NSGo app name}" "${version:?missing NSGo app version}"
core=github.com/nsgo-dev/nsgo/core
flags="-s -w -X '$core.appID=$id' -X '$core.appName=$name' -X '$core.appVersion=$version' -X 'main.version=${POCKET_VERSION:-dev}'"
if [ "${GOOS:-}" = windows ]; then
    flags="$flags -H=windowsgui"
fi
CGO_ENABLED=0 go build -trimpath -ldflags "$flags" -o "$out" .
