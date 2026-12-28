#!/usr/bin/env bash
# Builds the release binaries and SHA256SUMS into dist/ (ADR 0036).
# Usage: scripts/build-release.sh v0.1.0
set -euo pipefail

readonly VERSION="${1:?usage: $0 <version, e.g. v0.1.0>}"
readonly DIR_DIST="dist"
readonly TARGETS_DTYD="linux/amd64 linux/arm64"
readonly TARGETS_DTY="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"

rm -rf "$DIR_DIST"
mkdir -p "$DIR_DIST"

build() {
  local binary="$1" target="$2"
  local os="${target%/*}" arch="${target#*/}"
  echo "building $binary for $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" \
    -o "$DIR_DIST/${binary}_${os}_${arch}" "./cmd/$binary"
}

for t in $TARGETS_DTYD; do build dtyd "$t"; done
for t in $TARGETS_DTY; do build dty "$t"; done

checksum() {
  if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}
(cd "$DIR_DIST" && checksum -- *_* > SHA256SUMS)
cat "$DIR_DIST/SHA256SUMS"
