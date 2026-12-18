# Spike 1: VM manager

Status: done 2026-12-17 for Linux, including Softnet lockdown. The macOS image moves to spike 4 (the supernova image). Recommendation: Tart plus Softnet.

**Question:** how does `orchyd` create, reset and isolate the VMs every agent command runs in, for macOS rooms (one VM per room, reset between goals) and Linux rooms (a fresh VM per task)?

**Needs, from PLAN's Isolation section:** macOS and Linux guests; reset to a clean state fast; share exactly one worktree in; network limited to `orchyd` on the host plus allowed registries; driven by `orchyd` (Go) without a person at the keyboard.

## This Mac

- Apple M2 Max, 12 cores, 32 GB RAM, about 130 GB free disk, macOS 27.0.1.
- Lima 2.2.1 is installed and already runs supernova's CI: `ci-k3s` (8 cores, 12 GB) and `gh-build` (6 cores, 9 GB) are running; `gh-build-2` is stopped. That is 21 GB of the 32 GB already allocated. supernova's runner platform keeps at least 8 GB for the host, so a 6 GB macOS VM for orchy does not fit while both CI VMs run. This is a scheduling constraint for orchy on this Mac, whatever the VM manager.
- Xcode Command Line Tools are 26.6, older than macOS 27, so Homebrew refuses formulas without a bottle.
- Tart and Softnet moved from Cirrus Labs to `openai/tart` and `openai/softnet` (Homebrew tap `openai/tools`); both are FSL-1.1-ALv2. Because Homebrew refused, they were installed from the official GitHub releases instead (Tart 2.43.0, Softnet 0.26.0), checksums verified: `tart.app` in `~/Applications` (notarized, Developer ID Cirrus Labs, Inc.) linked from `~/.local/bin/tart`, and `softnet` in `~/.local/bin`. **Softnet's binary is not code-signed** and needs root (a SUID bit or passwordless sudo) to create its network interface, dropping privileges after setup.

## Candidates

| Need | Lima 2.2 | Tart | Virtualization framework from Go (e.g. Code-Hex/vz) |
|---|---|---|---|
| macOS guests | Experimental since 2.1 (`limactl start template:macos`); password login, no auto port forwarding | Mature; its main use | Possible; install, restore and images are ours to build |
| Reset to a clean state | `limactl snapshot` needs QEMU or krunkit, not the VZ driver macOS guests use; reset would mean re-cloning the disk, and copy-on-write clones aren't documented on APFS | `tart clone` uses APFS clonefile: instant, copy-on-write | Ours to build (clonefile is available to us) |
| Network limited to the host and allowed destinations | `networkOpts.hostLoopback: false` blocks the host (the opposite of what orchy needs); no per-destination allowlist; supernova adds host firewall rules instead | Softnet (`tart run --net-softnet`, macOS 26+): block all, then `allow` specific destinations such as `@host` and CIDR ranges; changeable at runtime | Ours to build (vmnet plus firewall rules) |
| Share one folder in | virtiofs mounts | directory sharing | virtiofs, ours to wire |
| Linux guests with the same model | Yes, mature | Yes, same clone and network model | Yes |
| Licence | Apache 2.0 | Tart: FSL-1.1-ALv2 (free for any use except a competing commercial product; Apache 2.0 later). Softnet's licence still to confirm | Ours |

## Recommendation (pending the hands-on test)

**Tart for both macOS and Linux rooms**, driven by `orchyd` through its command line:

- **macOS room:** a golden image per room type (for supernova: Homebrew and Xcode tooling); the room's VM is a `tart clone` of it, and resetting between goals means deleting the clone and cloning again, which takes seconds.
- **Linux room:** a fresh `tart clone` per task, deleted after.
- **Network:** Softnet with everything blocked, then allowing only the host (where `orchyd` listens) and the room's allowed package registries.
- **Files:** only the task's worktree shared in.

Lima stays for supernova's CI; the two can coexist, but they share this Mac's memory (see above).

Why not the others: Lima's macOS support is experimental and lacks fast reset and a destination allowlist, the two things orchy leans on most. Using the Virtualization framework directly would give full control, but rebuilds what Tart already does well, before orchy has shipped anything.

## Hands-on test, Linux (2026-12-17)

Image: Tart's Debian image (`ghcr.io/cirruslabs/debian:latest`, Debian 13 arm64), 640 MB to download, 1.5 GB on disk, a 20 GB sparse disk inside. Ubuntu's image is 3.1 GB, so Debian was used; the behaviour tested is the same.

