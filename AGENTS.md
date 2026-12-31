# AGENTS.md

For anyone changing the code here, coding agents (Claude Code, Codex) first. It has the rules, where things are, and how to check a change. Read the first half, then the parts of "Rules by area" that you touch.

## What this is

orchy runs crews of AI agents that work in rooms. `orchyd`, a Go daemon, keeps each room's record as an append-only log of events, runs its agents, and serves the API and the web page on 127.0.0.1. The agents' code runs in virtual machines. The web page, the terminal app and the `orchy` command are all clients of the same API.

Everything through v0.6 in [ROADMAP.md](ROADMAP.md) is built and in use for real work.

| For | Read |
|---|---|
| How something is meant to work, and why | that section of [PLAN.md](PLAN.md) |
| Why it became so | search [LOG.md](LOG.md); don't read it through |
| The event log, and how clients use it | [design/data-model.md](design/data-model.md) |
| What agents are told, and may do | [roles/](roles/README.md), [roles/tools.md](roles/tools.md) |

When a decision changes, change PLAN.md and add a line at the end of LOG.md: what, why, and what it costs.

## Where things are

| Folder | What is in it |
|---|---|
| `cmd/orchyd`, `cmd/orchy` | the daemon's start; the command, its installer and `orchy join` |
| `internal/room` | a room's event log and the tables built from it |
| `internal/crew` | the agents: their loop, context, room tools, budgets, memory |
| `internal/model`, `internal/cassette` | Anthropic and OpenAI, prices; recorded calls for tests |
| `internal/hands`, `internal/vm` | work in VMs, git, GitHub, the browser; Tart and Softnet |
| `internal/server` | the API, commands, the phone, moving rooms, usage |
| `internal/setup`, `internal/follow`, `internal/backup`, `internal/programs` | the setup wizard's work; other Macs; copies; what is installed |
| `web/` | the page, in SolidJS |
| `tui/` | the terminal app, in Rust |
| `mac/` | notifications, the menu bar item, the window and Touch ID, in Swift |
| `proto/` | the schema all of them share; `gen/go/` and `web/src/gen/` are made from it |
| `images/` | what the VMs start from |

## Run it without harm

This Mac may be running the person's own orchy, with real rooms, on 127.0.0.1:7477 and in `~/Library/Application Support/orchy`. Never start another `orchyd` on that folder, and install an update (`orchy --install`) only when they say so.

- **To see a change:** `cd web && npm install && npm run build && cd .. && go run ./cmd/orchyd --demo`, then open http://127.0.0.1:7482. Three scripted rooms play through the real event log. No agent runs, nothing is spent, and this Mac's keys and setup are out of reach. Its folder is `orchy-demo` in the temporary folder; delete it to start over.
- **While working on the page:** leave that running, and run `npm run dev` in `web/`, on http://127.0.0.1:5173. `ORCHY_ADDR` points it at another `orchyd`.
- **The terminal app:** `cd tui && cargo run --release -- --addr 127.0.0.1:7482`.
- **Real agents** spend money on the person's key. Ask first, use a scratch `--data-dir`, another `--addr`, and a low daily cap.

## Check it

| Changed | Run |
|---|---|
| Go | `go vet ./... && go test ./...` |
| The page | `cd web && npm run build && npm test`: types, then the page driven in a headless Chrome against demo rooms of its own (a few seconds; `web/test/page.test.mjs`); then look at it in the demo, wide and at phone width. Before a release, also in orchy's own window on a Mac (a VM with the build in it) and then in the iPhone Simulator: neither draws or scrolls quite as a desktop browser does |
| The terminal app | `cd tui && cargo fmt --check && cargo clippy --all-targets && cargo test`; then look at it at about 190×48, 120×40 and 80×24 |
| `proto/` | `buf build && buf lint && buf generate && buf breaking --against '.git#branch=main'`; commit what it writes to `gen/go/` and `web/src/gen/` with the change |
| `internal/hands`, `internal/vm` | also boot a real VM: `ORCHY_VM=linux go test ./internal/hands -run RealVM -v`, and `macos` (about 30 and 90 seconds, nothing spent) |
| `cmd/orchy`, `internal/follow` | also `ORCHY_LAUNCHD=1 go test ./cmd/orchy`, which installs for real beside the person's own |

