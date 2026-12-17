#!/bin/sh
set -eu
version=${1:?provide an x.y.z release version}
printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
arch=${2:?provide amd64 or arm64}
case $arch in amd64|arm64) ;; *) exit 2;; esac
out=${3:?provide output archive directory}
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" "${GO:-go}" build -trimpath -ldflags "-X main.buildVersion=$version" -o "$stage/raytube" ./cmd/raytube
sed -E 's/^ "version": "[^"]*",/ "version": "'"$version"'",/' app.json > "$stage/app.json"
cp icon.svg "$stage/icon.svg"
mkdir -p "$out"
tar -czf "$out/raytube-linux-$arch.tar.gz" -C "$stage" app.json raytube icon.svg
