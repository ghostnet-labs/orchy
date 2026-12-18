#!/bin/bash
# Runs inside orchy-macos-golden as admin: the boot service, as a launchd
# daemon running as admin, so it starts with nobody logged in.
set -euo pipefail
sudo install -d /opt/orchy
sudo install -m 755 /tmp/orchy-boot.sh /opt/orchy/boot
sudo tee /Library/LaunchDaemons/dev.orchy.runner.plist >/dev/null <<'P'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>dev.orchy.runner</string>
  <key>ProgramArguments</key><array><string>/opt/orchy/boot</string></array>
  <key>UserName</key><string>admin</string>
  <key>EnvironmentVariables</key><dict>
    <key>HOME</key><string>/Users/admin</string>
    <key>PATH</key><string>/Users/admin/.venv/supernova-tests/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>1</integer>
</dict></plist>
P
sudo chown root:wheel /Library/LaunchDaemons/dev.orchy.runner.plist
plutil -lint /Library/LaunchDaemons/dev.orchy.runner.plist
test -d ~/orchy-runner/node_modules/@anthropic-ai/claude-agent-sdk
rmdir ~/work 2>/dev/null || true # spike 4 mounted the Mac's folder here; rooms share none
echo orchy-image-ok