| Step | Result |
|---|---|
| Pull the image | 375 s on this connection |
| Clone the image into a room's golden VM | 0.07 s |
| Clone golden into a task VM | 0.09 s |
| Boot headless (`tart run --no-graphics`) until `tart exec` answers | 6.4 s first boot, 9.5 s after a reset |
| Share one folder (`--dir=work:<path>`; in the guest `mount -t virtiofs com.apple.virtio-fs.automount /mnt/shared`) | read and write both ways; the guest sees only that folder, no `/Users` or other host paths |
| Network with Tart's default NAT | the guest reached a test port on the host (bound to the VM network's host address, `192.168.64.1`) and the open internet; the host's SSH port was not reachable |
| Reset: stop, delete, re-clone from golden | 0.2 s; a file and changes made before the reset were gone after |
| Disk used by golden plus task clone | about 2 GB on APFS (clones share blocks) |

Conclusions so far:

- **Clone and reset are effectively free,** so a fresh VM per task for Linux rooms and reset-between-goals for macOS rooms both cost seconds, dominated by boot.
- **Folder sharing does what orchy needs:** one worktree in, nothing else visible.
- **The default network is wide open,** as expected: Softnet (or another lockdown) is required, not optional.
- `tart exec` gives `orchyd` a way to run commands without SSH; `orchy-runner` will replace it for streaming and tunnels.

## Hands-on test, Softnet lockdown (2026-12-17)

Softnet was given root by the person (`sudo chown root ~/.local/bin/softnet && sudo chmod u+s ~/.local/bin/softnet`); it drops root after setting up the network.

| Setup | orchyd stand-in on the host | another host service listening on all interfaces | internet | DNS |
|---|---|---|---|---|
| Default NAT, no Softnet | reachable | (not tested) | reachable | works |
| Softnet, `--net-softnet-block=0.0.0.0/0 --net-softnet-allow=<fixed address>` | blocked | blocked | blocked | fails |
| Softnet, `--net-softnet-block=0.0.0.0/0 --net-softnet-allow=@host` | **reachable** | **reachable** | blocked | works (through the host) |

Findings:

- **Under Softnet each VM gets its own small subnet, and the address changes from boot to boot** (seen: `10.163.51.113`, `192.168.98.1`, `192.168.97.201`). A fixed address in an allow rule doesn't work; the `@host` token does, in Tart's flag as well as Softnet's own policy.
- **Softnet's rules work on whole addresses, not ports.** Allowing `@host` exposes every service on the Mac that listens on all interfaces. Today that is the AirPlay receiver (ports 5000 and 7000) and Apple's Continuity service (`rapportd`, port 50021), and it would include any dev server started on all interfaces.
- **The fix is in Softnet itself:** its WireGuard tunnel (`softnet.wireguard.set`) carries traffic regardless of the allow and block rules. So the VM can block everything, `@host` included, and reach `orchyd` only through a tunnel whose far end is `orchyd`'s own user-space network stack, never the Mac's other services. Registries are reached through a proxy in `orchyd` over that tunnel, by hostname. To be proved in spike 3 (the runner connection).
- **`orchyd` drives Softnet directly** through its JSON-RPC control socket (`--control-fd`): initialise up to five VMs per Softnet process, set or change a running VM's policy atomically (`softnet.policy.set`), and give VMs `.internal` DNS names. Tart accepts a prepared network through `--net-fd`.

## Conclusion

**Tart plus Softnet**, driven by `orchyd`:

- Tart for macOS and Linux VMs: clones and resets under a second, boots under ten seconds (Linux), one folder shared in.
- Softnet for the network: block everything; reach `orchyd` only through a WireGuard tunnel ending in `orchyd` (spike 3), with registries through `orchyd`'s proxy.
- The macOS image and its timings move to spike 4.

Costs: Softnet runs with root during setup from an unsigned binary (checksum-verified from the official release); Tart and Softnet are FSL-1.1-ALv2, which allows this use; two more tools to keep updated outside Homebrew until the Command Line Tools are current.

Test VMs left on this Mac: `orchy-spike-golden` and `orchy-spike-task1` (stopped), kept for spikes 2 and 3; remove with `tart delete` afterwards.

## Sources

- Lima macOS guests: https://lima-vm.io/docs/usage/guests/macos/
- Lima v2.1 release (macOS guests): https://www.cncf.io/blog/2026/03/25/lima-v2-1-macos-guests-and-enhanced-ai-agent-safety/
- Lima v2.3 release (`hostLoopback`, sync excludes): https://cncf.io/blog/2026/11/08/lima-v2-3-native-on-windows-vmnet-on-linux-and-menu-tui
- Lima snapshots: https://lima-vm.io/docs/config/snapshots/
- Lima clone: https://lima-vm.io/docs/reference/limactl_clone/
- Lima network: https://lima-vm.io/docs/config/network/user/
- Softnet: https://github.com/cirruslabs/softnet/blob/main/README.md
- Tart clones and licence: https://www.starryhope.com/mac/tart-macos-linux-vms/, https://computingforgeeks.com/install-tart-macos-linux-vms-apple-silicon/
