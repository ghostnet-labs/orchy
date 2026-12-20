# Orchy roadmap

Every feature in [PLAN.md](PLAN.md) has a release here, so nothing is lost by not being first. Decided 2026-12-17: the web UI comes first; the TUI follows in v0.2.

**One rule for v0.1:** the data model, event log and wire schema cover every feature below from day one (rooms, subagents, estimates, the Noticed list, decisions, consults), even where the UI for them comes later. Later releases add behaviour and screens, not migrations.

Releases:

- **v0.1 First loop, on the web:** one room, three agents, the full fix-first loop, the room view (design D, core panels).
- **v0.2 Full crew and the TUI:** the Tech Lead, task contracts and estimates, staying-on-task rules, the TUI room view.
- **v0.3 Many rooms:** rooms, fleet view (web and TUI), global cap and rate-limit governor, templates.
- **v0.4 Deep tools:** subagents, flight recorder replay, the full inspector with fork, task graph, models panel, Brief me, full ⌘K.
- **v0.5 Make it yours, take it with you:** live customization and themes, notifications, phone access, the menu bar app.
- **v0.6 Rooms beyond code:** a browser in the VM with a live view, website sessions per room, purchases behind your approval.
- **Later:** cross-room work, Managed Agents for the Engineer, ideas parked from the other concepts.

## v0.1 First loop, on the web

Done when: you post a goal in the web UI, close the browser, and later come back to a reviewed branch in a worktree waiting on your approval to open the PR, with the conversation that produced it, its live output, and what it cost.

