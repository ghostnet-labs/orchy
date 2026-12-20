# AGENTS.md

Guidance for coding agents (Claude Code, Codex) working in this repository.

## Project

orchy: standing crews of AI agents that coordinate work in rooms. `orchyd`'s core is being built for v0.1. `PLAN.md` is the record of every decision and the open questions; `ROADMAP.md` places every feature in a release; `design/` holds the UI mockups. Read `PLAN.md` before changing anything, and record each new decision there with a line in its Log.

## Workflow

- The repository is public. Commit and push straight to `main`. GitHub lets only its owner change `main`, by push or by merge, and nobody rewrite or delete it. There is no CI, so the checks below are the only ones: run them first. Others' changes come as pull requests, merged by rebase.
- Commit each finished, checked change on its own. One logical change per commit.
- Enable the hooks once per clone: `git config core.hooksPath .githooks`.

## Commit messages

- First line: `type: summary` or `type(scope): summary`, lowercase type, at most 72 characters, no trailing period. Types: feat, fix, docs, test, ci, refactor, perf, style, chore, revert.
- Add a short body explaining why when it is not obvious.
- `.githooks/commit-msg` checks this; never skip hooks with `--no-verify`.

## Schema

- The wire format lives in `proto/orchy/v1/`. After changing it, run `buf build && buf lint && buf generate` (install with `brew install buf`); all must pass, and the regenerated `gen/go/` is committed with the change. Once clients exist, also run `buf breaking --against '.git#branch=main'` so old clients keep working.

## Code

- `orchyd` is Go (`cmd/`, `internal/`), with types generated from the schema into `gen/go/`. Check every change with `go vet ./... && go test ./...`.
- `protoc-gen-go` is a Go tool dependency (`go tool protoc-gen-go`), so nothing is installed system-wide.
- The web UI is SolidJS in `web/` (`cd web && npm install` once). `npm run build` type-checks and writes `web/dist/`, which `orchyd` embeds, so rebuild the UI before `go build` to ship UI changes. For live work: `go run ./cmd/orchyd --demo --data-dir /tmp/orchy-demo` and `npm run dev` (Vite on 127.0.0.1:5173, proxying the API).
- `internal/server/account.go` is the only code that uses the person's Anthropic admin key (`orchy-anthropic-admin`), which could change their account. It may only read, only from `api.anthropic.com`, and nothing about the key may reach a log, a page or an agent. Its tests use a local server; never test with the real key.
- A room can be shown on several screens, listed in `web/src/lib/view.ts`. A screen puts decisions on it with `NeedsYou`, never a copy of its own, so that a card always shows everything it approves.
- The TUI is Rust with Ratatui in `tui/`. Rust comes from `brew install rustup` and `rustup default stable`; rustup isn't on PATH by default, so run `export PATH="/opt/homebrew/opt/rustup/bin:$PATH"` first. Check every change with `cd tui && cargo fmt --check && cargo clippy --all-targets && cargo test`, then run `cargo run --release` against a demo `orchyd` at about 190×48, 120×40 and 80×24. `tui/build.rs` builds its types from `proto/`, so there is nothing to regenerate.
- `--demo` plays scripted crews in three rooms through the real event log; use it to check UI changes, with screenshots at desktop and narrow widths.

