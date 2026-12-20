# Orchy: plan

Status: planning, started 2026-12-17 in supernova and moved to its own repository, `ghostnet-labs/orchy`, the same day. Update this file as decisions land; it is the record of what we agreed.

## The idea

A standing team of AI agents. Each has a role and its own model, and you are a member too. The team coordinates work in a shared space and keeps running when the UI is closed.

## Decided

- Name: orchy, in its own repository, `ghostnet-labs/orchy`, beside supernova.
- About five agent roles plus the user per room; one interface runs many rooms (see Rooms).
- Each agent has its own model, from any provider (Anthropic, OpenAI, ...).
- Agents run as a background service, so closing the chat doesn't stop them.
- Add, remove and change team members live, from the web UI or a TUI, with no restart.
- Agents fix what breaks themselves and ask peers before they ask you; you are the last resort (see below).
- Pay per token with API keys (Anthropic and OpenAI) rather than driving subscriptions through CLIs.
- **Claude Opus is the default model, and the person can choose another** for any member in the Crew tab: Fable, Sonnet or Haiku (changed 2026-12-18; smaller models used to be refused). orchy never picks a smaller one by itself: background jobs such as summaries stay on Opus, and a VM can't use a smaller model than its agent was given. `orchyd` refuses only models it has no price for.

## This repository's workflow (decided 2026-12-17, changed 2026-12-20)

Changes go straight to `main`, without pull requests, as one person works here with their agents. GitHub lets only the owner change `main`, by push or by merge: not others with write access, nor the apps installed in the organization. It lets nobody rewrite or delete it, and refuses pushes with a secret in them. Local hooks check every commit: `gitleaks` for secrets, `.local/denylist` for private terms, and `commit-msg` for supernova's commit format. See `AGENTS.md`. The cost: nothing on GitHub's side stops a change that breaks orchy, so the checks in `AGENTS.md` are the only guard; a release is made by hand, after them.

## Architecture (proposed)

- **One daemon, `orchyd`**, run by launchd as a login agent with KeepAlive. It owns the message bus, the store, the scheduler and every agent loop. The agents are async workers inside it, not five separate services: they spend nearly all their time idle or waiting on an LLM call, and one process gives one place for budgets, logs and the kill switch. The exception is real coding work: the Engineer starts a coding harness (Claude Agent SDK or Codex CLI) as a subprocess in a git worktree.
- **Store: SQLite (WAL), one database file per room** plus a small index of rooms. Per room: members, channels, messages, tasks, task events, runs (one row per LLM call: agent, model, tokens, cost, latency) and decisions. A file per room keeps rooms isolated and easy to archive, move or delete.
- **API: HTTP + WebSocket on 127.0.0.1.** The web UI and the `orchy` CLI are both clients; neither has to be open for the team to work.
- **Provider adapters:** a thin layer per provider (official Anthropic and OpenAI SDKs) behind one interface: messages and tools in, reply, tool calls and usage out.
- **Roster lives in the store.** Per member: a human name, role, model id, effort, prompt, tool allowlist, budget. The web UI, TUI and CLI change it live through the API; the next call an agent makes uses its new settings. `team.yaml` is only an import and export, so a team can be versioned or copied to a new room.
- Considered: Claude Managed Agents (Anthropic hosts the loop and sandbox, with multi-agent support). Ruled out for the core because the team mixes providers, but it could run the Engineer later.

## Agent lifecycle

- An agent is a lasting identity, not a running process: a row in the store with its role, model, prompt, tasks, notes and rolling summary. It never disappears when idle.
- LLM calls are stateless, so "alive" means `orchyd` is running and the agent's state is stored. Waking an agent means building its context from the store and making a call; between calls it costs nothing.
- States shown in the UI: idle, thinking, working (a coding run), waiting on you, paused.
- A coding run's harness subprocess exits when the run ends; its session id is kept on the task so the next run can pick up from it.
- Members are added and removed live from the web UI, TUI or CLI, never by a room opening or closing. Closing the UI changes nothing.
- Removing an agent keeps its messages (marked as having left) and hands its open tasks back to the Director.

## Team (draft)

| Role | Job | Model (example) |
|---|---|---|
| Director | Owns goals with you, turns your asks into objectives, breaks them into tasks and assigns them, chases blocked work, runs the Queue, the standup and digest, triages the Noticed list, and makes the calls below your gates. The only agent that messages you unprompted; never does long work itself | Claude Opus 5.5 |
| Tech Lead | Plans the tasks the Director finds hard, writes their acceptance criteria, unblocks the Engineer | OpenAI model of your choice |
| Engineer | Writes code in a worktree through a coding harness, on a branch | Claude Opus 5.5 |
| Reviewer | Reviews diffs, runs the tests, approves or sends back with evidence | OpenAI model of your choice |
| You | Member: @mention anyone, answer questions, approve gates | - |

A reviewer from a different model family than the engineer catches different mistakes; that is a real payoff of per-agent models.

**Names (decided 2026-12-17):** every agent has a human name, set per room and editable any time; crew templates carry names to new rooms. Defaults, with distinct initials so the tiles stay distinct: **Morgan** (Director), **Quinn** (Tech Lead), **Kai** (Engineer), **Rowan** (Reviewer). `@kai` and `@engineer` both work. Subagents take their lead's name with a number: Kai·1, Kai·2.

**Four roles (decided 2026-12-17):** the Manager merged into the Director. The Tech Lead took contracts and estimates and `orchyd` writes routine status, so a separate Manager would mostly echo the Director. One coordinator means less echo, less cost and one head for coordination. If the Director ever gets slow to answer you, a Manager can return as a separate role.

### Decision rights (decided 2026-12-17)

The crew decides how to do the work; you decide what they work on, what it may cost, and anything that leaves the room.

| Decision | Who decides |
|---|---|
| Split a goal into tasks, assign them, order tasks within a goal | Director |
| Task contract (acceptance criteria, files to touch) and estimate | Director; the Tech Lead for tasks the Director leaves to them |
| How to implement, within the contract | Engineer |
| Pass a change or send it back with evidence | Reviewer |
| Turn a Noticed item into a task | Director, if it fits the room's budget; otherwise you |
| Re-scope or split an over-budget task | Tech Lead; dropping part of a goal is yours |
| Pause a stuck agent | Director, and you |
| New goals, Queue order, budgets and caps | You |
| Open a PR, push, merge, spend past budget, anything outward-facing, delete | You (the gates) |
| Add or remove agents, change their models | You |

## How they talk (the hard part)

- **Event-driven, never polling.** An agent wakes only when it is @mentioned, assigned a task, or a task it owns changes. An idle team costs nothing.
- **Tasks are the truth, chat is discussion.** Each task has an owner, a state (todo, doing, review, blocked, done), acceptance criteria and its own thread.
- **Loop guards.** A hop limit per thread (for example eight agent-to-agent turns with no task progress escalates to the Director, then you), token budgets per task and per day, and "no reply needed" as a valid action.
- **Context per agent (decided 2026-12-17):** every wake builds the agent's context fresh from the room's record instead of carrying one growing conversation. In order, most stable first so prompt caching covers it: (1) the team charter, the role prompt and the tool list; (2) the room's decisions and a summary of the repository's `AGENTS.md`; (3) the board; (4) the agent's own notes, capped and kept tidy by the agent; (5) a running summary of each thread it is in, plus the most recent messages in full; (6) the reason it woke. Each role has a context cap per wake, smaller for the Director so it stays quick. Anything older comes from `search_history`.
- **Running summaries** are written by Claude Opus 5.5 at medium effort when a thread passes a size threshold, and stored in the room's record so they can be rebuilt. Summaries can drop detail; `search_history` is the backstop.
- **The Engineer's coding run is the exception:** one Agent SDK session per task that compacts its own context and resumes by session id.
- **Per-agent notes** for what one agent wants to remember.

## Rooms: many from one interface (decided 2026-12-17)

One `orchyd` runs any number of rooms, and one web UI or TUI manages them all.

- **A room** is a crew, a repo binding (repo, base branch, reference checkout), its own queue, board, ledger, budget and Noticed list. Rooms are isolated: an agent sees only its own room.
- **Fleet view:** the home screen across rooms, one row per room with its active goal and progress bar, live agents, needs-you count, spend today against its cap, and whether it is on track; click into any room's mission control.
- **One inbox for needs-you** across all rooms, each card tagged with its room, so you answer everything from one place.
- **Switching:** a room switcher in the top bar, `⌘1`–`⌘9` (web) and `g` then a number (TUI), and rooms in the ⌘K palette. Notifications say which room they come from.
- **Shared limits:** a global daily cap over every room's cap, and one rate-limit governor per provider key, since all rooms share the same keys. When rooms compete, it shares capacity by room priority, which you set, rather than first come first served.
- **Crew templates:** save a room's crew (roles, models, prompts, budgets) as a template and start new rooms from it.
- **Pause, archive or delete a room** without touching the others; archived rooms keep their database file and stay searchable.
- **Cross-room work** is off by default. Later, a goal in one room may depend on another room's goal (for example, an API change before its client), linked explicitly by you or the Directors.

Mockups: `Fleet.dc.html` (web) and `TUIFleet.dc.html` (TUI), on the canvas under "Fleet: many rooms".

