#!/bin/sh
# Puts the kiko-core of one platform, and the files that ship beside it, into
# a directory:
#   kiko-core[.exe]
#   licenses/         Rust core only
#   WinDivert64.sys   Rust core on windows/amd64 only
#   scripts/release/core.sh <darwin|linux|windows> <amd64|arm64> <directory>
# Environment variables:
#   KIKO_CORE_KIND     rust (default) or go (the core/ submodule)
#   KIKO_CORE_BINARY   a core built earlier, copied instead of building. A Rust
#                      core needs the files above beside it, as this script
#                      leaves them
# plus those of build-core.sh, and KIKO_CORE_VERSION for either core.
set -eu

goos=${1:?os: darwin, linux or windows}
goarch=${2:?arch: amd64 or arm64}
out=${3:?output directory}

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
. "$root/scripts/release/core-lib.sh"
kind=${KIKO_CORE_KIND:-rust}
case "$kind" in rust | go) ;; *) echo "unsupported KIKO_CORE_KIND: $kind" >&2; exit 1 ;; esac
rust_target "$goos" "$goarch" > /dev/null
exe=
[ "$goos" = windows ] && exe=.exe
mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
core=$out/kiko-core$exe

if [ -n "${KIKO_CORE_BINARY:-}" ]; then
  [ -f "$KIKO_CORE_BINARY" ] || { echo "KIKO_CORE_BINARY not found: $KIKO_CORE_BINARY" >&2; exit 1; }
  check_binary "$goos" "$goarch" "$KIKO_CORE_BINARY"
  from=$(CDPATH= cd -- "$(dirname -- "$KIKO_CORE_BINARY")" && pwd)
  if [ "$kind" = rust ]; then
    [ -s "$from/licenses/THIRD-PARTY-LICENSES.txt" ] ||
      { echo "no license notices beside $KIKO_CORE_BINARY (licenses/): give a core built by core.sh, or KIKO_CORE_KIND=go" >&2; exit 1; }
    [ "$goos/$goarch" != windows/amd64 ] || [ -f "$from/WinDivert64.sys" ] ||
      { echo "no WinDivert64.sys beside $KIKO_CORE_BINARY" >&2; exit 1; }
    if can_run "$goos" "$goarch"; then
      # Run a copy: the given file may not be executable (a CI artifact).
      tmp=$(mktemp -d)
      cp "$KIKO_CORE_BINARY" "$tmp/kiko-core$exe"
      chmod +x "$tmp/kiko-core$exe"
      first=$("$tmp/kiko-core$exe" version | sed -n 1p | tr -d '\r') || first=
      rm -rf "$tmp"
      case "$first" in "kiko version "?*) ;; *) echo "$KIKO_CORE_BINARY is not the Rust core: \"$first\" (KIKO_CORE_KIND=go for the Go core)" >&2; exit 1 ;; esac
    fi
  fi
  [ "$KIKO_CORE_BINARY" -ef "$core" ] || cp "$KIKO_CORE_BINARY" "$core"
  chmod +x "$core"
  if [ "$from" != "$out" ]; then
    rm -rf "$out/licenses" "$out/WinDivert64.sys"
    [ ! -d "$from/licenses" ] || cp -R "$from/licenses" "$out/licenses"
    [ ! -f "$from/WinDivert64.sys" ] || cp "$from/WinDivert64.sys" "$out/"
  fi
  echo "==> kiko-core from $KIKO_CORE_BINARY ($goos/$goarch)"
  exit 0
fi

rm -rf "$out/licenses" "$out/WinDivert64.sys"

if [ "$kind" = go ]; then
  src="$root/core"
  # The Go core's version comes from its git history, or from KIKO_CORE_VERSION
  # for a copy of the tree without it. A build never carries "unknown".
  version=${KIKO_CORE_VERSION:-$(cd "$src" && CGO_ENABLED=0 GOOS= GOARCH= go run ./cmd/internal/read_tag)}
  case "$version" in
    "" | unknown) echo "cannot read the core version: check out core/ with its history and tags, or set KIKO_CORE_VERSION" >&2; exit 1 ;;
  esac
  # macOS features such as processes and the keychain need cgo; other
  # platforms build statically.
  cgo=0
  [ "$goos" = darwin ] && cgo=1
  echo "==> kiko-core $version ($goos/$goarch, Go)"
  (cd "$src" && CGO_ENABLED=$cgo GOOS=$goos GOARCH=$goarch go build -trimpath \
    -tags "$(cat release/DEFAULT_BUILD_TAGS_OTHERS)" \
    -ldflags "-X github.com/sagernet/sing-box/constant.Version=$version $(cat release/LDFLAGS) -s -w -buildid=" \
    -o "$core" ./cmd/sing-box)
  if can_run "$goos" "$goarch"; then
    built=$("$core" version | sed -n '1s/^[^ ]* version //p' | tr -d '\r')
    [ "$built" = "$version" ] || { echo "kiko-core version mismatch: want $version, got ${built:-unknown}" >&2; exit 1; }
  fi
  exit 0
fi

src=${KIKO_CORE_RS:-$root/core-rs}
echo "==> kiko-core ($goos/$goarch, Rust)"
"$root/scripts/release/build-core.sh" "$goos" "$goarch" "$core"
mkdir "$out/licenses"
"$root/scripts/release/core-licenses.sh" "$goos" "$goarch" "$out/licenses/THIRD-PARTY-LICENSES.txt"

[ "$goos" = windows ] || exit 0
cp "$src/protocols/tun/wintun/LICENSE.txt" "$out/licenses/Wintun-LICENSE.txt"
# WinDivert's signed driver must lie beside kiko-core.exe. There is none for
# ARM64.
[ "$goarch" = amd64 ] || exit 0
assets="$root/core/common/windivert/assets"
sum=$(sha256sum "$assets/WinDivert64.sys" | awk '{ print $1 }')
sum=${sum#\\}
[ "$sum" = 8da085332782708d8767bcace5327a6ec7283c17cfb85e40b03cd2323a90ddc2 ] ||
  { echo "unexpected SHA-256 of WinDivert64.sys: $sum" >&2; exit 1; }
cp "$assets/WinDivert64.sys" "$out/"
cp "$assets/LICENSE.txt" "$out/licenses/WinDivert-LICENSE.txt"