- Agents run in `internal/crew` (the loop, context and room tools) with prompts from `roles/`, which are approved text: change them only with the person's OK, and put what is true only for now in `crew/prompt.go`. Test crew behaviour with `model.Fake`. Provider calls are replayed from `internal/model/testdata/`; after changing the adapter, re-record with `ORCHY_RECORD=1 go test ./internal/model -run ToolRoundTrip` (about a cent, on orchy's own key).
- Code is worked on in `internal/hands` (one VM per room, the runner inside it, the model proxy, git bundles) on top of `internal/vm` (Tart and Softnet). `runner.mjs` runs inside the VM and is served by `orchyd`, so a change to it needs no new image; tests run it as a local process with a scripted SDK (`testdata/fake-sdk.mjs`). After changing either package, also boot a real VM: `ORCHY_VM=linux go test ./internal/hands -run RealVM -v`, and `macos` (about 30 and 90 seconds, no model spend).
- Treat everything from a VM as untrusted: never run git, or anything else, in a folder a VM can write to, and keep `check` in `proxy.go` refusing whatever doesn't need to pass.
- `internal/hands/github.go` is the only code that publishes anything. Only `Open` may push, create or edit, only for an answer the person gave, and only what their card showed; everything else there must leave GitHub and their clone unchanged. `checks.go` only reads, except that `Rerun` starts a failed check again. Its tests use a folder as GitHub and a scripted `gh`; never test it by opening a real pull request.
- `mac/` is the app that shows notifications, in Swift, built by `orchy --install` and run by `internal/notify`. macOS remembers a refusal by bundle identifier, so try changes to it in a copy in `~/Applications` with another identifier.
- Memory is in `internal/crew/memory.go`: running summaries and the digest. What real models make of it, and of the Tech Lead's part, is checked on demand with `ORCHY_LIVE=0.50 go test ./internal/crew -run Live -v`, which spends up to that many dollars a test on orchy's own key; about 15 cents in all.
- Who codes and checks where, and helpers, are in `internal/crew/workers.go`; forks and what runs were shown in `fork.go`. Everything in `Crew` below "Touched only by Run's goroutine" stays there.
- `internal/hands/registry.go` is the VM's only way out besides the model API. Keep it to exact host names the person allowed, and to public addresses.
- A room comes and goes through `internal/server/rooms.go`; `cmd/orchyd` starts and stops its crew. Only an archived room can be deleted, by typing its name.
- The colours of both screens are in `design/themes.json`. `web/vite.config.ts` and `tui/build.rs` read it.
- What a Mac is to orchy is in its data folder: `home` has the address it follows, `moved.json` says its rooms went elsewhere, `takeover.json` who is still to be told (`internal/server/host.go`, `follow.Following`). Changing role is writing the file and `Restart`. No room may be worked on two Macs: whatever moves rooms stops the old crews first. Only `backup.Restore` writes a data folder, and only an empty one.
- The setup wizard is `web/src/components/Setup.tsx` on `internal/server/setup.go` and `internal/setup`, which says how each part is by looking, never by remembering. Downloads have a pinned version and checksum. `bootstrap.sh` does only what has to come before orchy's own page. To try it all, boot a clone of `orchy-macos-golden` with `tart run` and run `ORCHY_BUILD=<file from go run ./cmd/orchy pack> bash bootstrap.sh` there; VMs don't run inside it. Never give that Mac a real backup: it would tell the person's own Mac to stop.
- Images are built by `images/build.sh`, also from the wizard. Build one under another name with `ORCHY_LINUX_IMAGE` or `ORCHY_MACOS_IMAGE`, and try it with `ORCHY_VM=linux ORCHY_IMAGE=<name> go test ./internal/hands -run RealVM`.
- Another Mac follows with the same programs: `orchyd -of <address>` (`internal/follow`), installed by `orchy join` or the script at `/mac` (`internal/server/notices.go`). What orchyd puts on screen must also go to `Server.Show`, or other Macs miss it. `Relay` refuses any request with an Origin, since what it passes on counts as the person's. `ORCHY_LAUNCHD=1 go test ./cmd/orchy` joins and updates for real, beside the person's own.
- Approving from orchy-tui on a Mac that follows: `tui/src/touchid.rs` runs the app (`mac/touchid.swift`), which signs for `internal/server/touchid.go`. Keep the app asking orchyd itself what is approved, and nothing that could point it at another server: the prompt's words are the protection. To try it without a finger, build the app in a scratch folder without `.userPresence`, with `CFFIXED_USER_HOME` set.
- The phone's way in is `internal/server/phone.go`: `onlyMine` decides who gets in: the person's own Tailscale login, nobody else; keep it closed by default. Their devices may do all that can be done on the Mac itself, except that `fromAway` makes approving take a passkey. `orchy phone on` (`cmd/orchy/phone.go`) sets up Tailscale. Try the page at phone size against a stand-in that adds `Tailscale-User-Login`, never against the person's own network.
- A room's browser is `internal/hands/browser.go` and `browser.mjs`, which runs in its own VM; what agents do with it is `internal/crew/web.go`. `final` and `secret` in `browser.mjs` decide what only the person may have pressed or fills in: widen them freely, and narrow them only with a test that shows why. Only `Press` gets past them, only for an answered card. Never log or record what `input` carries. Its screen, and the person's use of it, exist only in the VM: its other tests need Chrome on this Mac and run it without a window, and `ORCHY_VM=linux go test ./internal/hands -run RealBrowser` boots the real thing (`ORCHY_PICTURES=<folder>` keeps what was on the screen), and `ORCHY_LIVE=2 go test ./internal/hands -run LiveOperator -v` has real agents buy from a made-up shop (about 25 cents). Run that after changing the Operator's prompt or tools.
- Golden images come from `images/build.sh linux|macos`.
- `scripts/release.sh` makes a release. `scripts/notices.py` puts the licences of everything built in into the app's `Licenses.txt`, and stops if a new dependency names none. Keep to ones as free as MIT, Apache or BSD.
- `orchy` (`cmd/orchy`) installs `orchyd` as a login agent: `go run ./cmd/orchy --install`, then `orchy --install` to update, which the person decides on. `orchy pause`, `resume` and `queue` work the rooms over the same WebSocket as the page. Its tests use temporary folders; `ORCHY_LAUNCHD=1 go test ./cmd/orchy` runs a real login agent beside the person's. Only one `orchyd` can use a data folder at a time; never start one on theirs.
- `orchyd` without `--demo` runs real agents that spend money in every room not named `demo-…`. For trying things, use a scratch `--data-dir` and a low daily cap.

## Secrets

- `.githooks/pre-commit` runs `gitleaks` on staged changes and blocks any secret. It needs `gitleaks` installed. It also blocks words listed in the untracked `.local/denylist`, as supernova's does; `.githooks/check-denylist --tree` checks every file.
- What is written here is for strangers to read: no names of the person's own devices, network or other projects' contents, in files or commit messages.
- Room data (prompts, crew templates, room history from real projects) never goes in this repository; only generic examples do.
