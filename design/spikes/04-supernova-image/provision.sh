#!/bin/bash
# Spike 4: runs inside the macOS guest as admin (piped in by host.sh provision).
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
xcode-select -p; swift --version | head -1

step "Homebrew"
[[ -x /opt/homebrew/bin/brew ]] || /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
eval "$(/opt/homebrew/bin/brew shellenv)"
grep -q 'brew shellenv' ~/.zprofile 2>/dev/null || echo 'eval "$(/opt/homebrew/bin/brew shellenv)"' >>~/.zprofile

step "supernova test tools"
# The same set supernova's macOS CI installs (.github/workflows/ci.yml, test-macos).
brew install git node yq fzf atuin gitleaks tmux
python3 -m venv ~/.venv/supernova-tests
~/.venv/supernova-tests/bin/pip install --quiet rich==14.3.3 textual==8.0.1

step "Agent SDK"
mkdir -p ~/orchy-runner
cd ~/orchy-runner
[[ -f package.json ]] || npm init -y >/dev/null
npm install --no-fund --no-audit @anthropic-ai/claude-agent-sdk@0.3.352

step "Settings"
grep -q CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC ~/.zprofile ||
  echo 'export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1' >>~/.zprofile
# macOS guests mount Tart's shares by themselves; give the worktree a fixed path.
ln -sfn "/Volumes/My Shared Files/work" ~/work

step "Versions"
sw_vers -productVersion; git --version; node --version
~/.venv/supernova-tests/bin/python --version
du -sh ~/orchy-runner/node_modules /opt/homebrew 2>/dev/null
df -h / | tail -1
