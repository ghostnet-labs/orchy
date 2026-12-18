#!/bin/sh
# Runs at every boot inside a room's VM: fetch orchy's runner from orchyd, the
# only address the VM can reach, and run it. The service restarts this until
# orchyd answers, and after the runner ends. Changing the runner therefore
# never means rebuilding an image.
cd "$HOME/orchy-runner" || exit 1
curl -sf --max-time 10 http://10.77.0.1/runner.mjs -o runner.mjs || exit 1
exec node runner.mjs
