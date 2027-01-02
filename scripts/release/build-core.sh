#!/bin/sh
# Builds the Rust kiko-core of one platform and puts it at <output>.
#   scripts/release/build-core.sh <darwin|linux|windows> <amd64|arm64> <output>
# Environment variables:
#   KIKO_CORE_RS        source of the core, default <repository>/core-rs
#   KIKO_CORE_VERSION   version to report, default <Cargo.toml version>-<commit>
#   CARGO_TARGET_DIR    build directory, default <source>/target
#   RUSTUP_TOOLCHAIN    Rust toolchain (the release workflow pins it)
# Linux (static, musl) is built on Linux of the same processor and Windows on
# Windows (in Git Bash). The rustup target must be installed.
set -eu

goos=${1:?os: darwin, linux or windows}
goarch=${2:?arch: amd64 or arm64}
output=${3:?output file}

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
. "$root/scripts/release/core-lib.sh"
target=$(rust_target "$goos" "$goarch")
src=${KIKO_CORE_RS:-$root/core-rs}
[ -f "$src/Cargo.toml" ] || { echo "the Rust core's source is not at $src: set KIKO_CORE_RS, or KIKO_CORE_KIND=go for the Go core" >&2; exit 1; }

exe=
case "$goos" in
  darwin)
    [ "$(uname -s)" = Darwin ] || { echo "the macOS core is built on macOS" >&2; exit 1; }
    export MACOSX_DEPLOYMENT_TARGET=12.0
    ;;
  linux)
    can_run linux "$goarch" || { echo "the Linux $goarch core is built on Linux $goarch" >&2; exit 1; }
    # For the C code of some dependencies (musl-tools on Debian and Ubuntu).
    if command -v musl-gcc > /dev/null 2>&1; then
      export "CC_$(echo "$target" | tr - _)=musl-gcc"
    fi
    ;;
  windows)
    case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) ;; *) echo "the Windows core is built on Windows" >&2; exit 1 ;; esac
    exe=.exe
    # No dependency on the Visual C++ runtime.
    export "CARGO_TARGET_$(echo "$target" | tr 'a-z-' 'A-Z_')_RUSTFLAGS=-C target-feature=+crt-static"
    ;;
esac

use_rustup
mkdir -p "$(dirname -- "$output")"
output=$(CDPATH= cd -- "$(dirname -- "$output")" && pwd)/$(basename -- "$output")
target_dir=${CARGO_TARGET_DIR:-$src/target}
(cd "$src" && CARGO_TARGET_DIR="$target_dir" "$CARGO" build --release --locked -p kiko --target "$target")
case "$target_dir" in
  /* | ?:*) built=$target_dir ;;
  *) built=$src/$target_dir ;;
esac
cp "$built/$target/release/kiko$exe" "$output"
chmod +x "$output"
if [ "$goos" = darwin ]; then
  # Cargo strips with rustup's rust-objcopy, which may not find its libLLVM and
  # then only warns. Changing the file needs a new ad-hoc signature.
  strip "$output"
  codesign --force --sign - "$output"
fi

check_binary "$goos" "$goarch" "$output"
if [ "$goos" = darwin ]; then
  minos=$(otool -l "$output" | awk '$1 == "cmd" { cmd = $2 } (cmd == "LC_BUILD_VERSION" && $1 == "minos") || (cmd == "LC_VERSION_MIN_MACOSX" && $1 == "version") { print $2 }')
  [ "$minos" = 12.0 ] || { echo "$output needs macOS $minos, want 12.0" >&2; exit 1; }
  foreign=$(otool -L "$output" | sed 1d | awk '$1 !~ /^\/(usr\/lib|System)\// { print $1 }')
  [ -z "$foreign" ] || { echo "$output links outside the system: $foreign" >&2; exit 1; }
fi
if [ "$goos" = linux ] && command -v readelf > /dev/null 2>&1; then
  if readelf -l "$output" | grep -q INTERP; then
    echo "$output is not statically linked" >&2
    exit 1
  fi
fi
if can_run "$goos" "$goarch"; then
  first=$("$output" version | sed -n 1p | tr -d '\r')
  if [ -n "${KIKO_CORE_VERSION:-}" ]; then
    [ "$first" = "kiko version $KIKO_CORE_VERSION" ] || { echo "kiko-core reports \"$first\", want version $KIKO_CORE_VERSION" >&2; exit 1; }
  else
    case "$first" in "kiko version "?*) ;; *) echo "unexpected kiko-core version output: $first" >&2; exit 1 ;; esac
  fi
  echo "$first"
fi