Tools: Go, Node, `brew install buf gitleaks rustup` and `rustup default stable`. rustup isn't on PATH by default: `export PATH="/opt/homebrew/opt/rustup/bin:$PATH"`. `buf generate` needs `npm install` in `web/` first. `tui/build.rs` makes its types from `proto/` by itself.

## Commit it

- The repository is public. Working for its owner, on their Mac, commit and push straight to `main`; GitHub lets only the owner change `main`, by push or by merge, and nobody rewrite or delete it. Everyone else opens a pull request, which is merged by rebase. GitHub runs the Go, page, terminal app and Mac app checks on every push and pull request (`.github/workflows/checks.yml`), but it holds nothing back and boots no VM, so run them here first.
- Commit each finished, checked change on its own. One logical change per commit.
- Enable the hooks once per clone: `git config core.hooksPath .githooks`. Never skip them with `--no-verify`.
- First line: `type: summary` or `type(scope): summary`, lowercase type, at most 72 characters, no trailing period. Types: feat, fix, docs, test, ci, refactor, perf, style, chore, revert. Add a short body explaining why when it is not obvious.

## Add a setting to a room

The change that touches the most places, so a good map of the rest:

1. `proto/orchy/v1/events.proto`: a field in `RoomSettings`, then `buf generate`. Rooms made before it read 0, so 0 has to mean something sensible.
2. `internal/server/create.go`: its default, in `DefaultSettings`. `internal/server/commands.go`: its limits, in `checkSettings`.
3. `web/src/lib/state.ts`: the `Settings` type and `setSettings`. `web/src/components/RoomSettings.tsx`: `defaults`, a row in `groups`, and `save`.
4. `internal/demo/demo.go`: the demo rooms' value.
5. Where it is used, mostly `internal/crew`, from `settings`. PLAN.md lists the defaults.

## Rules by area

### Agents

- Agents run in `internal/crew` (the loop, context and room tools) with prompts from `roles/`, which are approved text: change them only with the person's OK, and put what is true only for now in `crew/prompt.go`. Test crew behaviour with `model.Fake`. Provider calls are replayed from `internal/model/testdata/`; after changing the adapter, re-record with `ORCHY_RECORD=1 go test ./internal/model -run ToolRoundTrip` (about a cent, on orchy's own key).
- `internal/model/plan.go` runs agents on the person's Claude plan, through their own Claude Code. It must never have a tool that works on this Mac (`--tools ""`, no settings of theirs) nor see an API key, and orchy must never touch the login. Its tests use a stand-in; `ORCHY_PLAN=1 go test ./internal/model -run LivePlan -v` tries the real one, and `ORCHY_PLAN=1` with `ORCHY_LIVE` runs the crew's live tests on the plan. Try it after Claude Code changes: it depends on its stream-json output. An Engineer's runs on it are `internal/hands/plan.go`, which does in the VM what `runner.mjs` does there itself: a change to what one can do, keeps or reports belongs in both.
- Memory is in `internal/crew/memory.go`: running summaries and the digest. What real models make of it, of the cards a digest or a catch-up calls for (`onCards`), of the Tech Lead's part and of sorting the person's messages (`sortIt` in `crew.go`), is checked on demand with `ORCHY_LIVE=0.50 go test ./internal/crew -run Live -v`, which spends up to that many dollars a test on orchy's own key; about 70 cents in all. Demo mode has no model, so after changing what an agent is told, run the one that covers it before a release (`-run LiveCards` is about 15 cents).
- What a Linux room's VMs start with is in `internal/hands/image.go`: the lock files orchy knows (`kinds`) and the room's setup. After changing it, run `ORCHY_VM=linux go test ./internal/hands -run RealVMStarts -v`; with `ORCHY_REPO=<clone>` it builds the image for that repository and says how long it takes. Raise `setupVersion` when existing images should be built again.
- Who codes and checks where, and helpers, are in `internal/crew/workers.go`; forks and what runs were shown in `fork.go`. Everything in `Crew` below "Touched only by Run's goroutine" stays there.

### Virtual machines and what leaves them

