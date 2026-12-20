#!/bin/bash
# Builds a golden image for rooms' VMs. Usage: images/build.sh linux|macos
#
#   linux  from Cirrus's Debian image, as the VM orchy-linux
#   macos  from Cirrus's macOS image, as the VM orchy-macos-golden
#
# Building uses Tart's normal network, since it downloads tools. A room's VM is
# a clone that reaches nothing but orchyd.
set -euo pipefail
cd -- "$(dirname -- "$0")"

wait_for() { for _ in $(seq 120); do "$@" >/dev/null 2>&1 && return; sleep 1; done; echo "timed out: $*" >&2; exit 1; }
off() { for _ in $(seq 120); do [[ $(tart get "$1" --format json | jq -r .Running) == true ]] || return 0; sleep 1; done; echo "$1 didn't shut down" >&2; exit 1; }

case "${1:-}" in
linux)
  vm=${ORCHY_LINUX_IMAGE:-orchy-linux} new=$vm-new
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
  # The vanilla image has no guest agent, so this goes in over SSH, with a key put
  # there with the image's own well-known password.
  vm=${ORCHY_MACOS_IMAGE:-orchy-macos-golden} new=$vm-new tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  echo "== macOS image, 35 GB the first time ($(date +%T))"
  tart delete "$new" 2>/dev/null || true
  # Fewer connections than this have stalled (spike 4).
  tart clone --concurrency 16 ghcr.io/cirruslabs/macos-golden-gate-vanilla:27.0 "$new"
  tart set "$new" --memory 6144 --cpu 4
  tart run --no-graphics "$new" >/dev/null 2>&1 &
  ssh-keygen -q -t ed25519 -N '' -C orchy-image -f "$tmp/key"
  printf '#!/bin/sh\necho admin\n' >"$tmp/password" && chmod 700 "$tmp/password"
  opts=(-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5)
  in_vm() { ssh -i "$tmp/key" -o IdentitiesOnly=yes -o BatchMode=yes "${opts[@]}" "admin@$(tart ip "$new")" "$@"; }
  let_in() {
    SSH_ASKPASS="$tmp/password" SSH_ASKPASS_REQUIRE=force ssh -o PubkeyAuthentication=no "${opts[@]}" "admin@$(tart ip "$new")" \
      'umask 077; mkdir -p ~/.ssh; cat >>~/.ssh/authorized_keys' <"$tmp/key.pub"
  }
  wait_for let_in
  wait_for in_vm true
  # From files: piped into `bash -s`, brew would read the rest of the script.
  in_vm 'cat >/tmp/tools.sh && bash /tmp/tools.sh </dev/null' <macos-tools.sh 2>&1 | tee /dev/stderr | tail -1 | grep -qx orchy-tools-ok
  in_vm 'cat >/tmp/orchy-boot.sh' <boot.sh
  in_vm 'cat >/tmp/provision.sh && bash /tmp/provision.sh </dev/null' <macos.sh | tee /dev/stderr | tail -1 | grep -qx orchy-image-ok
  in_vm 'rm -f ~/.ssh/authorized_keys; sync; sudo shutdown -h now' || true
  off "$new"
  tart delete "$vm" 2>/dev/null || true
  tart rename "$new" "$vm"
  ;;
*) sed -n '2,9p' "$0"; exit 2 ;;
esac
echo "built $vm"
