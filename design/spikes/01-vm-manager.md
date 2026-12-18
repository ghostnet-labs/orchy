# Spike 1: VM manager

Status: docs survey done 2026-12-17; hands-on test pending.

**Question:** how does `orchyd` create, reset and isolate the VMs every agent command runs in, for macOS rooms (one VM per room, reset between goals) and Linux rooms (a fresh VM per task)?

**Needs, from PLAN's Isolation section:** macOS and Linux guests; reset to a clean state fast; share exactly one worktree in; network limited to `orchyd` on the host plus allowed registries; driven by `orchyd` (Go) without a person at the keyboard.

## This Mac

- Apple M2 Max, 12 cores, 32 GB RAM, about 130 GB free disk, macOS 27.0.1.
- Lima 2.2.1 is installed and already runs supernova's CI: `ci-k3s` (8 cores, 12 GB) and `gh-build` (6 cores, 9 GB) are running; `gh-build-2` is stopped. That is 21 GB of the 32 GB already allocated. supernova's runner platform keeps at least 8 GB for the host, so a 6 GB macOS VM for orchy does not fit while both CI VMs run. This is a scheduling constraint for orchy on this Mac, whatever the VM manager.
- Tart is not installed. Xcode Command Line Tools are 26.6, older than macOS 27.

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

## Hands-on test (pending)

1. Install Tart and Softnet.
2. With a small Linux image: clone, boot, share one folder in, block the network except a test port on the host, check that other destinations are refused, delete and re-clone, and time each step.
3. With a macOS image (large download; needs memory freed, see This Mac): the same, plus timings for boot and reset.

## Sources

- Lima macOS guests: https://lima-vm.io/docs/usage/guests/macos/
- Lima v2.1 release (macOS guests): https://www.cncf.io/blog/2026/03/25/lima-v2-1-macos-guests-and-enhanced-ai-agent-safety/
- Lima v2.3 release (`hostLoopback`, sync excludes): https://cncf.io/blog/2026/11/08/lima-v2-3-native-on-windows-vmnet-on-linux-and-menu-tui
- Lima snapshots: https://lima-vm.io/docs/config/snapshots/
- Lima clone: https://lima-vm.io/docs/reference/limactl_clone/
- Lima network: https://lima-vm.io/docs/config/network/user/
- Softnet: https://github.com/cirruslabs/softnet/blob/main/README.md
- Tart clones and licence: https://www.starryhope.com/mac/tart-macos-linux-vms/, https://computingforgeeks.com/install-tart-macos-linux-vms-apple-silicon/
