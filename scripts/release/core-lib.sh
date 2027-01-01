# Shared by the scripts that build and check kiko-core; source it, do not run.

# rust_target <os> <arch> prints the Rust target of a platform.
rust_target() {
  case "$2" in
    amd64) cpu=x86_64 ;;
    arm64) cpu=aarch64 ;;
    *) echo "unsupported arch: $2" >&2; return 1 ;;
  esac
  case "$1" in
    darwin) echo "$cpu-apple-darwin" ;;
    linux) echo "$cpu-unknown-linux-musl" ;;
    windows) echo "$cpu-pc-windows-msvc" ;;
    *) echo "unsupported os: $1" >&2; return 1 ;;
  esac
}

# Sets CARGO and RUSTC. Another Rust installation (Homebrew's) may come first
# in PATH and lacks the cross targets, so rustup's toolchain is preferred; it
# follows RUSTUP_TOOLCHAIN.
use_rustup() {
  CARGO=cargo
  command -v rustup > /dev/null 2>&1 || return 0
  CARGO=$(rustup which cargo)
  RUSTC=$(rustup which rustc)
  if command -v cygpath > /dev/null 2>&1; then
    CARGO=$(cygpath -u "$CARGO")
    RUSTC=$(cygpath -m "$RUSTC")
  fi
  export RUSTC
  PATH=$(dirname -- "$CARGO"):$PATH
}

# check_binary <os> <arch> <file> checks the file's format and processor,
# so that it also works for a program this machine cannot run.
check_binary() {
  bytes() { od -An -tx1 -j "$2" -N "$3" "$1" | tr -d ' \n'; }
  case "$1" in
    darwin)
      case "$2" in amd64) want=cffaedfe07000001 ;; *) want=cffaedfe0c000001 ;; esac
      got=$(bytes "$3" 0 8)
      ;;
    linux)
      case "$2" in amd64) want=7f454c463e00 ;; *) want=7f454c46b700 ;; esac
      got=$(bytes "$3" 0 4)$(bytes "$3" 18 2)
      ;;
    windows)
      case "$2" in amd64) want=4d5a504500006486 ;; *) want=4d5a5045000064aa ;; esac
      # The little-endian offset of the PE header is at 0x3c.
      le=$(bytes "$3" 60 4)
      offset=$((0x$(echo "$le" | sed 's/\(..\)\(..\)\(..\)\(..\)/\4\3\2\1/')))
      got=$(bytes "$3" 0 2)$(bytes "$3" "$offset" 6)
      ;;
  esac
  [ "$got" = "$want" ] || { echo "$3 is not a $1/$2 program" >&2; return 1; }
}

# can_run <os> <arch> tells whether this machine runs that platform's programs.
can_run() {
  case "$(uname -s)" in
    Darwin) host_os=darwin ;;
    Linux) host_os=linux ;;
    MINGW* | MSYS* | CYGWIN*) host_os=windows ;;
    *) return 1 ;;
  esac
  [ "$1" = "$host_os" ] || return 1
  case "$(uname -m)" in
    x86_64 | amd64) [ "$2" = amd64 ] ;;
    arm64 | aarch64)
      [ "$2" = arm64 ] || { [ "$1" = darwin ] && arch -x86_64 /usr/bin/true 2> /dev/null; }
      ;;
    *) return 1 ;;
  esac
}
