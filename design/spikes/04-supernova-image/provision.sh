#!/bin/bash
# Spike 4: runs inside the macOS guest as admin (copied in by host.sh provision).
# Turns Cirrus's vanilla macOS image into orchy's supernova golden image:
# Command Line Tools, Homebrew, supernova's test tools, Node and the Agent SDK.
set -euo pipefail
export NONINTERACTIVE=1 HOMEBREW_NO_ENV_HINTS=1 HOMEBREW_NO_ANALYTICS=1

sudo -n true || { echo "passwordless sudo is missing for $(whoami)" >&2; exit 1; }
step() { printf '\n== %s (%s)\n' "$1" "$(date +%T)"; }

step "Command Line Tools"
if ! xcode-select -p >/dev/null 2>&1; then
  # The same trick Homebrew's installer uses: make softwareupdate list the CLT.
  flag=/tmp/.com.apple.dt.CommandLineTools.installondemand.in-progress
  sudo touch "$flag"
  label=$(softwareupdate -l 2>/dev/null | sed -n 's/^\* Label: \(Command Line Tools.*\)$/\1/p' | sort -V | tail -1)
  [[ -n "$label" ]] || { echo "softwareupdate lists no Command Line Tools" >&2; exit 1; }
  sudo softwareupdate -i "$label"
  sudo rm -f "$flag"
fi
# The macOS 27 SDK makes SwiftUI's @State a macro whose compiler plugin ships only
# with Xcode, so SwiftUI code doesn't build with the Command Line Tools alone.
# Default to the 26.5 SDK they also install, the one supernova's Mac builds with.
sdks=/Library/Developer/CommandLineTools/SDKs
[[ -d $sdks/MacOSX26.5.sdk ]] || { echo "no 26.5 SDK in $(ls $sdks)" >&2; exit 1; }
sudo ln -sfn MacOSX26.5.sdk "$sdks/MacOSX.sdk"
# xcrun picks the highest version in that folder whatever the link says.
sudo mkdir -p "$sdks-unused"
for sdk in "$sdks"/MacOSX27*.sdk; do [[ ! -e $sdk && ! -L $sdk ]] || sudo mv "$sdk" "$sdks-unused/"; done
xcode-select -p; swift --version | head -1; xcrun --sdk macosx --show-sdk-version

step "Homebrew"
[[ -x /opt/homebrew/bin/brew ]] || /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
eval "$(/opt/homebrew/bin/brew shellenv)"
grep -q 'brew shellenv' ~/.zprofile 2>/dev/null || echo 'eval "$(/opt/homebrew/bin/brew shellenv)"' >>~/.zprofile

step "supernova test tools"
# The same set supernova's macOS CI installs (.github/workflows/ci.yml, test-macos).
# Python too: the Command Line Tools bring 3.9, and supernova's tests need 3.11+.
brew install git node yq fzf atuin gitleaks tmux python@3.14
python3.14 -m venv --clear ~/.venv/supernova-tests
~/.venv/supernova-tests/bin/pip install --quiet rich==14.3.3 textual==8.0.1 ruff==0.16.10
# The linters at the versions supernova's CI pins (RUFF_VERSION and
# SHELLCHECK_VERSION), so an agent sees lint errors before it pushes.
curl -sSfL https://github.com/koalaman/shellcheck/releases/download/v0.11.0/shellcheck-v0.11.0.darwin.aarch64.tar.xz |
  tar -xJ -C ~/.venv/supernova-tests/bin --strip-components=1 shellcheck-v0.11.0/shellcheck
~/.venv/supernova-tests/bin/ruff --version
~/.venv/supernova-tests/bin/shellcheck --version | grep '^version:'

step "Agent SDK"
mkdir -p ~/orchy-runner
cd ~/orchy-runner
[[ -f package.json ]] || npm init -y >/dev/null
npm install --no-fund --no-audit @anthropic-ai/claude-agent-sdk@0.3.352

step "Settings"
grep -q CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC ~/.zprofile ||
  echo 'export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1' >>~/.zprofile
# host.sh mounts the worktree here. A real mount, not a link to /Volumes/My Shared
# Files: a link gives every file two paths, and supernova's tests compare paths.
rm -f ~/work 2>/dev/null || true; mkdir -p ~/work

step "Versions"
sw_vers -productVersion; git --version; node --version
~/.venv/supernova-tests/bin/python --version
du -sh ~/orchy-runner/node_modules /opt/homebrew 2>/dev/null
df -h / | tail -1
