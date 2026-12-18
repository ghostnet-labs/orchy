#!/bin/bash
# Builds a golden image for rooms' VMs. Usage: images/build.sh linux|macos
#
#   linux  from Cirrus's Debian image, as the VM orchy-linux
#   macos  adds the boot service to orchy-macos-golden, which the spike 4 recipe
#          (design/spikes/04-supernova-image/) provisions
#
# Building uses Tart's normal network, since it downloads tools. A room's VM is
# a clone that reaches nothing but orchyd.
set -euo pipefail
cd -- "$(dirname -- "$0")"

wait_for() { for _ in $(seq 120); do "$@" >/dev/null 2>&1 && return; sleep 1; done; echo "timed out: $*" >&2; exit 1; }
off() { for _ in $(seq 120); do [[ $(tart get "$1" --format json | jq -r .Running) == true ]] || return 0; sleep 1; done; echo "$1 didn't shut down" >&2; exit 1; }

case "${1:-}" in
linux)
  vm=orchy-linux new=orchy-linux-new
  tart delete "$new" 2>/dev/null || true
  tart clone ghcr.io/cirruslabs/debian:latest "$new"
  tart set "$new" --memory 4096 --cpu 4
  tart run --no-graphics "$new" >/dev/null 2>&1 &
  wait_for tart exec "$new" true
  wait_for tart exec "$new" curl -sf https://deb.debian.org/
  tart exec -i "$new" sh -c 'cat >/tmp/orchy-boot.sh' <boot.sh
  tart exec -i "$new" sh -c 'cat >/tmp/provision.sh' <linux.sh
  tart exec "$new" bash /tmp/provision.sh </dev/null | tee /dev/stderr | tail -1 | grep -qx orchy-image-ok
  # Shut down from inside: `tart stop` can lose the last writes (spike 4).
  tart exec "$new" sh -c 'sync; sudo shutdown -h now' || true
  off "$new"
  tart delete "$vm" 2>/dev/null || true
  tart rename "$new" "$vm"
  ;;
macos)
  vm=orchy-macos-golden key=$HOME/.local/state/orchy-spike4/id_ed25519
  tart run --no-graphics "$vm" >/dev/null 2>&1 &
  wait_for tart ip "$vm"
  in_vm() { ssh -i "$key" -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "admin@$(tart ip "$vm")" "$@"; }
  wait_for in_vm true
  in_vm 'cat >/tmp/orchy-boot.sh' <boot.sh
  in_vm 'cat >/tmp/provision.sh && bash /tmp/provision.sh </dev/null' <macos.sh | tee /dev/stderr | tail -1 | grep -qx orchy-image-ok
  in_vm 'sync; sudo shutdown -h now' || true
  off "$vm"
  ;;
*) sed -n '2,11p' "$0"; exit 2 ;;
esac
echo "built $vm"