- **Web fleet:** a room switcher in the header (search, `⌘0` fleet, `⌘1`–`⌘9` rooms, needs-you count and state per room, new room from template, archived count); five fleet tiles (rooms live, agents working, needs you, goals on track, spend today against the global cap); one row per room in priority order with its goal's segmented progress bar, a 30-slot activity histogram, crew tiles lit by state, spend against its cap and share of fleet tokens, and its state; the rate-limit governor with each key's usage split by room; and on the right the needs-you inbox for every room, each card tagged with its room and carrying its own one-click answer, over an across-rooms feed.
- **TUI fleet:** the same in panes: rooms table with `▰▱` progress, spinners, crew letters and spend bars, the selected row marked `›`; governor bars in room colours; the across-rooms feed; the needs-you pane answered with `a`/`h`/`w` and `o` to open the room; and a `g` jump popup with fuzzy search, `⌥enter` to open a room in a split.

**Inside one room** the screen is mission control D (web) and the Stage TUI, with the fleet always one step away:

- **Web:** a row of room tabs under the header (Fleet first, then each room with its colour, needs-you count and a behind or paused flag; `⌘0`–`⌘9`), a room switcher in the header showing the room, base branch and priority, "Pause room" instead of pausing everything, fleet spend and agents working at the end of the tab row, and under this room's needs-you card a line for decisions waiting in other rooms that opens the shared inbox.
- **TUI:** a `fleet › supernova/main` breadcrumb, a tab line of rooms with the same counts and flags, "▲ 1 HERE · 2 ELSEWHERE" in the top bar, and room keys `g0` (fleet) and `g1`–`g9` (rooms), so plain `1`–`5` stay free for focusing panes. The fleet TUI uses the same `g` keys.

Costs: rooms run in parallel, so spend and rate-limit pressure scale with them; the global cap and governor are what keep that in check, and they ship with multi-room support, not after.

## When something breaks: fix first, you last

An agent never hands you a bare problem. Each failure climbs this ladder and stops at the first rung that fixes it:

1. **Diagnose.** Find the root cause, not the symptom: reproduce it, read the error, the code and the ledger.
2. **Fix and prove it.** Fix the cause and show a check that passes now and failed before (usually a test). A fix without a check doesn't count.
3. **Second opinion.** Ask a peer with `ask_peer`, preferring one on a different model family. Send the symptoms and evidence before your own theory, so the peer isn't anchored on it. Try what the peer finds.
4. **Escalate inside the team:** Tech Lead for technical problems, Director for scope and priorities.
5. **You, as a last resort, through the Director.** It arrives as a brief, never a bare problem: what failed, the root cause found, what was tried and why each failed, and options with a recommendation, so you can answer with one click.

Rules around the ladder:

- **Limits per problem:** for example three fix attempts and two peer consults, each with a token budget, then the next rung. Without them a stuck team burns money in circles.
- **Straight to you, skipping the ladder:** anything behind your gates (spending past budget, outward-facing, destructive), missing access or credentials, and product decisions only you can make.
- **Scope:** only a blocker is fixed in the task; anything else goes to the Noticed list (see Staying on task).
- **Write it down:** every resolved failure posts a short cause-and-fix event to the ledger, so the team learns from it and the same failure is searchable next time.
- **Consults are messages too:** `ask_peer` opens a thread with the peer, wakes it like an @mention, and shows in the room, so you can watch them work it out.

## Staying on task

Agents will always find more bugs. Finding them is fine; chasing them is not.

- **A fixed contract per task.** The Director, or the Tech Lead for a hard one, writes the acceptance criteria and the files the task should touch before work starts. Done means the criteria pass, nothing more.
- **The blocker test.** For anything found along the way: does it stop this task's criteria from passing? Yes: it's a blocker, fix it in the task (the ladder above). No: post it to the Noticed list and carry on.
- **The Noticed list is a parking lot, not the board.** No agent works an item on it until the Director or you promote it to a task. Items are deduplicated and linked to the task that found them.
- **Blocker depth limit of one.** If fixing a blocker turns up another blocker, the Engineer stops and the Tech Lead re-plans the task (split it, change the approach, or escalate). No chains of fix-the-fix.
- **Files outside the plan need a reason.** Editing a file the Tech Lead's plan didn't list needs their OK in the thread; the Reviewer flags unexplained ones in any task.
- **The Reviewer reviews the diff against the criteria.** Problems in code the task didn't change go to the Noticed list, not back to the Engineer.
- **Budget overrun means re-scope, not more effort.** Past its token or attempt budget, a task goes back to the Tech Lead to cut or split, instead of grinding on.
- **Limit work in progress.** The Director keeps one active objective at a time (configurable) and triages the Noticed list when a task finishes. You see it in the daily digest, never as an interruption.

## Talking to a busy room

The room never blocks you. Your messages are stored and shown at once, and each agent has its own inbox, so a long coding run never holds up a reply.

- **Who answers:** the Director by default, or whoever you @mention. The Director never does long work itself, so it stays responsive, and status questions are answered from the board and ledger, cheaply.
- **Three kinds of message,** which the Director sorts (or you pick with a button or slash command):
  - **Ask:** a question or chat. Answered; the work doesn't change.
  - **Queue:** new work. It goes on the Queue, and the Director replies with its place in line.
  - **Steer:** about the active task. It goes to the working agent's inbox and is read at the next safe point, between steps of its loop. A note is taken into account; a change of what's wanted goes to whoever planned the task to update its contract; stop pauses or cancels the task now.
- **The Queue** is your ordered list of objectives, separate from the Noticed list (what agents found). You add, reorder, edit and cancel items from the web UI, TUI or CLI (`orchy queue`). When the active objective finishes, the Director starts the next one.
- **Urgent** jumps the line: the Director pauses the active task at a safe point, commits its work in progress to the task's branch, runs the urgent item, then resumes. Use it sparingly, since switching costs work.
- **Parallel objectives:** raise the work-in-progress limit; the Engineer fans the tasks out to subagents (see below). Each task has its own worktree, so they don't collide, but spend grows with each one.

## Status updates

Every agent reports on its own, often and plainly, without being asked.

- **When:** at each milestone (started, step done, blocked, consulting a peer, finished) and on a heartbeat while it has active work (every 15 minutes by default, set per room).
- **One fixed shape:** done since last update, doing now, next, on track or behind, ETA. Short enough to read at a glance.
- **Nothing new is still an update:** "No change since 14:05, still running the test suite, on track." orchyd writes these from the task's events, with no model call, so they cost nothing.
- **Behind is measured, not self-reported.** Whoever plans a task gives it an estimate (time and tokens); orchyd compares it with the actuals and marks the task behind. The agent's update must then say so and why, and what it's doing about it.
- **Where they go:** in full to the task's thread and the status view; the room stream gets one compact row per update, and heartbeat rows are muted and hidden by the Status filter, so the room stays readable. The Director rolls them into a short digest for you on a schedule you set.

## Agents as leads of their own work

Each specialist can act as an orchestrator in its own area by starting subagents.

- **What a subagent is:** a temporary worker with its parent's role and tools, one task, its own worktree, and a slice of the parent's budget. It isn't a room member; it shows nested under its parent and reports only to it.
- **When the parent fans out:** more than X ready tasks (set per role) that are independent, meaning their planned file lists don't overlap, which the task contracts already record. Overlapping tasks run one after another.
- **Caps:** a maximum number of subagents at once per agent, and the total stays inside the parent's budget.
- **The parent stays accountable:** it checks each subagent's result against the task's criteria, posts the status updates, and hands finished work to the Reviewer. Branches merge one at a time, each rebased and retested on the last, because tasks with separate files can still break each other.
- **Who fans out:** the Engineer (tasks in parallel), the Reviewer (several reviews at once), the Tech Lead (subagents that read and research code). Not the Director: coordination stays in one head.
- **Model per subagent:** each role can name a different model for its subagents (Opus unless the person chooses another), and a lower effort setting for simple tasks.



## Default numbers (decided 2026-12-17)

Starting values, all editable per room in Settings. First guesses, to be tuned from v0.1's measured costs and times.

| Setting | Default |
|---|---|
| Room daily spending cap | $20 |
| Task budget | 1.5× the task's estimate, then it stops and goes to the Tech Lead (the Director in v0.1) to re-plan |
| Goal budget | the sum of its task estimates plus 25%, never above the room's daily cap |
| Hop limit | 8 agent-to-agent replies in a thread with no task progress, then the Director steps in |
| Fix attempts per problem | 3 |
| Peer consults per problem | 2, up to 50k tokens each |
| Heartbeat while working | every 15 minutes |
| Active goals | 1 at a time |
| Subagents (v0.4) | start at 3 or more independent ready tasks; at most 2 at once per agent |
| Effort | Director medium, Tech Lead high, Engineer high, Reviewer high, summaries medium; Opus never runs at low |
| Context cap per wake | Director 40k tokens, Tech Lead 120k, Reviewer 200k; the Engineer's SDK session manages its own |
| Agent notes | 2k tokens each |
| Summarize a thread | past 30 messages or 20k tokens |
| Unanswered needs-you | a reminder after 30 minutes; nothing is ever approved automatically |

## Room history is the ledger

- The room's message log is the one append-only record of everything: chat, plus structured event messages for task created, assigned, moved, decision made, run finished, member joined or left.
- The task board and the decisions log are views computed from that log, not separate truth, so they can always be rebuilt from it and never drift from what was said.
- Agents don't get the raw log as context. Feeding the whole history costs more on every call, gets worse as it grows, and is full of superseded plans an agent could act on. They get the views above and search the log when they need the detail.

## Worktrees