**Daemon and storage**
- [x] `orchyd` in Go, run by launchd (login agent, KeepAlive), installed by `orchy --install`; `orchy --help`
- [x] SQLite (WAL), one database file per room (no index: the folder is the list)
- [x] Append-only room event log; board, decisions and Noticed list built as views of it
- [x] HTTP + WebSocket on 127.0.0.1; Protocol Buffers schema with generated Go and TypeScript types (Rust added in v0.2); resume from last sequence number; JSON debug mode
- [x] Every turn logged: agent, model, tokens, cost, latency, cache hits (per turn; per call inside a turn comes with the Inspector)
- [x] A dedicated API key per provider (named "orchy") in the macOS Keychain (Anthropic's is in use; OpenAI's isn't added yet), with a spending limit set in each provider's console
- [x] `orchy` CLI as a full client of the API: `orchy pause`, `orchy queue` (add, list, reorder, cancel), `orchy status`

**Agents and models**
- [x] Anthropic adapter on the official Go SDK, with tool use, prompt caching, per-model prices and a fallback to Opus 4.8 when a request is declined
- [x] OpenAI adapter on the official Go SDK (Responses API), tested with stand-ins; not yet tried with a real key
- [x] Streaming replies for both
- [x] Opus by default, with other Claude models to choose from in the Crew tab; `orchyd` refuses a model it has no price for
- [x] Roster in the store: human name (defaults Morgan, Quinn, Kai, Rowan), role, model, effort, budget per member; `@name` and `@role` mentions; changed live, no restart; a room's crew and settings as a file with `orchy crew` (JSON, instead of `team.yaml`)
- [x] Your own instructions for one member, added to its role's prompt, and a tool allowlist (in the crew file)
- [x] Three agents: Director, Engineer, Reviewer, plus you (the Reviewer moves to another model family with the OpenAI adapter)
- [x] Agents as lasting identities: idle, thinking, working, waiting on you, paused
- [x] Event-driven wakes: @mention, assignment, change to an owned task; no polling
- [x] Context per wake, built fresh: charter, role prompt and tools (cached); the repo's `AGENTS.md`; roster, decisions, board, Queue, notes, spend; recent messages within the role's cap; the wake reason. `search_history` for older detail
- [x] Running thread summaries by Opus 5.5 at medium effort past a size threshold, stored in the record
- [x] Prompt caching on the stable prefix for Anthropic, with cache hits logged
- [x] The same for OpenAI (not yet tried with a real key)
- [x] Engineer on the Claude Agent SDK (TypeScript) inside the VM, started by `orchy-runner`: model calls via the proxy, room tools over MCP, writes kept to the task's checkout, Steer via `streamInput`, Stop via `interrupt`
- [x] A task's runs share one Agent SDK session, so a cut-off or sent-back run remembers what was tried
- [x] Other roles on orchy's own Go agent loop; the Reviewer's checks run in the VM via the runner (OpenAI still to come)
- [x] Runner treats the stream error after Stop as a normal end; every tool call is recorded as a step; golden images carry Node and the Agent SDK preinstalled
- [x] Record what a run cut off by `orchyd` stopping had cost, so the caps count it
- [x] This month's spend per key, what is left of the limit, and when it resets
- [x] The same in the TUI
- [x] Add, remove and edit members live on the web; removing one keeps its messages and hands its tasks to the Director
- [x] Director rules: the only agent that messages you unprompted, never does long work itself, answers status questions cheaply from the board and ledger

**Testing**
- [x] Model calls recorded and replayed (`internal/cassette`), secrets scrubbed; stale recordings fail with a re-record message
- [x] Fake provider with scripted replies (refusal, timeout, looping agent, limits)
- [x] Fake VM running commands in a temp folder; real-VM suite on demand
- [x] Whole-room scenario tests asserting the event log
- [x] On-demand paid evals with a spending cap (`ORCHY_LIVE`): memory, the digest, the Tech Lead; more to come

**Isolation (VMs from day one)**
- [x] `orchy-runner` inside each VM: one outbound connection to `orchyd`, commands in, output streamed out
- [x] Model proxy in `orchyd`: holds the keys, meters every call against budgets; no key enters a VM
- [x] Room tools served by `orchyd` over MCP (streamable HTTP, official MCP Go SDK) on its tunnel address
- [x] Tart for VMs: golden image per room type (`images/build.sh`), cloned per room, reset by delete and re-clone
- [x] A VM per task for Linux rooms
- [x] Softnet driven over its control socket: block everything (`@host` included); `orchyd` reached only through Softnet's WireGuard tunnel to its own user-space network stack (WireGuard Go library plus gVisor netstack), UDP bound to loopback; `orchyd` closes its socket copies after handing them to Softnet and Tart
- [x] Golden images start the runner at boot; code goes in and commits come out as git bundles, with no folder shared
- [x] Registry proxy in `orchyd`, allowlisted by hostname per room, reached over the tunnel
- [x] macOS VM per room, reset between goals; a refused start (two-VM limit) is reported and blocks the task
- [x] Base image for supernova: Homebrew, the Command Line Tools with the 26.5 SDK, Python 3.14, the runner's boot service; shut down from inside before cloning (provisioned by `design/spikes/04-supernova-image/`, then `images/build.sh macos`)
- [x] Test a macOS VM under Softnet's lockdown with the Agent SDK running in it
- [x] Nothing on the Mac shared into the VM
- [x] Linux VM per task, cloned from the golden image in seconds

**Work and git**
- [x] Tasks with owner, state (todo, doing, review, blocked, done), acceptance criteria and a thread (the Director writes criteria until the Tech Lead arrives in v0.2)
- [x] One checkout and branch per task, in the VM; its commits kept in `orchyd`'s own copy
- [x] `orchyd`'s own bare copy of the repository per room, refreshed from your clone; the Director and Reviewer read code from it
- [x] Nothing pushes to `main`; PRs only, with rebase auto-merge, behind your approval
- [x] Follow a PR after it opens: see its checks and merge, fix a failure by pushing more commits (behind your approval), and bring the merge back into the base branch
- [x] Answer review comments left on a PR (tested with a real comment on 2026-12-19)

**The loop**
- [x] Fix-first ladder: diagnose, fix with a check that failed before and passes now, second opinion with `ask_peer` (symptoms before theory, other model family), escalate to the Director, then you with a brief and a recommendation
- [x] Limits per problem: fix attempts (a task sent back that often goes to the Director)
- [x] Limits per problem: peer consults (a task's token budget stands in for one per problem)
- [x] Straight-to-you cases: gates, missing access, product decisions
- [x] Cause-and-fix events written to the ledger
- [x] Loop guards: hop limit per thread, a limit of 12 model calls a turn, "no reply needed" as a valid action
- [x] Daily caps for the room and for each agent, checked before every model call; overrun stops and says so
- [x] A budget per goal; reaching it raises a card, and approving that raises it
- [x] A budget per task
- [x] Human gates: PRs and pushes, spending past a goal's budget, deleting a room (agents have no other way to act outside the VM)
- [x] Kill switch: pause the room or one agent, stop a run (UIs; `orchy pause` comes with the CLI)

**Talking to the room**
- [x] The room never blocks you; per-agent inboxes
- [x] Director answers by default; @mention anyone
- [x] Ask, Queue and Steer, chosen by you or sorted by the Director; Steer read at the next safe point; stop cancels now
- [x] The Queue: add, reorder, edit, cancel; the Director replies to a Queue message with its place in line; next objective starts when the active one finishes; one active objective at a time

**Status**
- [x] Milestone updates and a heartbeat (15 min default) in one fixed shape: done, doing, next, on track or behind, ETA
- [x] "No change" heartbeats written by `orchyd` from events, no model call
- [x] Behind measured against an estimate, not self-reported (estimates by the Director until v0.2)
- [x] Updates land in full in the task's thread and as one compact row in the room stream; heartbeat rows are muted and hidden by the Status filter; heartbeat interval set per room
- [x] Status by goal (goal progress, tasks, ETA) and by agent (crew progress)

**Web UI (SolidJS, embedded in the binary): design D, core panels**
- [x] Graphite look: tokens, Geist and Geist Mono, agent hues and letter tiles, states written out, Reduce Motion respected
- [x] Header: room, live clock, goal progress bar, tokens per minute, cap meter, ⌘K (basic: jump and actions), Pause
- [x] Crew progress: bar, state and ETA per agent
- [x] Flight recorder (live, 1 h window; Canvas): runs per lane, now line, overrun hatching; click a run to follow it
- [x] Room stream with message kinds (CHAT, QUEUE, STATUS, HEARTBEAT, EVENT, CONSULT, FIXED, BEHIND, NEEDS YOU), kind filters, typing indicator; a CONSULT row expands to its thread
- [x] Task board (todo, doing, review, blocked, done) and each task's own thread
- [x] The room's views as tabs: Mission control, Crew, Settings (in place of a rail)
- [x] Settings screen: keys, budgets, limits (hop, attempts, consults), heartbeat interval, work-in-progress limit, effort and context caps per role, needs-you reminder; seeded with PLAN's Default numbers
- [x] Mac notifications for needs-you, with a reminder, page open or not (phone in v0.5)
- [x] Composer: Ask, Queue, Steer with hints, @mentions, slash commands, ⌘↵
- [x] Making a room: name, repository and base branch, starting with you and Morgan
- [x] Needs-you card with evidence, every option answerable, waiting timer and one-key answers (approve, hold, why)
- [x] Live run panel: step trace against estimate and now, live elapsed, tokens and cost, streaming output, Steer, Ask a peer, Stop
- [x] Inspector (basic) for finished runs: tokens, cost, cache hit, tool calls, diff, check
- [x] Crew editor: add, remove and edit members live
- [x] Spend: today against cap, burn rate
- [x] Narrow screens stack the columns

## v0.2 Full crew and the TUI

- [x] Director's coordination duties: split goals into tasks, assign, chase blocked work, keep the Queue moving (the standup is the digest)
- [x] Tech Lead: task contracts (criteria plus planned file list), estimates in time and tokens, unblocks the Engineer; not in a new room unless you add one in Crew
- [x] Escalation split: Tech Lead for technical, Director for scope
- [x] Staying on task: Noticed list (deduplicated, promoted only by the Director or you), files outside the plan need the Tech Lead's OK, Reviewer reviews the diff against criteria, overrun means a new plan
- [x] Urgent items preempt at a safe point (work in progress committed to the task branch), then resume
- [x] Director's digest at the hour you set; the Noticed list comes up in it
- [x] One goal at a time, fixed (the setting was dropped: nothing could work on two)
- [x] A Steer that changes what's wanted goes to whoever planned the task, to update its contract
- [x] The Director plans simple tasks and leaves the hard ones to the Tech Lead, saying why
- [x] TUI room view in Rust and Ratatui (design TUIStage, in `tui/`): numbered panes, crew graph, crew progress, spend and models, flight recorder, room, needs-you with `a`/`h`/`w`, live run with `s` steer, `p` ask a peer, `x` stop (asks first), `tab` next run, footer keys (`P` pauses the room), `--no-motion` and `NO_COLOR`, 256-colour fallback for SSH, and layouts for 170, 100 and 80 columns
- [x] TUI: `i` inspector, `C` crew editor with `+` to add a member; settings through `orchy crew`. Keys for features that land later (`f` fork, `b` brief me, full `/` search, `c` customize) arrive with them in v0.4 and v0.5
- [x] Crew graph on the web, under Crew progress once there are four agents
- [x] Theme tokens file (`design/theme.json`) shared by the web CSS and the TUI colours

## v0.3 Many rooms

- [x] Any number of rooms per `orchyd`, isolated; repo binding per room
- [x] Fleet view, web: five tiles, rooms in your order with progress, activity, crew, spend and state, needs-you inbox for every room, each key's month; `⌘0`–`⌘9`. The across-rooms feed is only in the TUI
- [x] Fleet view, TUI (design TUIFleet), first version: rooms table, tokens per provider key split by room, feed, inbox with `a`/`h`/`w`/`o`, `g` jump popup with search, `g0`–`g9`
- [x] Fleet view, TUI: `J`/`K` to put rooms in order, each key's month (no `⌥enter` split)
- [x] Single-room views linked to the fleet: room tabs, switcher, fleet totals, "waiting in other rooms" line; TUI `g0`–`g9`
- [x] Global daily cap over room caps; rate limits held per provider for every room (room priority is below)
- [x] Start a room with another room's crew and settings
- [x] Pause, archive, restore and delete rooms independently; Pause all
- [x] Archived rooms searched along with the rest, from ⌘K
- [x] Governor queues macOS rooms beyond the two macOS VMs that can run at once
- [x] Room priority reordered by drag (web) or `J`/`K` (TUI); the governor guarantees the top room a minimum share (for example 30 percent)
- [x] Fleet shows when the global cap will be hit at the current rate
- [x] Rooms searchable in the ⌘K palette
- [x] Notifications name their room

## v0.4 Deep tools

- [x] Subagents, called helpers: from three tasks that touch different files, up to two (set per room) work beside the Engineer, each in its own VM, on the lead's model, effort and budget; a Reviewer with reviews waiting gets them too. Linux rooms only. Each branch goes to the Reviewer, then to its own pull request
- [x] Helpers with a model and effort of their own, set per member; the Tech Lead gets them too, for contracts that wait
- [x] Flight recorder: 15 min to 24 h windows, consult arcs, scrub and replay
- [x] Inspector, the context X-ray: what the run was shown, piece by piece, every tool call, cost and cache; a coding run carries on with another model or a steer, a turn is asked again without acting
- [x] Fork a coding run from just after any of its steps: the files and the conversation go back to then
- [x] Fork onto another model from the live run panel (`f` in the TUI)
- [x] Focus mode: the live run panel full screen, with goal tree and minimap (design C)
- [x] Cockpit mode: gauges and crew cards for overview (design B)
- [x] The other four concepts as screens of their own, web only, for the person to use and say which they like most. The switcher remembers the last one, and each has its own theme until changed
  - Constellation: the crew graph large, with lenses for flow, cost, load and health
  - Score: a track per agent and a mixer (spend meter, budget fader, effort knob, M to pause, S to focus); drag a clip to hand its task over, or its estimate to give it more time
  - Briefing: a full front-page catch-up
  - Desks: a column per agent with a direct-message box
- [x] Task graph per goal: dependencies, state, overruns, overlapping file lists linked
- [x] Work (graph, and each task's pull request, files and cost; its diff and checks in its thread) and Spend and models, as tabs
- [x] Burn and forecast: cost per goal against budget, cap-hit time
- [x] Spending limits that speak up: a notification at 80% of any cap or budget (all rooms, a room, an agent, a goal), and at the limit a card to raise it, for today or for good, on the Mac or the phone
- [x] What the whole Anthropic account has cost this month, every key included, with an optional admin key that is only used to read
- [x] A provider's month starts over on the day you set, for credits that come with a Claude plan, with a notification at 80% of it and at the end
- [x] Models panel: per agent p50 latency, tokens, cost, cache hit, refusals and fallbacks; swap live and compare before and after
- [x] Brief me: catch-up since you last looked, linked into the recorder, including decisions made without you with Undo and Discuss (from the Briefing concept)
- [x] ⌘K full: every action and object, full-text search over room history

## v0.5 Make it yours, take it with you

- [x] Customize panel (web): theme, text size (90 to 125 percent), spacing, cards shown, hidden, moved and dragged between columns, columns resized. The TUI has the themes (`c`)
- [x] Themes: Graphite, Paper, Phosphor, Blueprint, Swiss (`design/themes.json`), and your own on the web from `theme.json` in the data folder
- [x] Saved layouts per room and per device; reset to default
- [x] Tailscale serves the web UI over HTTPS to your own devices only (`orchy phone on`)
- [x] Web UI installable to the iPhone Home Screen; Web Push for needs-you cards, opening their room
- [x] Approvals from the phone need Face ID through a passkey
- [x] Approving in orchy-tui on another Mac, with Touch ID over the terminal
- [x] A new Mac set up by `bootstrap.sh` and a wizard in the browser: key, VMs and their images, GitHub, other devices
- [x] Copies of the rooms on every Mac that follows; rooms brought to a new Mac from the old one or from a copy, and the old one stops
- [ ] Public: a licence, a read through PLAN.md, `main` protected, then supernova's setup offers orchy
- [x] The whole of orchy on another Mac: app, notifications, menu bar item, commands and terminal view, following the Mac with the rooms and updating from it
- [x] Menu bar item in Swift showing what waits on you and each room's status; off until you turn it on in Settings
- Skipped 2026-12-19, the person's decision: an install hook in supernova, which is public while orchy is private. A new Mac gets orchy with `orchy --install` instead

## v0.6 Rooms beyond code

- [x] Browser tool: an agent drives a browser inside the room's (Linux) VM
- [x] Live browser view in the web UI: watch, take over the whole Chrome window, sign in yourself (a terminal can't show it; its cards are in the TUI)
- [x] Website sessions kept per room inside its VM; never copied from your Mac
- [x] Purchases and other spending stop before the final step as a needs-you card (items, substitutions, slot, total)
- [x] CAPTCHAs, one-time codes and sign-ins handed to you in the live view
- [ ] First such room: groceries, on sites whose terms allow automated shopping (tried 2026-12-18: Walmart and Smith's refuse automated browsers; the person chooses between Kroger's API for Smith's and another browser. The Operator's prompt also waits for their OK)

## Later

- [x] Cross-room dependencies: a Queue item waits for the goal another room is on, linked by you (page, `orchy queue … after`) or the Director when you ask
- Skipped 2026-12-19, the person's decision: Claude Managed Agents for running the Engineer (the code would be worked on at Anthropic, not in a VM here)
- [ ] Codex (or another OpenAI coding tool) as an Engineer, once mid-run steering and per-call permissions are possible, or via orchy's own loop with coding tools (either needs an OpenAI key)
