#!/bin/bash
# Puts orchy on this Mac, then opens its setup in the browser, where the rest is
# done one step at a time.
#
#   On a Mac that has nothing yet: open this file on GitHub in a browser, choose
#   "Download raw file", and run
#
#     bash ~/Downloads/bootstrap.sh
#
#   From a checkout of the repository: ./bootstrap.sh
#
# Run it again whenever it was interrupted; it goes on from where things are. It
# installs into your home folder only, and never asks for your Mac password.
# Another Mac that already has orchy? Its Settings has a shorter command.
set -euo pipefail

REPO=${ORCHY_REPO:-ghostnet-labs/orchy}
BIN=$HOME/.local/bin
GH_VERSION=2.108.0
GH_SUM=1d64e18a3b08c9c22109179b4c7e71efee59851afdcf36a67f0dbedbb77dc509

say() { printf '%s\n' "$*"; }
die() { printf 'bootstrap: %s\n' "$*" >&2; exit 1; }

case "${1:-}" in
  "") ;;
  -h | --help) sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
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

# fetch gets the newest release. Without one's own sign-in GitHub shows only
# public repositories, so a private one needs it.
fetch() {
  local url=https://github.com/$REPO/releases/latest/download/orchy.tar.gz
  if curl -fsSL -o "$tmp/orchy.tar.gz" "$url" 2>/dev/null; then
    say "Got orchy from github.com/$REPO"
  else
    github
    say "Getting orchy from github.com/$REPO"
    gh release download --repo "$REPO" --pattern orchy.tar.gz --dir "$tmp" ||
      die "GitHub doesn't give this account orchy. Ask whoever invited you for access to github.com/$REPO"
  fi
  tar -xzf "$tmp/orchy.tar.gz" -C "$tmp/orchy"
}

# github makes sure of GitHub's command and a sign-in, on GitHub's own page.
github() {
  export PATH="$BIN:/opt/homebrew/bin:$PATH"
  if ! command -v gh >/dev/null; then
    say "Getting GitHub's command"
    local zip=gh_${GH_VERSION}_macOS_arm64
    curl -fsSL -o "$tmp/gh.zip" "https://github.com/cli/cli/releases/download/v$GH_VERSION/$zip.zip"
    printf '%s  %s\n' "$GH_SUM" "$tmp/gh.zip" | shasum -a 256 -c - >/dev/null || die "GitHub's command didn't arrive as it should; try again"
    unzip -q "$tmp/gh.zip" -d "$tmp"
    mkdir -p "$BIN"
    install -m 755 "$tmp/$zip/bin/gh" "$BIN/gh"
  fi
  if ! gh auth status --hostname github.com >/dev/null 2>&1; then
    say "Sign in to GitHub: your browser opens, and you type the code shown here."
    gh auth login --hostname github.com --git-protocol https --web --scopes workflow
    gh auth setup-git
  fi
}

main
