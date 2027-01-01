#!/bin/sh
# Writes the license notices of the Rust kiko-core of one platform: the crates
# linked into it, their license files and the core's own notes.
#   scripts/release/core-licenses.sh <darwin|linux|windows> <amd64|arm64> <output>
# Reads KIKO_CORE_RS and RUSTUP_TOOLCHAIN like build-core.sh. Needs jq. The
# source must be a git checkout: the notices name its commit. The Linux core
# links musl, whose notice is read from the system (musl-tools on Debian and
# Ubuntu), or from the file MUSL_COPYRIGHT names.
set -eu

goos=${1:?os: darwin, linux or windows}
goarch=${2:?arch: amd64 or arm64}
output=${3:?output file}

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
. "$root/scripts/release/core-lib.sh"
target=$(rust_target "$goos" "$goarch")
src=${KIKO_CORE_RS:-$root/core-rs}
use_rustup

# Where the source of this very binary is. A copy of the sources inside another
# repository would name that repository's commit.
revision=
if [ "$(git -C "$src" rev-parse --show-cdup 2> /dev/null || echo none)" = "" ]; then
  revision=$(git -C "$src" rev-parse HEAD)
fi
[ -n "$revision" ] || { echo "$src is not a git checkout: the license notices need its commit" >&2; exit 1; }
musl=${MUSL_COPYRIGHT:-/usr/share/doc/musl/copyright}
[ "$goos" != linux ] || [ -s "$musl" ] || { echo "musl's copyright notice not found at $musl: install musl-tools or set MUSL_COPYRIGHT" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

(cd "$src" && "$CARGO" metadata --format-version 1 --locked --filter-platform "$target") > "$tmp/metadata.json"
# The packages reached from the kiko program through normal dependencies:
# name and version, license, "own" for the core's crates, directory.
jq -r '
  (.resolve.nodes | map({(.id): [.deps[] | select(any(.dep_kinds[]; .kind == null)) | .pkg]}) | add) as $deps
  | (.packages[] | select(.name == "kiko" and .source == null) | .id) as $kiko
  | ({seen: {}, todo: [$kiko]}
     | until(.todo == [];
         .todo[0] as $id | .todo |= .[1:]
         | if .seen[$id] then . else .seen[$id] = true | .todo += $deps[$id] end)
     | .seen) as $linked
  | .packages | map(select($linked[.id])) | sort_by(.name, .version)[]
  | (.manifest_path | gsub("\\\\"; "/") | sub("/Cargo.toml$"; "")) as $dir
  | [.name + " " + .version, (.license // "see its license file"),
     (if .source == null and ($dir | test("/third/") | not) then "own" else "other" end), $dir]
  | @tsv' "$tmp/metadata.json" | tr -d '\r' > "$tmp/packages"

mkdir "$tmp/texts"
tab=$(printf '\t')
: > "$tmp/list"
while IFS=$tab read -r name license kind dir; do
  found=
  # At any depth: bundled sources and tables carry their own. Not those of
  # tests, which are not linked, and not source files named like a license.
  find "$dir" -type d \( -name tests -o -name test -o -name testdata -o -name fuzz -o -name target \) -prune -o \
    -type f \( -iname '*license*' -o -iname '*licence*' -o -iname '*copying*' -o -iname '*copyright*' -o -iname '*notice*' \) \
    ! -name '*.rs' ! -name '*.c' ! -name '*.h' ! -name '*.cc' ! -name '*.cpp' ! -name '*.go' ! -name '*.py' \
    ! -name '*.sh' ! -name '*.pl' ! -name '*.js' ! -name '*.json' ! -name '*.toml' ! -name '*.yml' -print |
    LC_ALL=C sort > "$tmp/files"
  while IFS= read -r file; do
    tr -d '\r' < "$file" > "$tmp/text"
    id=$(cksum < "$tmp/text" | tr ' ' -)
    cp "$tmp/text" "$tmp/texts/$id"
    printf '  %s: %s\n' "$name" "${file#"$dir"/}" >> "$tmp/texts/$id.users"
    found=1
  done < "$tmp/files"
  [ "$kind" = other ] || continue
  printf '%s  (%s)%s\n' "$name" "$license" "${found:+ *}" >> "$tmp/list"
done < "$tmp/packages"
[ -s "$tmp/list" ] || { echo "no dependencies found for $target" >&2; exit 1; }

{
  echo "Third-party software in kiko-core ($target)"
  echo
  echo "kiko-core is licensed under GPL-3.0-or-later. The source of this program:"
  echo "  https://github.com/getkiko/kiko-core-rs  commit $revision"
  echo
  echo "It contains the following"
  echo "Rust crates (source: https://crates.io). The license files of the ones"
  echo "marked * follow; the others ship no license file and are used under the"
  echo "license named here."
  echo
  cat "$tmp/list"
  for users in "$tmp"/texts/*.users; do
    echo
    echo "------------------------------------------------------------------------"
    cat "$users"
    echo "------------------------------------------------------------------------"
    cat "${users%.users}"
  done
  if [ "$goos" = linux ]; then
    echo
    echo "------------------------------------------------------------------------"
    echo "musl, the C library linked into kiko-core (MIT)"
    echo "------------------------------------------------------------------------"
    cat "$musl"
  fi
  echo
  echo "------------------------------------------------------------------------"
  echo "kiko-core's own notes on third-party code"
  echo "------------------------------------------------------------------------"
  cat "$src/docs/第三方许可.md"
  echo
  echo "------------------------------------------------------------------------"
  echo "kiko-core's license"
  echo "------------------------------------------------------------------------"
  cat "$src/LICENSE"
  [ ! -f "$src/COPYING" ] || cat "$src/COPYING"
} > "$output"