- Code is worked on in `internal/hands` (one VM per room, the runner inside it, the model proxy, git bundles) on top of `internal/vm` (Tart and Softnet). `runner.mjs` runs inside the VM and is served by `orchyd`, so a change to it needs no new image; tests run it as a local process with a scripted SDK (`testdata/fake-sdk.mjs`).
- Treat everything from a VM as untrusted: never run git, or anything else, in a folder a VM can write to, and keep `check` in `proxy.go` refusing whatever doesn't need to pass.
- What agents look up without a VM is `internal/hands/look.go`: reads only, and on GitHub only GETs for the room's own repository. `internal/hands/github.go` is the only code that publishes anything. Only `Open` may push, create or edit, and only `Merge` may merge, only for an answer the person gave, and only what their card showed, or what `ahead` in `internal/crew/pr.go` finds they approved in advance (only `PullRequestsApproved` and `RepeatSet.open_pr` say so, and only the person sends those); everything else there must leave GitHub and their clone unchanged. `checks.go` only reads, except that `Rerun` starts a failed check again. Its tests use a folder as GitHub and a scripted `gh`; never test it by opening a real pull request.
- `internal/hands/registry.go` is the VM's only way out besides the model API. Keep it to exact host names the person allowed, and to public addresses.
- A room's browser is `internal/hands/browser.go` and `browser.mjs`, which runs in its own VM; what agents do with it is `internal/crew/web.go`. `final` and `secret` in `browser.mjs` decide what only the person may have pressed or fills in: widen them freely, and narrow them only with a test that shows why. Only `Press` gets past them, only for an answered card. Never log or record what `input` carries. Its screen, and the person's use of it, exist only in the VM: its other tests need Chrome on this Mac and run it without a window, and `ORCHY_VM=linux go test ./internal/hands -run RealBrowser` boots the real thing (`ORCHY_PICTURES=<folder>` keeps what was on the screen), and `ORCHY_LIVE=2 go test ./internal/hands -run LiveOperator -v` has real agents buy from a made-up shop (about 25 cents). Run that after changing the Operator's prompt or tools.
- Images are built by `images/build.sh linux|macos`, also from the wizard. Build one under another name with `ORCHY_LINUX_IMAGE` or `ORCHY_MACOS_IMAGE`, and try it with `ORCHY_VM=linux ORCHY_IMAGE=<name> go test ./internal/hands -run RealVM`.

### The page and the terminal app

- A room can be shown on several screens, listed in `web/src/lib/view.ts`. A screen puts decisions on it with `NeedsYou`, never a copy of its own, so that a card always shows everything it approves.
- After an update the page reloads itself (`web/src/lib/fresh.ts`). What was typed into a field holds it back; a part that keeps something unsaved in any other way says so with `hold` or `holdHere`.
- Up to 600 px wide the page is another shell, `web/src/components/Mobile.tsx` with `mobile.css`: five tabs, and pages listed in `lib/view.ts`. A new page needs a way in from there too, mostly a row in `More`, and a new panel needs `panel` from `lib/steps.ts`, or swiping back would skip it. Chrome at phone width shows neither the keyboard nor what iOS does around it: try anything with a field in the iPhone Simulator, in Safari and added to the Home Screen, which differ.
- The colours of both screens are in `design/themes.json`. `web/vite.config.ts` and `tui/build.rs` read it.

### Rooms, Macs and phones