- (2026-12-18: the "worktree" of a task is its own checkout inside the room's VM, and the Reviewer checks a second, clean checkout of the same commits. The rules below hold otherwise.)
- **One worktree per task**, not per agent or per room: task = branch = worktree = PR. Parallel tasks never collide, and an agent juggling two tasks never mixes them.
- The Engineer writes in the task's worktree; the Reviewer reads the same worktree and runs its tests there.
- **The room gets a repo binding** (repo and base branch) **and one read-only reference checkout** at the base branch, refreshed on each merge, for the agents that only read code (Director, Tech Lead, Reviewer planning). Nobody reads your own checkout while you work in it.
- A task's worktree is removed once its PR merges or the task is dropped; the branch stays until then.

## Guardrails

- Every agent command runs inside a VM (see Isolation).
- A tool allowlist per role: only the Engineer writes files; the Reviewer reads and runs tests.
- Work happens in git worktrees on branches. Nothing pushes to `main`; changes go through PRs with rebase auto-merge.
- Human gates: opening PRs or pushing, spending past a budget, anything outward-facing (posting, email), deleting.
- API keys in the macOS Keychain, never in files.
- Kill switch: pause the team or one agent from the UI or `orchy pause`.
- **Agents follow the room repo's own standards.** Before working in a repo, an agent reads its `AGENTS.md` or `CLAUDE.md`, and every PR uses that repo's PR template, commit format and its own checks (for supernova: `.github/scripts/pr-create.sh`, `check_pr.sh` and `./setup.sh --test`) before you are asked to approve it.

## Isolation: VMs from day one (decided 2026-12-17)

Every command an agent runs happens inside a VM, never on your Mac's own account. Chosen over sandboxes-first for the stronger boundary (a separate kernel), freedom inside the VM (install anything, run services, even `sudo`), and a clean machine per task.

- **The runner boundary.** An agent's identity, inbox, chat, status and budget stay in `orchyd` on the host. Only its hands run in the VM: the coding tool plus a small `orchy-runner` that starts and steers the harness, runs commands and streams output, connecting to `orchyd` over the protobuf protocol. Inside the VM, `orchyd` is simply `10.77.0.1`, the far end of Softnet's WireGuard tunnel, and the only thing the VM can reach.
- **Room tools over MCP.** post_status, ask_peer, search_history and the rest are served by `orchyd` as an MCP server (streamable HTTP) on its tunnel address, so an agent in a VM talks to the room exactly as a local one would (proved in spike 3).
- **Model calls through a proxy in `orchyd`,** which holds the API keys and counts every token against budgets. No key ever enters a VM.
- **Files:** nothing on the Mac is shared into the VM (changed 2026-12-18; it was to be the task's worktree). Code goes in and commits come back as git bundles over the tunnel, which `orchyd` checks and keeps in its own bare copy of the repository. A shared git folder would let the VM plant hooks or config that run on the Mac as soon as `orchyd` used git there. The cost: you can't open a task's files in your editor while it runs; you see its diff and live output instead. **Network:** the VM reaches `orchyd` and, if the room allows, package registries (not built yet); nothing else. `orchyd` answers its DNS lookups with "no such name" at once, since a lookup nobody answers hangs every tool that makes one.
- **No credentials inside.** Pushes and PRs are done by `orchyd` on the host after your approval.
- **Opening a PR (built 2026-12-18).** The Director proposes one for a finished, reviewed task with `request_pr`: a title, a description and the repository's own PR check, which runs in the VM. Before you see a card, `orchyd` tries everything short of publishing: it refuses if the branch already has an open PR, if commits of yours that aren't on GitHub would go out with it, or if a dry-run push fails. The card shows the exact title and description and names one commit; that commit is what goes out, even if the branch moves on. Approving opens it with rebase auto-merge, a second option opens it without, and Hold does nothing.
  - The push goes through your clone, so the hooks you push with check it too (for supernova, commit messages and the private-terms list). They are the hooks checked out there, never the branch's, and nothing in the clone changes.
  - It never overwrites anything on GitHub but its own last push, and an approval cut off by a restart is taken up again without opening a second PR.
  - Commits are made under your name and email, as the clone has them, because they are published as your work.
  - **Following it (built 2026-12-18).** `orchyd` looks at each open PR once a minute, at no model cost. If GitHub couldn't run a check (a runner that never came, no network), it starts the check again, up to three times, 3 and then 6 minutes apart. If a check really fails, or the branch conflicts with the base, it waits for the other checks and sends the task back to the Engineer with the end of the logs, even if its goal is finished. The fix is reviewed as usual, and then you get a card to push it, or to change only the title and description. What it can't judge, such as a cancelled check or a fourth failure, goes to the Director. A PR that has passed but doesn't merge is said once. A merge is recorded, and the base branch is now fetched from GitHub rather than your clone, so the next task starts from it.
    - How it tells them apart: only by the lines GitHub marks as errors, not by what a test prints. It got all 15 of supernova's recent failures right (4 broken, 11 real).
    - The costs: a network failure inside a test step looks real, so it costs an Engineer's run to find out; commits on your own `main` that aren't on GitHub are invisible to the crew; nobody reads review comments yet; and fixes to an old PR count against the daily cap, not that goal's budget.
  - The costs: `orchyd` can do whatever your `gh` sign-in can, not only open PRs, so what limits it is `orchyd`'s code and your approval. A room made from a URL has no clone, so no hooks of yours check its pushes. Auto-merge has to be allowed in the repository and have a check to wait for; otherwise the PR stays open and `orchyd` says why.
- **Which VM, per room setting:**
  - **Linux rooms:** a fresh VM per task from a snapshot, discarded after. Cheap and parallel. (So far one VM per room, reset between goals, as for macOS; per-task VMs come with parallel tasks.)
  - **macOS rooms** (supernova, the first job, is one): one VM per room, reset to its snapshot between goals. Apple's licence and its Virtualization framework allow at most **two macOS VMs running at once per Mac**, so at most two macOS rooms can be active together; the governor queues the rest. One unconfirmed report says the framework's VM counter can fail to reset after a shutdown, so `orchyd` must detect a refused start and retry or tell you.
- **VM manager (decided 2026-12-17, spike 1): Tart plus Softnet,** driven by `orchyd`. Tart clones and resets VMs in under a second (APFS copy-on-write) and boots Linux in under ten seconds; `orchyd` drives Softnet over its JSON-RPC control socket. The network blocks everything, `@host` included, because allowing the host exposes every service listening on all interfaces; the VM reaches `orchyd` only through Softnet's WireGuard tunnel to `orchyd`'s own user-space network stack, and registries through a proxy in `orchyd` (proved in spike 3). See `design/spikes/01-vm-manager.md`.
- **Images:** a base image per room type with its toolchains (for supernova: Homebrew, the Command Line Tools with the macOS 26.5 SDK; no full Xcode, spike 4), kept by `orchyd`, rebuilt on demand.
- **Hard nevers, even inside:** no host paths beyond the worktree, no keys, and nothing that repairs or reconfigures your Mac (`./setup.sh --fix` runs only inside the VM against the VM).

**Where logins live:**

| Login | Lives | How a VM uses it |
|---|---|---|
| Model providers (Anthropic, OpenAI) | API keys in the Mac's Keychain, held by `orchyd` | Never sees them; calls go through the model proxy |
| GitHub | Your own sign-in on the Mac, used through the `gh` command | Never sees it; `orchyd` pushes and opens PRs after your approval |
| Websites a room needs (shops and so on) | Inside that room's VM browser | Directly; you sign in yourself through the live browser view |

Your Mac's own browser sessions are never copied into a VM, so each room holds only the accounts it needs.

**Rooms beyond code (for example a grocery room):** an agent drives a browser inside the room's VM (Linux is enough, so no macOS-VM limit applies), and orchy shows a live view of that browser that you can watch and take over. Spending money is always a needs-you gate: the agent stops before the final order button and sends the cart, substitutions, delivery slot and total; only your approval places the order. Sign-ins, CAPTCHAs and one-time codes come to you in the live view; agents never try to get around them. Check a site's terms on automated shopping before building a room around it.

Costs: v0.1 takes longer (images, mounts, networking, the runner); each macOS VM needs tens of GB of disk and several GB of RAM; VMs take seconds to start from a snapshot; and macOS rooms run at most two at a time. The runner boundary also has to be built in v0.1, which it would have been anyway for budgets and keys.

## UI

Mockups: [design/mockups/](design/README.md) (web and TUI "mission control"). The first pass looked like a generic chat app and was dropped: orchy should feel like professional instrument software, not a chat room with extras.

### Look

- **Graphite and one signal colour.** Near-black ground (#0A0B0D), panels a step lighter with hairline borders, one acid-lime signal (#D4FF3F) kept for what is live: the now line, the live dot, needs-you, the primary action. Amber means behind, red means stopped or failing.
- **Type:** Geist for words, Geist Mono with tabular numbers for every id, model, time, count and cost. Small mono capitals label each panel.
- **Agent identities:** each agent has a human name, a hue and a letter tile showing the name's initial (Director violet, Tech Lead orange, Engineer mint, Reviewer rose; sky is free for a future role), used on its lane, its name and its rows. The UI shows name and role together ("Kai · Engineer"). States are always written out as well.
- **Density over decoration:** no gradients, glows only on live elements, no emoji. Every number that matters is on screen without a click.
- **Theme tokens** in one file that builds both the web CSS and the TUI's colours, in the same shape as Agent Workspace's palettes, so the theme switcher can grow to cover both.

### Concepts to choose from (same data, different ways of working)

A first pass at "five styles" was one layout in five colour schemes; those are now themes inside concept 1. The real candidates differ in layout, interaction and look:

1. **Mission control** (Graphite, Geist): flight recorder across the top, room stream and run inspector below, a status column on the side. Dense and analytical; the default for watching closely. Carries the live theme switcher (Graphite, Paper, Phosphor, Blueprint, Swiss).
2. **Constellation** (deep navy HUD, IBM Plex): the crew as a live graph. Nodes are agents with a progress ring, edges glow with live traffic (consults, handoffs), subagents orbit their lead. Lenses re-weight the graph by flow, cost, load or health. Floating panels for the room, spend, the selected agent and needs-you. Best for seeing who is talking to whom.
3. **Score** (DAW charcoal, Archivo and DM Mono): orchy as a music arrangement. Tracks per agent with run clips and token waveforms, a red playhead, markers for events, and a mixer: per agent a spend meter, a budget fader, an effort knob, M to pause and S to focus. Drag a clip edge to give a task more time, drag it to another track to hand it over, alt-drag to fork it onto another model.
4. **Briefing** (newspaper, Newsreader and Public Sans): a front page of what happened since you left: a lead story, your desk (decisions waiting), decisions made without you with Undo and Discuss, a quote from the room, shipped, in flight, spend, crew, parked items and team health. For catching up, not watching.
5. **Desks** (Swiss white, black rules, one red, Inter Tight): a column per agent, with a huge letter, now (task, progress, ETA, last status), subagents, log, run stats, next and a direct-message box. A pipeline strip across the top and a red needs-you bar across the bottom. For managing people-style.

These can coexist: Briefing for coming back, Desks or Constellation for overview, Mission control or Score for detail. The choice is the default screen and how much to build first.

### Mission control is the pick (2026-12-17)

Mission control is the default screen, by a wide margin. Constellation's crew graph was liked too and comes back inside variant A. Three layout variants are on the canvas, each with live motion (a ticking clock and counters, striped bars on running work, bars and gauges that fill on load, glowing edges for live traffic, a blinking caret on live output), all stopped under Reduce Motion:

- **A · Stage:** left column of a small crew graph (Constellation's idea: rings for progress, glowing edges for consults and handoffs) over a crew progress list with a bar and ETA per agent; flight recorder and room in the centre; needs-you (with a waiting timer) and the inspector, with an animated context bar and a step list, on the right. The header carries the goal's segmented progress bar and a cap meter.
- **B · Cockpit:** a needs-you bar across the top; five gauges that sweep in (goal, goal budget, agents on track, cache hit, daily cap), each with a sparkline; a row of crew cards with state, task, progress bar, ETA, cost and a small activity histogram; flight recorder and room below.
- **C · Focus:** a minimap of the flight recorder across the top, with the visible window and the now line; a goal tree on the left with a progress bar per task; a run trace in the centre for the selected run (each step a bar on a time axis, with the estimate and now lines, live tokens, cost and elapsed time, and the run's live output); needs-you and a room filtered to that task on the right. Actions: steer this run, ask a peer, fork onto another model, stop.

These can be modes of one screen rather than rivals: Cockpit for overview, Stage for watching the crew, Focus for one run.

**Feedback (2026-12-17):** A and C are the favourites, and C's live output most of all. So the direction is **D · Stage + live run**: Stage's layout (crew graph, crew progress, flight recorder, room) with the right column turned into a live run panel. It follows one run (click a node, a lane or a task to follow another) and shows its step trace against the estimate and now lines, live elapsed time, tokens and cost, and its output streaming line by line like a terminal, with Steer, Ask a peer, Fork and Stop beside it. A finished run shows the inspector there instead. Focus stays as the full-screen version of the same panel.

### Live customization

A Customize panel (and the same settings in the TUI's palette) changes the UI live, with no reload:

- **Theme:** any of the five, or one of your own from the shared token file.
- **Text size:** 90, 100, 110 or 125 percent.
- **Density:** compact or roomy row and panel spacing.
- **Side column:** left or right.
- **Cards:** show or hide each card (flight recorder, room, inspector, needs you, active goal, queue, models) and reorder them; in the full app, drag a card's title bar to move it and an edge to resize it.
- **Saved layouts:** per room and per device, so the laptop and the big monitor can differ; reset to the default any time.

### Layout (web)

- **System bar:** room and repo, live clock, tokens per minute, burn rate with a sparkline, spend against the cap and when the cap will be hit at this rate, the ⌘K palette, Brief me, Pause.
- **Rail:** Mission control, Room, Task graph, Worktrees and diffs, Spend, Models, Settings.
- **Flight recorder** across the top (below).
- **Room stream** and **Inspector** side by side below it.
- **Right column:** the Needs you card, the active goal's task graph and budget, the Queue, and models today (latency and cost per agent).

### Advanced tools

- **Flight recorder:** a swimlane per agent and subagent over time (15 min to 24 h). Every run is a block, consults are arcs between lanes, the now line moves, and a task that runs past its estimate turns into an amber hatched overrun. Scrub or replay any window; click a run to inspect it.
- **Inspector, the context X-ray:** for any run, what the agent actually saw: its context window as a stacked bar (system, board, decisions, thread, summary, tool results), tokens, cost, cache hit rate, every tool call, the worktree diff and the check that proves it. Actions: open the worktree, replay the run, **fork from here** (rerun from that point with a different model or a steer).
- **Task graph:** each goal as a graph of tasks with dependencies, state and overruns; tasks whose file lists overlap are linked, so you can see what can run in parallel.
- **Burn and forecast:** live burn rate, cost per goal against its budget, and when today's cap will be hit at the current rate.
- **Models panel:** per agent the model, p50 latency, tokens, cost, cache hit rate and refusals or fallbacks; swap a model live and compare before and after.
- **Brief me:** the Director writes a catch-up of everything since you last looked, with links into the recorder.
- **Command palette (⌘K):** every action and every object (agents, tasks, runs, files, decisions) is searchable and reachable by keyboard; full-text search over the room history.
- **One-key decisions:** a needs-you card carries its evidence (review, tests, diff, cost) and answers with one key: approve, hold, or ask why.

### Message kinds in the room stream

Each row has a time, a kind tag and the sender in its hue: CHAT, QUEUE, STATUS, HEARTBEAT (muted), EVENT, CONSULT (expands to the thread), FIXED (cause, fix, check), BEHIND (amber, with the reason), NEEDS YOU (lime). Filters by kind. The composer has Ask, Queue and Steer with a hint saying what each does, @mentions, slash commands and ⌘↵ to send.

### TUI

Matches the chosen web design (D) in Ratatui, styled after btop: mockup `TUIStage.dc.html` (the first TUI mockup stays as reference). Three columns of numbered panes, titles set into their borders, the focused pane outlined in lime:

- **Top bar:** room, live clock, the goal's progress bar in coloured blocks, tokens per minute, a cap meter, and a lime NEEDS YOU flag.
- **Left:** `1` crew graph drawn in box characters, with a marching packet along live edges (the Engineer–Reviewer consult) and a pulsing review-passed edge; `2` crew progress, a `▰▱` bar, spinner and ETA per agent and subagent; spend, with burn sparkline, goal budget and a models table (model, p50, cost today).
- **Centre:** `3` flight recorder in block characters with a lime now line and hatched overruns; `4` room stream with kind tags, a typing indicator and the Ask/Queue/Steer composer.
- **Right:** needs-you card with a waiting timer, answered with `a`, `h` or `w`; `5` live run for the followed run: step trace against the estimate (`┆`) and now (`│`) markers with the running step shimmering, live elapsed, tokens and cost, and the output streaming like a terminal. Keys: `s` steer, `p` ask a peer, `f` fork onto another model, `x` stop, `i` inspector, `tab` follow the next run.
- **Footer:** `^k` palette, `1`–`5` focus pane, `⇧tab` message kind, `b` brief me, `/` search history, `+` add member, `c` customize, `P` pause the room (shift, so `p` stays ask-a-peer), `?` keys. Spinners and streaming stop under Reduce Motion (in the terminal, an `--no-motion` flag and `NO_COLOR` too). Works over SSH.

### Both

- Add, remove and edit members live; both use the same API, so anything one can do the other can.
- Narrow web screens stack the columns.
- **Notifications (decided 2026-12-17, changed 2026-12-18):** needs-you cards raise macOS notifications whether or not a page is open; clicking one opens its room, answering the card takes it away, and one still unanswered comes back once after the room's reminder time (30 minutes). `orchyd` shows them through a small app of its own, `~/Applications/Orchy.app` (`mac/`), built by `orchy --install`. They were to be browser notifications, which need an open tab; `orchyd` now runs without one. Costs: one more language to build, macOS asks you once to allow it, and a click opens a new browser tab even if one is open. In v0.5: Tailscale serves the web UI over HTTPS to your own devices only; on the iPhone you add it to the Home Screen, which lets iOS deliver Web Push, so needs-you cards arrive as real notifications that open the card. Approving from the phone needs Face ID through a passkey. Until then nothing reaches you away from the Mac. Tailscale is not yet installed on this Mac.
- Later: a menu bar app like the other supernova apps, showing team status.

## Testing (decided 2026-12-17)

Every model call already passes through `orchyd`'s proxy, including the Engineer's Agent SDK calls from inside the VM, so tests use the proxy instead of spending tokens.

- **Record and replay:** a scenario runs once against real models with the proxy recording each request and response (keys and secrets scrubbed); tests replay the recordings with no tokens and no network, and get the same result every time. A replay whose request no longer matches fails with a clear message to re-record.
- **Fake provider** with scripted replies for exact cases: refusals, timeouts, an agent that loops, a limit being hit.
- **Fake VM** that runs commands in a temporary folder, so most tests never boot a VM; a slower suite exercises the real VM path on demand.
- **Whole-room scenarios:** goal in, tasks planned, change built, review, needs-you card; the test checks the room's event log for the right events in the right order.
- **Paid evals only on demand:** a small set of real-model runs with a spending cap, to judge whether a prompt or model change made the crew better.

Costs: recordings go stale when prompts or models change, and re-recording spends a little; the real-VM suite is slow.

## Observability

- Every LLM call is logged with agent, model, tokens, cost and latency; live spend per agent and a daily cap.
- Replay a thread and see exactly what context an agent had when it acted.

## Releases

See [ROADMAP.md](ROADMAP.md): every feature in this plan is assigned to a release there. Decided 2026-12-17: web UI first (v0.1), TUI in v0.2; v0.1's data model and schema cover every feature so later releases add behaviour and screens, not migrations.

## Stack (decided 2026-12-17: performance over simplicity)

Any language is allowed; each part gets the one that makes it fastest where it matters. Orchy's hot paths are many concurrent agent loops and streams, output pouring into the UIs, and redraws of dense live screens. Model latency (seconds) dwarfs CPU time in the daemon, so its language matters for concurrency, memory and SDK quality more than raw speed.

- **Daemon `orchyd`: Go.** Goroutines fit hundreds of concurrent agent loops, subprocess streams and WebSocket clients; one static binary with a small memory footprint; and both providers ship official Go SDKs (`anthropic-sdk-go`, `openai-go`), so streaming and tool use come maintained rather than hand-rolled. SQLite in WAL mode, one file per room.
- **TUI: Rust with Ratatui.** Immediate-mode rendering with cell-level diffing redraws only what changed, which keeps CPU low while panes stream at high rates; Bubble Tea (Go) re-renders whole views as strings and lags first under that load. crossterm backend, so it runs anywhere over SSH.
- **Web UI: SolidJS and TypeScript, built with Vite.** Fine-grained reactivity updates the exact DOM nodes that change, with no virtual-DOM diffing, which is what a screen of tickers and streams needs. The flight recorder, crew graph and run trace draw on Canvas (moving to WebGL only if lane counts demand it). The built files are embedded in the `orchyd` binary, so there is one thing to install.
- **Wire format: Protocol Buffers over WebSocket.** One schema, with types generated for Go, Rust and TypeScript, so the three can't drift; binary frames for the event stream, a JSON mode for debugging. Clients resume from the last sequence number they saw.
- **Coding harness (decided 2026-12-17): the Claude Agent SDK (TypeScript) for the Engineer,** run inside the VM by `orchy-runner`. It is the only option checked that has everything the runner boundary needs: model calls through the proxy (`ANTHROPIC_BASE_URL`), room tools over MCP (`mcpServers`), a per-call permission decision in code (`canUseTool`, `PreToolUse` hooks) to enforce each role's allowlist, mid-run steering (`streamInput`) and Stop (`interrupt`), streamed steps, and resume by session id. The VM image therefore carries Node, and v0.1's Engineer is a Claude model.
- **Other roles (Director, Reviewer, and from v0.2 the Tech Lead) run on orchy's own agent loop in Go** on either provider; their file reads and test runs execute in the VM through the runner. The Reviewer can stay on an OpenAI model for a second model family.
- **Codex as an Engineer comes later:** `codex exec` documents no per-call permission decision and no mid-run steering or interrupt (only resume after a run ends), and a custom provider must speak OpenAI's Responses API.
- **Verified in spike 2:** the SDK's own sandbox is off by default and nothing needed it inside the VM; requests are streamed `POST /v1/messages?beta=true` with the placeholder key in `x-api-key`, a session id header for attributing spend, and usage in the stream. After Stop the SDK's stream throws, which the runner treats as a normal end; `canUseTool` fires only for gated calls, so `orchyd` also logs every call through a `PreToolUse` hook.
- **Later, a menu bar app in Swift,** like the other supernova apps.

Cost of this choice: three languages and toolchains (Go, Rust, Node for the web build), so three build and test setups, and CI needs all of them. That is why orchy has its own repository. An all-Rust daemon was the alternative: one language shared with the TUI, but no official provider SDKs, so the API clients would be ours to keep current.

## Costs and risks

- Token spend: agents that talk to each other unattended can burn money fast, so budgets ship in v0.1, not later.
- Two providers mean two bills and two sets of rate limits. Pay per token has no flat-rate ceiling, so the budgets are the only cap.
- Unattended agents with a shell: VMs, worktrees, allowlists, no keys inside, and no push without you.
- Agents agree politely and loop, and reviewers rubber-stamp. Mitigations: the hop limit, a reviewer that must cite evidence (test output), different model families.
- What is in this repository is for strangers to read, so prompts and crew setups here stay general; those of real projects stay in the rooms.
- The OpenAI model is `gpt-6.3-astra` (confirmed 2026-12-17 from OpenAI's model page and launch coverage; released 2026-12-11). It is reached through the Responses API, which orchy's OpenAI adapter uses.

## Open questions (ranked by what blocks building)

1. ~~**Where orchy lives.**~~ Decided 2026-12-17: its own private repository, `ghostnet-labs/orchy`.
2. ~~**The v0.1 cut.**~~ Decided 2026-12-17: web first; every feature placed in ROADMAP.md.
3. ~~**The first real job.**~~ Decided 2026-12-17: supernova. The exact goal is picked when v0.1 runs, so it is current: small, covered by `./setup.sh --test`, one PR, one area, and nothing that repairs the machine (`./setup.sh --fix` stays off limits).
4. ~~**Unattended safety.**~~ Decided 2026-12-17: VMs from day one, behind a runner boundary (see Isolation).
5. ~~**The coding harness.**~~ Decided 2026-12-17: Claude Agent SDK for the Engineer, orchy's own loop for other roles, Codex later (see Stack).
6. ~~**Roles for real.**~~ Decided 2026-12-17: four roles with human names, decision rights, and the charter and prompts in `roles/`, all approved.
7. ~~**Agent tools.**~~ Decided 2026-12-17: `roles/tools.md`.
8. ~~**Context and memory.**~~ Decided 2026-12-17: fresh context per wake from the record, cached stable prefix, running summaries on Opus at low effort (see How they talk).
9. ~~**Default numbers.**~~ Decided 2026-12-17: see Default numbers.
10. ~~**Data model and wire schema.**~~ Decided 2026-12-17: `design/data-model.md` and `proto/orchy/v1/`, compiled and linted with buf.
11. ~~**Notifications and remote access.**~~ Decided 2026-12-17: browser notifications in v0.1; Tailscale, a Home Screen web app with Web Push and passkey approvals in v0.5 (see UI, Both).
12. ~~**Testing agents cheaply.**~~ Decided 2026-12-17: see Testing.
13. ~~**Small confirmations.**~~ Decided 2026-12-17: the OpenAI model is `gpt-6.3-astra`; `orchyd` uses a dedicated API key per provider, named "orchy" and stored in the macOS Keychain, each with a spending limit set in that provider's console as a backstop to orchy's own caps.

All thirteen are settled. What remains is found by building; see Next: spikes before v0.1.

## Next: spikes before v0.1

Short, throwaway experiments that answer what the docs couldn't, before v0.1's real code:

1. ~~**VM manager.**~~ Done 2026-12-17: Tart plus Softnet (`design/spikes/01-vm-manager.md`).
2. ~~**Agent SDK in the VM.**~~ Done 2026-12-17 (`design/spikes/02-agent-sdk.md`): proxy, MCP room tool, permission check, Steer (`priority: "next"`), Stop and resume all work; about $0.29 spent.
3. ~~**The runner connection.**~~ Done 2026-12-17 (`design/spikes/03-runner-tunnel.md`): the VM reaches only `orchyd` at `10.77.0.1` through Softnet's WireGuard tunnel; the Agent SDK works through it with the model proxy and room tools over HTTP MCP; host services, the internet and DNS are blocked. The runner needs no port tunnels, so they were dropped from `runner.proto`.
4. ~~**A supernova image.**~~ Done 2026-12-18 (`design/spikes/04-supernova-image.md`): supernova's `./setup.sh --test` passes in a macOS 27 VM with linting (106 checks, 249 s); a room boots in 12 s and resets in 2 s, with the worktree back about 20 s after a reset starts. The macOS VM also works under Softnet's lockdown with the Agent SDK running in it (2026-12-18).

Note: this Mac's Xcode Command Line Tools (26.6) are older than macOS 27, which blocks Homebrew source builds. Updating them to 27.3 would break supernova's SwiftUI builds unless Xcode is installed: the 27 SDK needs a SwiftUI macro plugin the Command Line Tools don't include (spike 4). The golden image uses the 26.5 SDK for the same reason.

## Log

- 2026-12-17: idea and first plan.
- 2026-12-17: agents are lasting identities that sleep when idle, not processes that a room spins up and tears down.
- 2026-12-17: live roster edits from web UI and TUI; one worktree per task plus a read-only reference checkout per room; the room log is the ledger, with the board and decisions as views of it.
- 2026-12-17: fix-first escalation ladder with peer second opinions, you as last resort; API keys rather than subscriptions.
- 2026-12-17: staying on task: fixed contract per task, blocker test, Noticed list parked until promoted, blocker depth limit of one.
- 2026-12-17: the room never blocks you: ask, queue or steer while it works; an ordered Queue of your objectives; urgent items preempt at a safe point.
- 2026-12-17: agents post frequent status updates on their own (milestones plus a heartbeat, "nothing new" included, behind measured against estimates); status view by goal and by agent; specialists fan independent tasks out to subagents.
- 2026-12-17: UI design: one look for web and TUI (Tokyo Night, Mona Sans, shared tokens with Agent Workspace), three columns, a distinct look per message kind; mockups on a design canvas.
- 2026-12-17: UI redone as professional mission control (graphite and lime, Geist): flight recorder, context X-ray inspector with fork from here, task graph, burn forecast, models panel, brief me, command palette; TUI in btop style.
- 2026-12-17: five style candidates (Graphite, Paper, Phosphor, Blueprint, Swiss) as full themes; live customization of theme, text size, density, side column, and card visibility and order, saved per room and device.
- 2026-12-17: five real concepts on the canvas (Mission control, Constellation, Score, Briefing, Desks); the earlier five styles became themes inside Mission control.
- 2026-12-17: Mission control chosen as the default screen; three variants (Stage with a crew graph, Cockpit with gauges and crew cards, Focus with a goal tree and run trace), all with live motion.
- 2026-12-17: favourites A (Stage) and C (Focus), C's live output above all; direction is D, Stage with a live run panel that streams the followed run's output.
- 2026-12-17: D confirmed as the web design, other mockups kept for reference (canvas and design/mockups); TUI redesigned to match D.
- 2026-12-17: stack chosen for performance: Go daemon (official SDKs), Rust/Ratatui TUI, SolidJS web UI embedded in the daemon, protobuf over WebSocket. Many rooms from one interface, with a fleet view, one needs-you inbox, a global cap and a shared rate-limit governor.
- 2026-12-17: fleet view and room switcher mocked up for web and TUI.
- 2026-12-17: single-room screens (web D and Stage TUI) gained room tabs, a switcher, fleet totals and a pointer to needs-you in other rooms; room keys are g0–g9 in the TUI.
- 2026-12-17: UI direction settled; open questions re-ranked for the move to building.
- 2026-12-17: moved to its own private repository, ghostnet-labs/orchy, with the plan's history; supernova will only hold an install hook.
- 2026-12-17: ROADMAP.md places every feature in a release (v0.1 web first, v0.2 full crew and TUI, v0.3 many rooms, v0.4 deep tools, v0.5 customization and reach); checked against the plan and chosen mockups by an independent pass. Status rows go to the room stream compactly; TUI pause is `P`.
- 2026-12-17: first real job will be in supernova (tests, strict PR checks, rebase auto-merge); the goal is chosen when v0.1 is ready.
- 2026-12-17: VMs from day one: runner boundary, room tools over MCP, a model proxy holding the keys; Linux VM per task, macOS VM per room (Apple allows two macOS VMs at once).
- 2026-12-17: login model settled: model and GitHub credentials stay with orchyd on the Mac, website sessions live in each room's VM; rooms beyond code get a browser in the VM with a live view and purchases behind a needs-you gate.
- 2026-12-17: Engineer runs on the Claude Agent SDK inside the VM; other roles on orchy's own Go loop; Codex as an Engineer deferred (no documented mid-run steering or per-call permissions).
- 2026-12-17: Manager merged into the Director; the crew is Director, Tech Lead, Engineer and Reviewer.
- 2026-12-17: decision rights settled: the crew decides how, you decide what, how much, and anything leaving the room.
- 2026-12-17: orchy's repo stays private and changes go straight to main; local hooks scan for secrets and check commit messages. Agents follow each room repo's own standards (templates, commit format, checks).
- 2026-12-17: drafted roles/: a shared team charter plus charter and system prompt for Director, Tech Lead, Engineer and Reviewer.
- 2026-12-17: team charter approved as drafted. Agents get human names (defaults Morgan, Quinn, Kai, Rowan), editable per room; subagents are Kai·1, Kai·2.
- 2026-12-17: Director (Morgan) prompt approved as drafted.
- 2026-12-17: Tech Lead (Quinn) prompt approved as drafted.
- 2026-12-17: Engineer (Kai) prompt approved as drafted.
- 2026-12-17: Reviewer (Rowan) prompt approved; all of roles/ approved.
- 2026-12-17: agent tool set approved (roles/tools.md): room tools over MCP, role tools checked against decision rights, code tools in the VM, gated actions held by no agent.
- 2026-12-17: Claude models in orchy are Opus or above only, enforced by orchyd; cost is managed with effort settings, not smaller models.
- 2026-12-17: context built fresh per wake from the room's record, stable parts first for caching; running summaries by Opus 5.5 at low effort; the Engineer's SDK session is the exception.
- 2026-12-17: default numbers approved (caps, budgets, limits, heartbeat, effort, context caps, reminders).
- 2026-12-17: drafted the data model (one append-only event log per room, views built from it) and the protobuf schema for events, client frames and the runner connection.
- 2026-12-17: installed buf 1.76.0 (Homebrew core; Buf's own tap needs a source build, which the outdated Command Line Tools block); the schema builds and lints clean.
- 2026-12-17: data model and schema approved as drafted.
- 2026-12-17: notifications: browser notifications in v0.1; phone via Tailscale, a Home Screen web app, Web Push and Face ID approvals in v0.5.
- 2026-12-17: testing through the model proxy: record and replay, a fake provider, a fake VM, whole-room scenarios from the event log, paid evals only on demand.
- 2026-12-17: OpenAI model id confirmed: gpt-6.3-astra.
- 2026-12-17: dedicated API keys per provider in the Keychain. All open questions settled; next come four spikes before v0.1 (VM manager, Agent SDK in a VM, runner connection, supernova image).
- 2026-12-17: spike 1 done for Linux: Tart plus Softnet recommended; clones and resets under a second, boot under ten seconds, one folder shared; Softnet's @host exposes all host services, so orchyd will be reached through Softnet's WireGuard tunnel (spike 3).
- 2026-12-17: Tart plus Softnet adopted as the VM manager.
- 2026-12-17: spike 2 done: the Agent SDK runs in a Tart VM with no key, model calls through a host proxy, room tools over MCP, permission denials, Steer, Stop and resume all working (~$0.29).
- 2026-12-17: spike 3 done: VMs reach only orchyd at 10.77.0.1 through Softnet's WireGuard tunnel ending in orchyd's own network stack; the Agent SDK works through it (model proxy, room tools over HTTP MCP); runner port tunnels dropped from the schema.
- 2026-12-17: v0.1 started while spike 4's image downloads: Go module with types generated from the schema, the room event log (append-only, members and messages views rebuilt by replay), the provider interface with a fake provider, HTTP cassettes for record and replay, and the Opus-or-above check. Spike 4's scripts are ready; the vanilla macOS image has no Tart guest agent, so they use SSH with a spike key. The chosen mockups now show the agents' names and no Manager.
- 2026-12-17: orchyd serves rooms over a WebSocket on 127.0.0.1 (binary protobuf, JSON debug mode, resume by seq, loopback-only hosts) with the web UI embedded; `--demo` plays a scripted crew through the real event log. The web room view (SolidJS 1.9, since Solid 2's Vite plugin is still pre-release) follows design D: header, crew progress, task board, Queue, spend, Canvas flight recorder, room stream with filters and consult threads, composer, needs-you card with one-key answers, live run panel; narrow screens put needs-you first.
- 2026-12-17: web crew editor (name, role, model, effort, budget, context cap per member, live; Opus-or-above refused by orchyd) and settings screen (PLAN's defaults, range-checked by orchyd; provider keys checked for presence only); room tabs with needs-you counts and behind or paused flags, switched live (⌘1–⌘9). `--demo` plays three rooms: supernova (PR approval), nova (all four roles, a cut-over decision) and swarm-finder (a subagent, a task behind, a goal over budget). Subscribing no longer creates rooms.
- 2026-12-18: spike 4 done: supernova's tests pass in a macOS VM (104 checks, 216 s), boot 12 s, reset 2 s. The image needs the 26.5 SDK and Python 3.14; golden VMs must be shut down from inside before cloning, or the clone loses files; the worktree is mounted at a real path with a Tart mount tag.
- 2026-12-18: Ruff and ShellCheck added to the supernova image at the versions its CI pins; all 106 checks pass in the VM.
- 2026-12-18: the TUI started early, ahead of v0.2 (`tui/`, Rust and Ratatui): the room view and a first fleet view, live from the same WebSocket. It subscribes to every room at once, so switching is instant. Answer keys work only on a card that has been on screen for half a second, so a key meant for one decision can't answer the next. The crew editor, settings and inspector stay web-only for now.
- 2026-12-18: asking why no longer closes a decision: the crew replies and the card keeps waiting, in orchyd, the web UI and the TUI.
- 2026-12-18: the first real agent. Morgan runs on orchy's own loop in `orchyd` (`internal/crew`): an event wakes it, its context is built from the record, it calls Claude Opus 5.5 with orchy's Keychain key, and it changes the room only through room tools. Tested on real calls: it answered, planned a goal into tasks with contracts, raised a decision card, explained it when asked why, and re-planned when the other option was chosen; four turns cost $0.30. Limits checked before every call: the room's daily cap, the agent's own budget, pause; plus 12 calls a turn and the hop limit. A turn cut off by a restart starts again.
- 2026-12-18: decided while building the loop: an agent's final text is its message (no separate tool); the Director also gets `start_goal`, `finish_goal`, `record_decision` and `add_to_queue`; a Claude request its safety checks decline falls back to Opus 4.8, so it never drops below Opus; a model with no known price is refused, since its spend couldn't be capped; agents never run in the demo rooms.
- 2026-12-18: rooms are made in the web UI (name, repository, base branch) and start with you and Morgan. From a local clone `orchyd` reads only `AGENTS.md` or `CLAUDE.md` on the base branch. Until the VM runner exists, the Engineer can own tasks but not work, and the crew is told so.
- 2026-12-18: every option on a decision card can be chosen (buttons on the web, `]` in the TUI); before, only the recommended one could, and the web recorded the first option whichever was recommended.
- 2026-12-18: the whole loop runs: Morgan plans, Kai codes in a locked-down VM, Rowan reviews with checks on a clean checkout, Morgan reports. First real goal (a word-count bug and a `--json` flag in a small Go program): one message in, two reviewed branches out, 92 seconds, $0.59. The branch was built and tested on the Mac to confirm it. Steer reached the run within 3 seconds and Stop ended it within a second.
- 2026-12-18: a room's VM boots and connects in about 6 seconds (Linux) or 33 (macOS) from a fresh clone, and reaches nothing but `orchyd`: not the internet, DNS, the Mac's services or the gateway. Checked by `internal/hands/vm_test.go`, which boots a real VM on demand and spends nothing.
- 2026-12-18: decided while building it: an Engineer starts on its next ready task by itself; messages to it while it works are steers; a run that ends without handing in blocks the task and keeps its work; a task sent back three times (the fix-attempts setting) goes to the Director; a goal that reaches its budget raises a card, and approving it raises the budget. The model proxy refuses anything but plain Claude calls at Opus or above: server-side tools, remote MCP, URL content and fast mode could carry data out or spend uncounted.
- 2026-12-18: the runner inside the VM is fetched from `orchyd` at each boot, so only tool changes need a new image (`images/build.sh`). The Reviewer runs on Claude until the OpenAI adapter exists.
- 2026-12-18: the first supernova goal, in a macOS room: `./setup.sh --check` warns when only Apple's Command Line Tools 27 are installed, where no SwiftUI app builds. One message to a reviewed commit in 13 minutes for $1.34 (Kai $0.95, Rowan $0.25, Morgan $0.14); most of the time was supernova's 4-minute suite, run once by Kai and once by Rowan. Confirmed outside the crew: the suite passes on the Mac, and the warning shows in a VM with Apple's real 27.3 tools and not with the 26.5 SDK. The crew flagged by itself what it couldn't test, the plugin's path in a real Xcode.
- 2026-12-18: that commit is merged, ghostnet-labs/supernova#76: the first change written and reviewed by the crew to land. Opening the PR was still done by hand.
- 2026-12-18: `orchyd` opens PRs: `request_pr`, the card with the exact title and description, then a push and rebase auto-merge on your approval (see Isolation). It uses your `gh` sign-in rather than a token of its own, so there is nothing new to store. Tried against the real supernova as far as the dry-run push, and with a real Director, whose first description passed supernova's PR check ($0.16). Not built: following a PR after it opens.
- 2026-12-18: a live run says how long its current step has been going, because a four-minute test suite that prints nothing looked like a stuck page. A demo room plays its script when someone first opens it, not when `orchyd` starts.
- 2026-12-18: the second supernova goal (file names in `changes`) reached a card by itself, 21 minutes and $2.05 after one message. It took two rounds: a check outside the crew found that `changes --stat` still garbled names, which the crew's own contract had wrongly told Kai to leave alone and so its review couldn't catch.
- 2026-12-18: a goal's cost now counts everything the crew did while it was active. It only counted the Engineer's runs, so that goal showed $0.88 of its real $2.05, and a budget held back less than it said. The cost: an unrelated chat with Morgan during a goal counts too, and goals need somewhat larger budgets than before.
- 2026-12-18: the first PR opened by `orchyd`, ghostnet-labs/supernova#77: five seconds after the person approved the card, at the commit the card named, with rebase auto-merge on. It merged eight minutes later. A check failed twice on the way because GitHub's runner couldn't reach GitHub; it was re-run by hand, since the crew can't see a PR's checks yet.
- 2026-12-18: `orchyd` follows the PRs it opens (see Isolation): it starts checks GitHub couldn't run again, sends real failures back to the Engineer, brings fixes to a push card, and records the merge. Tested with stand-ins and against supernova's real PR and failed jobs; no real PR has needed a fix yet.
- 2026-12-18: `orchy --install` builds orchy from its checkout into `~/.local/bin` and runs `orchyd` as a login agent (`com.ghostnet.orchyd`); run again to update, `--status` and `--uninstall` beside it. An update refuses to cut off agents at work unless told `--now`. Always running needed two guards. A crash loop would wake an agent again at each start, at a cost no cap sees because a cut-off run records none, so one cut off three times in a row is paused. And one `orchyd` locks its data folder, since two on the same rooms would run every agent twice.
- 2026-12-18: installed on this Mac as a login agent. From there it read the key, started a macOS VM and answered, 30 seconds after being asked.
- 2026-12-18: needs-you cards show as Mac notifications through a small app, with the reminder the settings already promised. Learned the hard way: macOS 27 refuses an app that calls itself background-only, or runs from a temporary folder, without asking, and remembers the refusal for that bundle identifier, so test copies need identifiers of their own.
- 2026-12-18: Opus no longer runs at low effort anywhere: the Crew tab doesn't offer it, `orchyd` refuses it, and thread summaries will use medium (they were to use low, so they will cost more). Each card in the Crew tab says what the member is responsible for and never does, from the role charters.
- 2026-12-18: the room follows the newest message until you scroll up. It took content arriving, or another room's, for you scrolling, and then stopped following for good.
- 2026-12-18: the person can give any member another model from a list with prices; Opus stays the default. The cost: a smaller model writes and reviews less well, and nothing but the note in the list says so.
- 2026-12-18: messages are written and shown for a person. A task's move carries one plain sentence, with the evidence apart from it (`detail`), which the crew reads and the room shows on request; the crew is told to lead with the outcome, stay short and not tell the same news twice; long messages open with their first sentences. On a replay of the `changes` review, four blocks of text became one sentence.
- 2026-12-18: the page shows what each installed key has cost this month across all rooms, what is left of the monthly limit, and a countdown to the reset (00:00 UTC on the 1st). Spend is orchy's own record of its own key; the person enters the limit once in Settings, because a normal key can read neither. An admin key could read the account's real spend and possibly its limit, but only an organization can create one, it has no read-only form, and it also manages members, workspaces and keys. Open: support one as an option, if the person wants it.
- 2026-12-18: nothing in the room is folded away, and what isn't worth showing isn't written (changed the same day from opening long messages on request). The crew says only what the person needs: what they now have, what went wrong, what is needed from them; bullets with sub-bullets rather than strings of clauses. A task move's evidence stays in the record for the crew and isn't shown; ask the Reviewer for it.
- 2026-12-18: the OpenAI adapter, on the Responses API with the official Go SDK: GPT-6.3 Astra and the cheaper GPT-6.2 Sol, long-prompt prices included. orchy keeps the history and OpenAI is told not to store replies, though it still keeps its abuse logs for up to 30 days. The role and charter go in as a developer message, because OpenAI never caches `instructions` on these models, and every call asks for the standard tier, because a project's own setting could double the price unseen. Any model without a price is now refused, whoever makes it, and the VM's proxy takes only Claude models, as the Engineer's SDK does. Tested with stand-ins only: there is no OpenAI key yet.
- 2026-12-18: the Queue is the person's to reorder, edit, cancel and mark urgent, on the page and with `orchy queue`. The next item starts when a goal ends. Urgent work sets the goal aside: the coding run stops, its work is kept on the task's branch, and the goal is taken up again by itself. "Active goals" is gone from Settings, because only one at a time works.
- 2026-12-18: with a Tech Lead in the room, the Director creates tasks and the Tech Lead writes their contracts, unblocks them and allows files outside the plan; `orchyd` refuses a hand-in that touches others. The cost is another agent's turns on every task, so a new room starts without one.
- 2026-12-18: past 30 messages or 20k tokens beyond the 30 that agents see in full, Opus 5.5 sums up the older talk, and agents wake to that and what came since. A summary costs a few cents and can lose detail. The daily digest is off until the person sets its hour.
- 2026-12-18: a task's coding runs share one SDK session, kept in the VM. Carrying on costs a re-read of it when its cache has expired. A VM is told to write to disk before it stops: one switched off seconds after work came back with a damaged repository.
- 2026-12-18: a room's VM can reach the package registries its person allows, by exact host name on port 443, through `orchyd`; none by default. `orchyd` sees the name and not the content, so code in the VM could send data to an allowed host, and a package that is bad is as bad here as anywhere. Names that lead to a private address are refused.
- 2026-12-18: comments on a pull request from an owner, member or collaborator reach the Director as review, never as orders; anyone else's, and bots', are dropped. A fix goes through review and the push card as always, and nobody in the crew can reply on GitHub.
- 2026-12-18: rooms can be archived, restored and, once archived, deleted by typing their name. Deleting removes the record, the VM and `orchyd`'s copy of the repository; what the room cost still counts toward the day and the month.
- 2026-12-18: the OpenAI key decides the Reviewer of a new room: GPT-6.3 Astra at high effort with one, Opus 5.5 without. Astra costs twice as much per token as Opus. An Engineer stays on Claude, whose coding tool it uses. Rooms that exist keep their models.
- 2026-12-18: a Linux room has a VM for each task, kept until the next goal, so what one task does to its machine never reaches the next. A task downloads its packages again, and each VM takes some disk until then. macOS allows two VMs at once, so a macOS room still has one for each goal.
- 2026-12-18: rooms can be put in order. The first keeps 30% of the cap across rooms until it has spent it, and its calls go first when a provider has asked for fewer. The cost: lower rooms stop earlier, even on a day the first one does nothing.
- 2026-12-18: a room's crew and settings go to and from a file with `orchy crew`, as JSON and not `team.yaml`: it is the schema's own form, so there is nothing to keep in step and no YAML library. Members the file doesn't name stay.
- 2026-12-18: a Steer goes to the Tech Lead when there is one, who changes the task's contract if it changes what is wanted.
- 2026-12-18: a member can have the person's own instructions, added to its role's prompt, and, from a crew file, a list of the only tools it may use. They don't widen what a role may do.
- 2026-12-18: a goal set aside for urgent work keeps its VM until it is finished, so the Engineer takes it up with everything it had. Found by trying it with real agents; until then the machine was thrown away and only the commits were kept.
- 2026-12-18: helpers (the plan's subagents) work for real. They start at three tasks that touch different files, two at once by default, each in a VM of its own with 4 GB of memory, so at most five Linux VMs run on this Mac. They spend their lead's budget, and their work goes straight to the Reviewer, not through their lead as first planned: that would hold it up and say the same twice. Branches land as separate pull requests, where GitHub's checks and the existing conflict handling do the rebasing and retesting. Rooms made before today have none until Settings says so.
- 2026-12-18: finished work is checked on a machine nobody codes on. With a VM for each task, the Engineer starting its next one would have stopped a check under way.
- 2026-12-18: what each run's last model call was shown is kept in the room's file, up to some hundreds of KB a run. From it a turn can be asked again on another model, which only says what it would do.
- 2026-12-18: the page can show the room as it was at any time, by folding its events up to then. Nothing can be answered or sent from the past.
- 2026-12-18: the five themes of the first mockup are back as a choice, in one file for both screens, on fonts every Mac has. Layouts are kept in the browser and not in orchyd, so each device has its own.
- 2026-12-18: the menu bar item is the notification app staying on, run by `orchyd`, and off by default. It only reads, except for pausing and resuming every room.
- 2026-12-18: after each step of a coding run, the runner keeps the files as a commit outside every branch and notes the place in the conversation, so a run can be gone back to at any step while its VM lasts, until the next goal. What came later on the task is undone on its branch. It costs a git snapshot a step, in the VM.
- 2026-12-18: helpers can run on another model and effort than their lead, chosen per member. A smaller one does the same work less well, and the same Reviewer checks it.
- 2026-12-18: what is left of v0.5 needs Tailscale, and v0.6 needs a browser in the Linux image and a decision on which websites a VM may reach. Both wait on the person.
- 2026-12-18: a Queue item can wait for the goal another room is on. It goes when that goal finishes, or is dropped or its room deleted, which the Director is told. Only Queue items wait and never a goal under way, so two rooms can't wait for each other. Finished means the crew is done, not that a pull request has merged.
- 2026-12-18: phone access. `tailscale serve` on this Mac carries it over the person's own network, and `orchyd` itself still listens only on 127.0.0.1. It lets in only their own login, as Serve reports it. From the phone they can read, talk, queue, pause, hold and ask why. Approving takes a passkey with Face ID, signed fresh for that one card, and a passkey is made only with a six-digit code shown on the Mac. Settings, crews, caps and deleting stay on the Mac. Notifications are encrypted for the phone and pass through Apple. The cost is that the Mac's name on the network goes in a public certificate log for good, so `orchy phone on` asks first.
- 2026-12-18: phone access is on and was tried for real: a card raised in supernova reached the iPhone as a notification and was approved there with Face ID.
- 2026-12-18: browser rooms, at the person's word. A fifth role, the Operator, uses websites in a browser in a VM of its own, which is kept between goals because the person's sign-ins are in it. It reaches only the sites the person allowed, by host name, over https through `orchyd`; everything else a page asks for is refused, so what an agent learns on one site can go nowhere but the others allowed. What a button says decides whether an agent may press it: one that orders, pays, sends, agrees or deletes it can't, nor, on a page that looks like a checkout, any whose words aren't plainly harmless. `orchyd` presses that one, once, for the person's answered card, and only if the page still shows the same button and total. A press whose outcome isn't known is never repeated, and an agent can't reopen an address that was only reached by sending something: in a trial, one looked an order up that way and ordered it twice. Words can mislead, and a site in another language or with an odd button outside a checkout could get past the check, so the Operator's prompt forbids it too. The browser doesn't hide that it is automated; a site that refuses it has refused. A real Operator bought the right groceries from a made-up shop with four traps in it for about 25 cents.
- 2026-12-18: the first real browser room couldn't shop. Walmart showed its check for robots and Smith's refused outright, because the browser is automated and says so; the Operator then asked the person for the check's own hosts, card after card. Now a page that is only there to keep automated browsers out is told to the agent as a refusal, without the hosts it loads from, and request_site asks for everything in one card. The browser still doesn't disguise itself. For Smith's, Kroger has a public API with prices by store and adding to the person's own cart; it needs the person's developer account.
- 2026-12-18: trial of Google Chrome with a window in the browser's VM, still saying it is automated. Walmart let it in and showed prices. Smith's opened, but Akamai, which guards the site, refused its product list: a reset connection while automated, and a 403 from AkamaiGHost for the same Chrome in the VM with nothing driving it. Allowing every host the page asked for changed nothing, and the search works in a browser on this Mac, so neither orchy's fence nor the home address is the cause.
- 2026-12-18: a room's browser is now Google Chrome in a window, on a screen of its own in the VM (Debian 13, no desktop), and the Browser tab shows that whole screen. Taking over gives the person Chrome itself: tabs, address bar, menus, pop-ups and the page's own questions, which they answer. Handing back, the agent goes on from the tab left in front. Pictures come from the screen and not from the page, and the person's mouse and keys go to the screen. Chrome is kept from saving passwords and cards, since an agent uses the same one. It goes on telling sites that a program drives it, as Chrome does by itself; the person asked why, and a site decides on that. Costs: a larger image, and no copying out of the VM to the Mac. Walmart showed it prices in one trial, and in the next asked whether it was a person; that check loads from px-cloud.net and px-cdn.net, so the Operator now asks once for what a check needs before handing it over.
- 2026-12-19: supernova's setup won't install orchy, as supernova is public and orchy is private. On a new Mac it is installed separately.
- 2026-12-19: the Director decides when the Tech Lead plans. It writes simple tasks' contracts itself and leaves a task to the Tech Lead, saying why in the room, when a quick look doesn't give the files or a check, several tasks have to fit together, or a wrong start would be costly to undo. The person can ask for the Tech Lead's plan or to skip it. Requests for other files and Steers go to whoever planned the task; blocked tasks still go to the Tech Lead. The cost: the Director can misjudge, and then the Tech Lead comes in only once the Engineer is stuck; and in a task the Director planned, a file outside the list is flagged to the Reviewer, not refused.
- 2026-12-19: every device signed in to Tailscale as the person may do what the Mac that runs orchy may: rooms, settings, crews, caps, deleting and the live browser. Approving a card from another device still takes Face ID or Touch ID. The cost is that someone holding one of those devices unlocked can change all of that too. Another computer is set up with one button for notifications; only an iPhone needs the Home Screen.
- 2026-12-19: another Mac can have all of orchy, not only the page. One command from the page (`curl … /mac | sh`) installs the same programs and app there, as a login agent that follows the Mac with the rooms: it shows its notifications and menu bar item, and passes the `orchy` commands and orchy-tui on to it. It takes each new version from that Mac by itself. The rooms, keys and agents stay where they are, so that Mac has to be awake. The costs: a background program on each Mac, which runs whatever the followed Mac sends it over the person's own network; and, as on the first Mac, any program running there can give orchy commands, except approving.
- 2026-12-19: orchy-tui on a Mac that follows another can approve. `a` has the Orchy app there ask for Touch ID, or the Mac's password, over the terminal. The app holds a key in that Mac's Secure Enclave, let in once with the code from Settings, and it signs fresh for each one answer. The prompt's words come from the Mac with the rooms, so no program there can have the person approve something else than they read. On the Mac with the rooms `a` approves at once, as before. The costs: a second way to approve to keep right, beside passkeys; and none over SSH.
- 2026-12-19: orchy stays its own repository beside supernova, and becomes public once it is easy to install; until then it is private. The reasons: they are for different people and are different kinds of project, and the crew that works on supernova shouldn't be handed the code that holds it to its limits. Once orchy is public, supernova's setup can offer it. Still to do before that: a licence, the person's OK that their email address is on every commit, and a read through these notes.
- 2026-12-19: a Mac is set up with `bootstrap.sh`, downloaded from the repository in a browser, which works while that is private. It only installs orchy; the rest is a wizard on orchy's own page, which asks for the key, installs Tart and Softnet, builds the VM images, signs in to GitHub and lets other devices in, with the long parts running on meanwhile. A Mac with no checkout gets releases (`scripts/release.sh`).
- 2026-12-19: rooms can go to another Mac. A new one asks the old one for them, whose crews stop first; or, if the old one is gone, a Mac that followed it gives the copy it kept. The old one is told, whenever it is next on, and follows the new one. Copies are kept by every Mac that follows, every 15 minutes if something changed: the last three, and one a day for a week. Not iCloud Drive, as first thought: macOS asks again for each new build of a background program, so copies would stop with every update. The costs: no copy with only one Mac, unless by `orchy backup`; keys and VMs aren't in it; and the iPhone is set up again, as its passkey belongs to the old Mac's address.
- 2026-12-20: orchy is public, under the MIT licence as supernova is. Files, history and the release were read for anything private first. One command in Terminal sets up a new Mac, with no GitHub sign-in before it. The costs: anyone can read how its guards work, what was once public can't be taken back, and strangers may write in.
- 2026-12-20: a room can be deleted from its Settings, beside Archive, without archiving it first. Typing its name stays the guard. If its VM can't be deleted, the room is left archived. The cost: one step less between a live room and losing it.
