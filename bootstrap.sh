#!/bin/bash
# Puts orchy on this Mac, then opens its setup in the browser, where the rest is
# done one step at a time.
#
#   curl -fsSL https://raw.githubusercontent.com/ghostnet-labs/orchy/main/bootstrap.sh | bash
#
#   From a checkout of the repository: ./bootstrap.sh
#
# Run it again whenever it was interrupted; it goes on from where things are. It
# installs into your home folder only, and never asks for your Mac password.
# Another Mac that already has orchy? Its Settings has a shorter command.
set -euo pipefail

REPO=${ORCHY_REPO:-ghostnet-labs/orchy}

say() { printf '%s\n' "$*"; }
die() { printf 'bootstrap: %s\n' "$*" >&2; exit 1; }

case "${1:-}" in
  "") ;;
  -h | --help) sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) die "unknown option $1; see --help" ;;
esac

main() {
  [[ $(uname -s) == Darwin ]] || die "orchy runs on macOS"
  [[ $(uname -m) == arm64 ]] || die "orchy needs a Mac with Apple silicon"
  local macos
  macos=$(sw_vers -productVersion)
  ((${macos%%.*} >= 14)) || die "orchy needs macOS 14 or later, and this is $macos"
  ((${macos%%.*} >= 26)) || say "Rooms that work on code need macOS 26 or later, and this is $macos. The rest works."

  # git, which macOS gets with Apple's Command Line Tools.
  if ! xcode-select -p >/dev/null 2>&1; then
    say "orchy needs Apple's Command Line Tools. Choose Install in the window that opens; it takes a few minutes."
    xcode-select --install >/dev/null 2>&1 || true
    until xcode-select -p >/dev/null 2>&1; do sleep 5; done
    say "  Installed."
  fi

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  mkdir -p "$tmp/orchy"
  if [[ -n ${ORCHY_BUILD:-} ]]; then # a build to try, instead of the released one
    tar -xzf "$ORCHY_BUILD" -C "$tmp/orchy"
  else
    fetch
  fi
  "$tmp/orchy/orchy" place "$tmp/orchy"
}

# fetch gets the newest release.
fetch() {
  say "Getting orchy from github.com/$REPO"
  curl -fsSL -o "$tmp/orchy.tar.gz" "https://github.com/$REPO/releases/latest/download/orchy.tar.gz" ||
    die "orchy can't be downloaded; check the connection and run this again"
  tar -xzf "$tmp/orchy.tar.gz" -C "$tmp/orchy"
}

main
