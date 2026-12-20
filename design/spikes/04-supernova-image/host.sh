#!/bin/bash
# Spike 4 driver, run on the Mac: build a supernova golden image from Cirrus's
# vanilla macOS image, then time a room VM's clone, boot, test run and reset.
#
#   host.sh up         clone the image into the golden VM, boot it, time the boot
#   host.sh key        print the one command the person runs to install the SSH key
#   host.sh provision  install the tools inside the golden VM (provision.sh)
#   host.sh room       stop golden, clone it into a room VM, boot it, time both
#   host.sh test       share a fresh supernova clone in and run ./setup.sh --test
#   host.sh reset      stop, delete and re-clone the room VM, boot it, time it
#   host.sh down       stop both VMs
#
# The vanilla image has no Tart guest agent, so `tart exec` can't reach it; this
# uses SSH with a key made for the spike. Its default network is Tart's NAT, which
# image building needs (Homebrew, npm); a room VM runs under Softnet (spike 3).
set -euo pipefail

IMAGE=${IMAGE:-ghcr.io/cirruslabs/macos-golden-gate-vanilla:27.0}
GOLDEN=orchy-macos-golden
ROOM=orchy-macos-room
STATE=${STATE:-$HOME/.local/state/orchy-spike4}
KEY=$STATE/id_ed25519
WORK=$STATE/work            # the "worktree" shared into the room VM
HERE=$(cd -- "$(dirname -- "$0")" && pwd)
mkdir -p "$STATE"

now() { perl -MTime::HiRes=time -e 'printf "%.1f\n", time'; }
since() { perl -e "printf '%.1f', $(now) - $1"; }
log() { printf '%s %s\n' "$(date +%T)" "$*" | tee -a "$STATE/timings.log"; }
ssh_vm() { ssh -i "$KEY" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  -o ConnectTimeout=5 "admin@$(tart ip "$1")" "${@:2}"; }

boot() { # boot VM [--dir=...], wait until SSH answers, print seconds
  local vm=$1 t; shift
  t=$(now)
  nohup tart run --no-graphics "$@" "$vm" >"$STATE/$vm.log" 2>&1 &
  until ip=$(tart ip "$vm" 2>/dev/null) && nc -z -G 2 "$ip" 22 2>/dev/null; do
    sleep 0.5
    (( $(perl -e "print int($(now) - $t)") < 300 )) || { echo "$vm: no SSH after 300 s" >&2; return 1; }
  done
  since "$t"
}

stop() { tart list --quiet --source local | grep -qx "$1" && tart stop "$1" 2>/dev/null || true; }

mount_work() { ssh_vm "$ROOM" 'mount_virtiofs work ~/work && ls ~/work >/dev/null'; }

halt() { # shut the guest down from inside, so its last writes reach the disk
  # `tart stop` cut the golden VM off seconds after provisioning; the clone lost files.
  [[ $(tart get "$1" --format json | jq -r .Running) == true ]] || return 0
  ssh_vm "$1" 'sync; sudo shutdown -h now' || true
  local i
  for ((i = 0; i < 120; i++)); do
    [[ $(tart get "$1" --format json | jq -r .Running) == true ]] || return 0
    sleep 1
  done
  echo "$1: still running 120 s after shutdown" >&2; return 1
}

case "${1:-}" in
  up)
    tart list --quiet --source local | grep -qx "$GOLDEN" || tart clone "$IMAGE" "$GOLDEN"
    tart set "$GOLDEN" --memory 6144 --cpu 4
    log "golden boot (vanilla): $(boot "$GOLDEN") s"
    [[ -f $KEY ]] || ssh-keygen -q -t ed25519 -N '' -C orchy-spike4 -f "$KEY"
    ;;
  key)
    printf 'Run this, and type the image'"'"'s default password (admin) when asked:\n\n'
    printf '  ssh-copy-id -i %s -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null admin@%s\n' \
      "$KEY.pub" "$(tart ip "$GOLDEN")"
    ;;
  provision)
    t=$(now)
    # Run it from a file: piped into `bash -s`, brew reads the rest of the script as stdin.
    ssh_vm "$GOLDEN" 'cat >/tmp/provision.sh && bash /tmp/provision.sh </dev/null' \
      <"$HERE/../../../images/macos-tools.sh" 2>&1 | tee "$STATE/provision.log"
    log "provision: $(since "$t") s"
    ;;
  room)
    halt "$GOLDEN"
    tart delete "$ROOM" 2>/dev/null || true
    t=$(now); tart clone "$GOLDEN" "$ROOM"; log "room clone: $(since "$t") s"
    mkdir -p "$WORK"
    log "room boot: $(boot "$ROOM" "--dir=$WORK:tag=work") s"
    mount_work
    ;;
  test)
    rm -rf "$WORK/supernova"
    git clone --quiet --branch main "$HOME/dev/supernova" "$WORK/supernova"
    log "testing supernova $(git -C "$WORK/supernova" rev-parse --short HEAD)"
    t=$(now)
    set +e
    ssh_vm "$ROOM" 'eval "$(/opt/homebrew/bin/brew shellenv)"; export PATH=~/.venv/supernova-tests/bin:$PATH NO_COLOR=1;
      cd ~/work/supernova && ./setup.sh --test' 2>&1 | tee "$STATE/test.log"
    rc=${PIPESTATUS[0]}
    set -e
    log "setup.sh --test: exit $rc in $(since "$t") s"
    ;;
  reset)
    t=$(now)
    stop "$ROOM"; tart delete "$ROOM"; tart clone "$GOLDEN" "$ROOM"
    log "room reset (stop, delete, clone): $(since "$t") s"
    log "room boot after reset: $(boot "$ROOM" "--dir=$WORK:tag=work") s"
    mount_work
    ssh_vm "$ROOM" 'test -e ~/work/supernova/setup.sh' && log "worktree mounted after reset"
    ;;
  down) stop "$ROOM"; stop "$GOLDEN" ;;
  *) sed -n '2,14p' "$0"; exit 2 ;;
esac
