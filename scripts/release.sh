#!/bin/bash
# Builds orchy and makes it the newest release on GitHub, where bootstrap.sh and
# `orchy --install` get it. Usage: scripts/release.sh
#
# Releases are named by date. It builds what is on GitHub, not what is only here.
set -euo pipefail
cd -- "$(dirname -- "$0")/.."

[[ -z $(git status --porcelain) ]] || { echo "commit or undo your changes first" >&2; exit 1; }
git fetch --quiet origin main
[[ $(git rev-parse HEAD) == $(git rev-parse origin/main) ]] || { echo "push first: a release is made from main on GitHub" >&2; exit 1; }

tag=v$(date +%Y.%m.%d)
n=1
while gh release view "$tag" >/dev/null 2>&1; do n=$((n + 1)); tag=v$(date +%Y.%m.%d).$n; done
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd web && npm ci --silent && npm run build >/dev/null && npm test)
go run ./cmd/orchy pack "$tmp/orchy.tar.gz"
gh release create "$tag" "$tmp/orchy.tar.gz" --target "$(git rev-parse HEAD)" --title "$tag" --notes "$(git log -1 --format='Built from %h: %s')"
