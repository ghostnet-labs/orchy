#!/bin/bash
# Has macOS run the two jobs beside this on the Mac of orchy's owner, from copies in ~/.local/share/orchy-jobs.
# So a push to main can't change them: run this again after changing one, in the clone they are to work with.
set -euo pipefail
cd "$(dirname "$0")"
clone=$(git rev-parse --show-toplevel) to=$HOME/.local/share/orchy-jobs
[ -z "$(git status --porcelain -- .)" ] || { echo "Commit the changes in scripts/jobs first."; exit 1; }
for job in com.ghostnet.orchy-fix-checks com.ghostnet.orchy-nightly; do
  if launchctl print "gui/$UID/$job" 2>/dev/null | grep -q '^	state = running'; then echo "$job is at work. Run this again later."; exit 1; fi
done
mkdir -p "$to"
install -m 444 ./*.py ./*.md "$to"
for job in com.ghostnet.orchy-fix-checks com.ghostnet.orchy-nightly; do
  launchctl bootout "gui/$UID/$job" 2>/dev/null || true
  sed "s|CLONE|$clone|; s|HOME|$HOME|" $job.plist > "$HOME/Library/LaunchAgents/$job.plist"
  for _ in {1..20}; do launchctl bootstrap "gui/$UID" "$HOME/Library/LaunchAgents/$job.plist" 2>/dev/null && break; sleep 0.25; done
  launchctl print "gui/$UID/$job" >/dev/null && echo "$job is installed"
done
