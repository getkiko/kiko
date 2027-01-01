#!/bin/sh
# Builds kiko-browser, the built-in browser of macOS: a WKWebView window
# through one outbound.
#   scripts/release/build-browser.sh <amd64|arm64> <output>
set -eu

goarch=${1:?arch: amd64 or arm64}
output=${2:?output file}
case "$goarch" in
  amd64) clang_arch=x86_64 ;;
  arm64) clang_arch=arm64 ;;
  *) echo "unsupported arch: $goarch" >&2; exit 1 ;;
esac

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
clang -fobjc-arc -O2 -Wall -arch "$clang_arch" -mmacosx-version-min=12.0 \
  "$root/app/packaging/browser/main.m" \
  -framework Cocoa -framework WebKit -framework Network \
  -o "$output"
