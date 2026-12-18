# Spike 4: a macOS image that runs supernova's tests

Status: done 2026-12-18. Model spend: none.

**Question:** can a Tart macOS VM run supernova's `./setup.sh --test`, and how long do boot and reset take?

**Answer:** yes. All 106 checks pass on supernova `6374404`, including its two lint checks, in 249 s. A room resets in 2 s and has its worktree back about 20 s after the reset starts.

**Setup:** Cirrus's vanilla macOS 27.0 image (`ghcr.io/cirruslabs/macos-golden-gate-vanilla:27.0`) cloned into a golden VM with 4 CPUs and 6 GB of RAM. `04-supernova-image/host.sh` drives it from the Mac over SSH; `provision.sh` installs the tools. The room VM is a clone of golden with a fresh supernova clone shared in from the Mac. `gh-build` was stopped during the runs.

## Timings

| Step | Time | How often |
|---|---|---|
| Image download (35 GB) | hours; it stalled until restarted with `--concurrency 16` | once per macOS version |
| Provision golden | about 4.5 min | once per image rebuild |
| Clone golden to a room | 0.1 s | per room |
| Boot until SSH's port answers | 11.5 to 12.1 s | per room and reset |
| Reset: stop, delete, clone | 2.0 s | between goals |
| Reset until the worktree is mounted | about 20 s | between goals |
| `./setup.sh --test` with linting, no Swift compile cache | 249 s (216 s without linting) | per run |

The golden VM shows as 34 GB on disk. Clones share its blocks (APFS copy-on-write), so a room only adds what it changes.

## What the image needs

- **Command Line Tools with the macOS 26.5 SDK, not 27.** In the 27.3 SDK SwiftUI's `@State` is a macro, and its compiler plugin isn't in the Command Line Tools (Apple ships it with Xcode). With that SDK, every supernova test that builds a SwiftUI app failed. The 27.3 tools also install the 26.5 SDK, so `provision.sh` moves the 27 SDKs out of the folder `xcrun` searches; changing the `MacOSX.sdk` link alone isn't enough, since `xcrun` picks the highest version. Full Xcode isn't needed.
- **Python 3.14 from Homebrew.** The Command Line Tools bring 3.9, and two test groups need 3.11 or newer.
- **Ruff 0.16.10 and ShellCheck 0.11.0,** the versions supernova's CI pins, so an agent sees lint errors before it pushes. supernova's macOS CI skips them; its Ubuntu job lints. Update them when supernova's pins change.
- **The tools supernova's macOS CI installs** (`yq fzf atuin gitleaks tmux`, plus `rich` and `textual`), and git, Node and the Agent SDK.

## Findings for orchy

1. **Shut the golden VM down from inside before cloning it.** `tart stop`, seconds after provisioning, lost the last writes: the clone had 79 MB of the Agent SDK's 386 MB and no error anywhere. `sync; sudo shutdown -h now`, then waiting for the VM to stop, fixed it. `orchyd` should do the same, and check a new image before using it. Resets can still use `tart stop`, since they throw the disk away.
2. **Mount the worktree at a real path.** Tart's automatic mount is `/Volumes/My Shared Files/<name>`, and a link to it gives every file two paths; with the link, supernova's overlay test failed comparing them. `--dir=<path>:tag=work` plus `mount_virtiofs work ~/work` in the guest gives one path without spaces. It has to be mounted after each boot; the real image needs a launch daemon for that.
3. **Provisioning must prove it finished.** Piped into `bash -s`, the script ended after `brew install` and still exited 0. Run it from a file with stdin closed, and end with a check of what it installed.
4. **The vanilla image has no Tart guest agent,** so `tart exec` doesn't work. The spike used SSH with a key the person installed once; the golden image should carry `orchy-runner`, so nothing needs SSH.
5. **The Swift compile cache is worth keeping.** supernova's CI keeps it with `SETUP_SWIFTC_CACHE`; a folder shared from the Mac would survive resets. Not measured.

## Not tested

- The macOS VM under Softnet's lockdown (spike 3 used Linux). Both spikes 3 and 4 have to hold together before a macOS room runs an agent.
- The Agent SDK actually running in the macOS VM; it is installed, not started.
- Two macOS rooms at once, and RAM use with `gh-build` running.