- A room comes and goes through `internal/server/rooms.go`; `cmd/orchyd` starts and stops its crew. A room is deleted only by typing its name.
- `internal/server/account.go` is the only code that uses the person's Anthropic admin key (`orchy-anthropic-admin`), which could change their account. It may only read, only from `api.anthropic.com`, and nothing about the key may reach a log, a page or an agent. Its tests use a local server; never test with the real key.
- What a Mac is to orchy is in its data folder: `home` has the address it follows, `moved.json` says its rooms went elsewhere, `takeover.json` who is still to be told (`internal/server/host.go`, `follow.Following`). Changing role is writing the file and `Restart`. No room may be worked on two Macs: whatever moves rooms stops the old crews first. Only `backup.Restore` writes a data folder, and only an empty one.
- The setup wizard is `web/src/components/Setup.tsx` on `internal/server/setup.go` and `internal/setup`, which says how each part is by looking, never by remembering. Downloads have a pinned version and checksum. `bootstrap.sh` does only what has to come before orchy's own page. To try it all, boot a clone of `orchy-macos-golden` with `tart run` and run `ORCHY_BUILD=<file from go run ./cmd/orchy pack> bash bootstrap.sh` there; VMs don't run inside it. Never give that Mac a real backup: it would tell the person's own Mac to stop.
- Another Mac follows with the same programs: `orchyd -of <address>` (`internal/follow`), installed by `orchy join` or the script at `/mac` (`internal/server/notices.go`). What orchyd puts on screen must also go to `Server.Show`, or other Macs miss it. `Relay` refuses any request with an Origin, since what it passes on counts as the person's. `ORCHY_LAUNCHD=1 go test ./cmd/orchy` joins and updates for real, beside the person's own.
- Approving on a Mac that follows, in orchy-tui or the app's window: `tui/src/touchid.rs` runs the app, and the page in the window asks it (`web/src/lib/phone.ts`, `mac/window.swift`). `mac/touchid.swift` signs for `internal/server/touchid.go`. Keep the app asking orchyd itself what is approved, and nothing that could point it at another server: the prompt's words are the protection. To try it without a finger, build the app in a scratch folder without `.userPresence`, with `CFFIXED_USER_HOME` set.
- The phone's way in is `internal/server/phone.go`: `onlyMine` decides who gets in: the person's own Tailscale login, nobody else; keep it closed by default. Their devices may do all that can be done on the Mac itself, except that a phone or tablet is locked until Face ID opens it (`lock.go`; what counts as one is what Tailscale says, and what it can't say is locked), and that `fromAway` makes approving from another computer take a passkey or Touch ID. A new route is closed to a locked phone unless `whileLocked` names it. `orchy phone on` (`cmd/orchy/phone.go`) sets up Tailscale. Try the page at phone size against a stand-in that adds `Tailscale-User-Login`, never against the person's own network.
- `mac/` is the app that shows notifications, in Swift, built by `orchy --install` and run by `internal/notify`. macOS remembers a refusal by bundle identifier, so try changes to it in a copy in `~/Applications` with another identifier. What a real click or key does shows only by hand: a clone of `orchy-macos-golden` run with `tart run --no-graphics --vnc-experimental` can be clicked through over VNC, without touching the person's screen.

### Releases

- Only a release reaches the person's Macs, by itself: `internal/release` finds and fetches it, and `orchy swap` (`cmd/orchy/swap.go`), of the version that runs until then, puts it in place, watches it and goes back. Keep that part free of anything the new version has to do right. An `orchyd` older than a room's data must still open it, as going back leaves the rooms as they are.
- `scripts/release.py` makes one, after trying it on a virtual Mac and a simulated iPhone; `--nightly` is what runs at night, and `--try` releases nothing: use it after changing how orchy installs, updates or starts. `ORCHY_RELEASES`, only on 127.0.0.1, points an orchyd at releases of your own. `scripts/notices.py` puts the licences of everything built in into the app's `Licenses.txt`, and stops if a new dependency names none. Keep to ones as free as MIT, Apache or BSD.
- `scripts/jobs/` has the two scripts that work for orchy's owner with nobody at the keyboard: `nightly.py` starts the nightly release, `fix_checks.py` looks for failed checks, and both have Claude fix what failed, with the `.md` of the same name. They run from copies, so that nothing pushed here changes them; `scripts/jobs/install.sh`, run by the owner, puts new ones in place.
- `orchy` (`cmd/orchy`) installs `orchyd` as a login agent: `go run ./cmd/orchy --install`, which stays on that build until a release is installed over it (`bootstrap.sh`). The person decides on that. `orchy pause`, `resume` and `queue` work the rooms over the same WebSocket as the page. Its tests use temporary folders; `ORCHY_LAUNCHD=1 go test ./cmd/orchy` runs a real login agent beside the person's. Only one `orchyd` can use a data folder at a time; never start one on theirs.

## Secrets

- `.githooks/pre-commit` runs `gitleaks` on staged changes and blocks any secret. It needs `gitleaks` installed. It also blocks words listed in the untracked `.local/denylist`, as supernova's does; `.githooks/check-denylist --tree` checks every file.
- What is written here is for strangers to read: no names of the person's own devices, network or other projects' contents, in files or commit messages.
- Room data (prompts, crew templates, room history from real projects) never goes in this repository; only generic examples do.
