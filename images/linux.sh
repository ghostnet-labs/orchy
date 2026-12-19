#!/bin/bash
# Runs inside the Debian guest as admin: the toolchains Linux rooms work with,
# the Claude Agent SDK, and the boot service. See images/build.sh.
set -euo pipefail
NODE=v26.15.1 GO=1.27.5 SDK=0.3.352
step() { printf '\n== %s (%s)\n' "$1" "$(date +%T)"; }

step "Debian packages"
sudo apt-get update -qq
sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq git curl xz-utils ca-certificates build-essential \
  python3 python3-venv python3-pytest ripgrep jq shellcheck sqlite3 \
  xvfb openbox xdotool ffmpeg fonts-liberation fonts-noto-color-emoji >/dev/null

step "Chrome, for rooms that use websites"
sudo curl -sf https://dl.google.com/linux/linux_signing_key.pub -o /usr/share/keyrings/google.asc
echo "deb [arch=arm64 signed-by=/usr/share/keyrings/google.asc] https://dl.google.com/linux/chrome/deb/ stable main" | sudo tee /etc/apt/sources.list.d/google-chrome.list >/dev/null
sudo apt-get update -qq
sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq google-chrome-stable >/dev/null
# It keeps sign-ins, which are cookies, but never a password or a card: an agent
# uses the same browser.
sudo install -d /etc/opt/chrome/policies/managed
sudo tee /etc/opt/chrome/policies/managed/orchy.json >/dev/null <<'J'
{ "PasswordManagerEnabled": false, "AutofillCreditCardEnabled": false, "AutofillAddressEnabled": false,
  "BrowserSignin": 0, "SyncDisabled": true, "MetricsReportingEnabled": false, "DefaultBrowserSettingEnabled": false,
  "DefaultSearchProviderEnabled": false, "NewTabPageLocation": "about:blank", "PromotionsEnabled": false,
  "DefaultNotificationsSetting": 2, "DefaultGeolocationSetting": 2, "DownloadRestrictions": 3, "GenAiDefaultSettings": 2 }
J

step "Node $NODE"
tmp=$(mktemp -d); cd "$tmp"
curl -sfO "https://nodejs.org/dist/$NODE/node-$NODE-linux-arm64.tar.xz"
curl -sf "https://nodejs.org/dist/$NODE/SHASUMS256.txt" | grep " node-$NODE-linux-arm64.tar.xz\$" | sha256sum -c -
sudo tar -xJf "node-$NODE-linux-arm64.tar.xz" -C /usr/local --strip-components=1 --exclude='*.md' --exclude=LICENSE

step "Go $GO"
curl -sfLO "https://go.dev/dl/go$GO.linux-arm64.tar.gz"
want=$(curl -sf 'https://go.dev/dl/?mode=json&include=all' | jq -r --arg f "go$GO.linux-arm64.tar.gz" '.[].files[] | select(.filename == $f) | .sha256')
echo "$want  go$GO.linux-arm64.tar.gz" | sha256sum -c -
sudo tar -xzf "go$GO.linux-arm64.tar.gz" -C /usr/local
sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/
cd /; rm -rf "$tmp"

step "Agent SDK $SDK"
mkdir -p ~/orchy-runner; cd ~/orchy-runner
[ -f package.json ] || npm init -y >/dev/null
npm install --no-fund --no-audit --silent "@anthropic-ai/claude-agent-sdk@$SDK"

step "Boot service"
sudo install -D -m 755 /tmp/orchy-boot.sh /opt/orchy/boot
sudo tee /etc/systemd/system/orchy-runner.service >/dev/null <<'U'
[Unit]
Description=orchy's runner, fetched from orchyd
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0
[Service]
User=admin
ExecStart=/opt/orchy/boot
Restart=always
RestartSec=1
[Install]
WantedBy=multi-user.target
U
sudo systemctl enable -q orchy-runner

step "Check"
node --version; go version; git --version; python3 -m pytest --version; rg --version | head -1; google-chrome-stable --version
node -e 'import("@anthropic-ai/claude-agent-sdk").then(m => console.log("sdk", typeof m.query))'
df -h / | tail -1
echo orchy-image-ok
