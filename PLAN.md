# Orchy: plan

How orchy is meant to work, and why. Read the section you are about to change. [LOG.md](LOG.md) has each decision in order, and [ROADMAP.md](ROADMAP.md) what is built. A date beside a heading is when that was decided. When a decision changes, change it here and add a line to the log.

## The idea

A standing team of AI agents. Each has a role and its own model, and you are a member too. The team coordinates work in a shared space and keeps running when the UI is closed.

## Decided

- Name: orchy, in its own repository, `ghostnet-labs/orchy`, beside supernova.
- About five agent roles plus the user per room; one interface runs many rooms (see Rooms).
- Each agent has its own model, from any provider (Anthropic, OpenAI, ...).
- Agents run as a background service, so closing the chat doesn't stop them.
- Add, remove and change team members live, from the web UI or a TUI, with no restart.
- Agents fix what breaks themselves and ask peers before they ask you; you are the last resort (see below).
- Pay per token with API keys (Anthropic and OpenAI), or have Claude run on your own Claude plan (changed 2026-12-28; see "On your Claude plan"). Off until you choose it.
- **Claude Opus is the default model, and the person can choose another** for any member in the Crew tab: Fable, Sonnet or Haiku (changed 2026-12-18; smaller models used to be refused). The Director starts on Sonnet, at high effort (your choice, 2026-12-21). Opus is offered at medium effort and above, Sonnet at high and above. orchy never picks a smaller one by itself: background jobs such as summaries stay on Opus, and a VM can't use a smaller model than its agent was given. `orchyd` refuses only models it has no price for.

## This repository's workflow (decided 2026-12-17, changed 2026-12-20)

Changes go straight to `main`, without pull requests, as one person works here with their agents. GitHub lets only the owner change `main`, by push or by merge: not others with write access, nor the apps installed in the organization. It lets nobody rewrite or delete it, and refuses pushes with a secret in them. Local hooks check every commit: `gitleaks` for secrets, `.local/denylist` for private terms, and `commit-msg` for supernova's commit format. See `AGENTS.md`. The cost: nothing on GitHub's side stops a change that breaks orchy, so the checks in `AGENTS.md` are the only guard; a release is made by hand, after them.

**Later: pull requests (wanted, no date; 2026-12-22).** Every change, the owner's and their agents' too, then goes through a pull request that merges by rebase once its checks pass, so a mistake is caught before it reaches `main`. Pushing straight to `main` stays until then, because it is faster while one person builds quickly. Good moments to switch: someone else contributes, orchy is worked on from several computers, or `main` breaks often. It takes a ruleset that requires the pull request and its checks, the commit rules in `AGENTS.md`, and whatever pushes fixes to `main` by itself. The cost: each change waits a few minutes for its checks.

## Architecture (proposed)

- **One daemon, `orchyd`**, run by launchd as a login agent with KeepAlive. It owns the message bus, the store, the scheduler and every agent loop. The agents are async workers inside it, not five separate services: they spend nearly all their time idle or waiting on an LLM call, and one process gives one place for budgets, logs and the kill switch. The exception is real coding work: the Engineer starts a coding harness (Claude Agent SDK or Codex CLI) as a subprocess in a git worktree.
- **Store: SQLite (WAL), one database file per room.** The folder is the list of rooms. Per room: members, channels, messages, tasks, task events, runs (one row per LLM call: agent, model, tokens, cost, latency) and decisions. A file per room keeps rooms isolated and easy to archive, move or delete.
- **API: HTTP + WebSocket on 127.0.0.1.** The web UI and the `orchy` CLI are both clients; neither has to be open for the team to work.
- **Provider adapters:** a thin layer per provider (official Anthropic and OpenAI SDKs) behind one interface: messages and tools in, reply, tool calls and usage out.
- **Roster lives in the store.** Per member: a human name, role, model id, effort, prompt, tool allowlist, budget. The web UI, TUI and CLI change it live through the API; the next call an agent makes uses its new settings. A crew goes to and from a JSON file with `orchy crew`, so it can be versioned or copied.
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
| Director | Owns goals with you, turns your asks into objectives, breaks them into tasks and assigns them, chases blocked work, runs the Queue, the standup and digest, triages the Noticed list, and makes the calls below your gates. The only agent that messages you unprompted; never does long work itself | Claude Sonnet 5.6, high effort |
| Tech Lead | Plans the tasks the Director finds hard, writes their acceptance criteria, unblocks the Engineer | OpenAI model of your choice |
| Engineer | Writes code in a worktree through a coding harness, on a branch | Claude Opus 5.6 |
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
- **Context per agent (decided 2026-12-17):** every wake builds the agent's context fresh from the room's record instead of carrying one growing conversation. In order, most stable first so prompt caching covers it: (1) the team charter, the role prompt and the tool list; (2) the repository: what is at the top of it, how its README starts, and its `AGENTS.md`; the room's decisions; (3) the board; (4) the agent's own notes, capped and kept tidy by the agent; (5) a running summary of each thread it is in, plus the most recent messages in full; (6) the reason it woke. Each role has a context cap per wake, smaller for the Director so it stays quick. A turn, or a coding run, that outgrows its limit is summed up and goes on (2026-12-21); the numbers are in `compactAt`, `internal/crew/prompt.go`. Anything older comes from `search_history`.
- **Running summaries** are written by Claude Opus 5.6 at medium effort when a thread passes a size threshold, and stored in the room's record so they can be rebuilt. Summaries can drop detail; `search_history` is the backstop.
- **The Engineer's coding run is the exception:** one Agent SDK session per task that compacts its own context and resumes by session id. On your Claude plan it is a Claude Code conversation on the Mac instead, kept the same way.
- **Per-agent notes** for what one agent wants to remember.

## Rooms: many from one interface (decided 2026-12-17)

One `orchyd` runs any number of rooms, and one web UI or TUI manages them all.

- **A room** is a crew, a repo binding (repo, base branch, reference checkout), its own queue, board, ledger, budget and Noticed list. Rooms are isolated: an agent sees only its own room.
- **Fleet view:** the home screen across rooms, one row per room with its active goal and progress bar, live agents, needs-you count, spend today against its cap, and whether it is on track; click into any room's mission control.
- **One inbox for needs-you** across all rooms, each card tagged with its room, so you answer everything from one place.
- **Switching:** a room switcher in the top bar, `⌘1`–`⌘9` (web) and `g` then a number (TUI). Notifications say which room they come from.
- **Shared limits:** a global daily cap over every room's cap, and one rate-limit governor per provider key, since all rooms share the same keys. When rooms compete, it shares capacity by room priority, which you set, rather than first come first served.
- **Crews are reused:** a new room can start with another room's crew and settings.
- **Pause, archive or delete a room** without touching the others; archived rooms keep their database file and stay searchable.
- **Cross-room work** is off by default. Later, a goal in one room may depend on another room's goal (for example, an API change before its client), linked explicitly by you or the Directors.

Mockups: `Fleet.dc.html` (web) and `TUIFleet.dc.html` (TUI), on the canvas under "Fleet: many rooms".

- **Web fleet:** a room switcher in the header (search, `⌘0` fleet, `⌘1`–`⌘9` rooms, needs-you count and state per room, new room from template, archived count); five fleet tiles (rooms live, agents working, needs you, goals on track, spend today against the global cap); one row per room in priority order with its goal's segmented progress bar, a 30-slot activity histogram, crew tiles lit by state, spend against its cap and share of fleet tokens, and its state; the rate-limit governor with each key's usage split by room; and on the right the needs-you inbox for every room, each card tagged with its room and carrying its own one-click answer, over an across-rooms feed.
- **TUI fleet:** the same in panes: rooms table with `▰▱` progress, spinners, crew letters and spend bars, the selected row marked `›`; governor bars in room colours; the across-rooms feed; the needs-you pane answered with `a`/`h`/`w` and `o` to open the room; and a `g` jump popup with fuzzy search, `⌥enter` to open a room in a split.

**Inside one room** the screen is mission control D (web) and the Stage TUI, with the fleet always one step away:

- **Web:** two rows on top, what is orchy's over what is the open room's (changed 2026-12-21). orchy's has the room tabs (Fleet first, then each room with its colour, needs-you count and a behind or paused flag; `⌘0`–`⌘9`; drag one to its place, which is also the room's priority), a room switcher in the header showing the room, base branch and priority, pausing on All rooms (one room or every room), fleet spend and agents working at the end of the tab row, and under this room's needs-you card a line for decisions waiting in other rooms that opens the shared inbox.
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
- **Limit work in progress.** The Director keeps one active objective at a time and triages the Noticed list when a task finishes. You see it in the daily digest, never as an interruption.

## Talking to a busy room

The room never blocks you. Your messages are stored and shown at once, and each agent has its own inbox, so a long coding run never holds up a reply.

- **Who answers:** the Director by default, or whoever you @mention. The Director never does long work itself, so it stays responsive, and status questions are answered from the board and ledger, cheaply.
- **Three kinds of message,** which the Director tells apart, so you just write (changed 2026-12-20; you used to pick one with a button). If it can't tell, it asks one short question. `/queue` and `/steer` still say it outright:
  - **Ask:** a question or chat. Answered; the work doesn't change.
  - **Queue:** new work. It goes on the Queue, and the Director replies with its place in line.
  - **Steer:** about the active task. It goes to the working agent's inbox and is read at the next safe point, between steps of its loop. A note is taken into account; a change of what's wanted goes to whoever planned the task to update its contract; stop pauses or cancels the task now.
- **The Queue** is your ordered list of objectives, separate from the Noticed list (what agents found). You add, reorder, edit and cancel items from the web UI, TUI or CLI (`orchy queue`). When the active objective finishes, the Director starts the next one. Work can also **repeat**: on the days and at the time you choose it goes on the Queue by itself, with a budget you set for each time. Only you can set one up.
- **Urgent** jumps the line: the Director pauses the active task at a safe point, commits its work in progress to the task's branch, runs the urgent item, then resumes. Use it sparingly, since switching costs work.
- **One objective at a time.** Its tasks run in parallel where they touch different files (see below), but two objectives in one room don't; use another room for that.

## Status updates

Every agent reports on its own, often and plainly, without being asked.

- **When:** at each milestone (started, step done, blocked, consulting a peer, finished) and on a heartbeat while it has active work (every 15 minutes by default, set per room).
- **One fixed shape:** done since last update, doing now, next, on track or behind, ETA. Short enough to read at a glance.
- **Nothing new is still an update:** "No change since 14:05, still running the test suite, on track." orchyd writes these from the task's events, with no model call, so they cost nothing.
- **Behind is measured, not self-reported.** Whoever plans a task gives it an estimate (time and tokens); orchyd compares it with the actuals and marks the task behind. The agent's update must then say so and why, and what it's doing about it. Planners are shown what the room's last tasks were planned to take and took (2026-12-22).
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

Starting values. A room's are changed in its Settings, and an agent's effort and context cap under Crew there.

| Setting | Default |
|---|---|
| Room daily spending cap | $20 |
| Task budget | 1.5× the task's estimate, then it stops and goes to the Tech Lead or the Director, whoever planned it, to re-plan |
| Goal budget | the sum of its task estimates plus 25%, never above the room's daily cap |
| Hop limit | 8 agent-to-agent replies in a thread with no task progress, then the Director steps in |
| Fix attempts per problem | 3 |
| Peer consults per problem | 2, up to 50k tokens each |
| Heartbeat while working | every 15 minutes |
| Active goals | 1 at a time |
| Helpers (subagents) | start at 3 or more independent ready tasks; at most 2 at once per agent |
| Effort | Director medium, Tech Lead high, Engineer high, Reviewer high, summaries medium; Opus never runs at low |
| Context cap per wake | Director 40k tokens, Tech Lead 120k, Reviewer 200k; the Engineer's SDK session manages its own |
| Agent notes | 2k tokens each |
| Summarize a thread | past 30 messages or 20k tokens |
| Unanswered needs-you | a reminder after 30 minutes; nothing is ever approved automatically, except a pull request you said yes to in advance |

## Room history is the ledger

- The room's message log is the one append-only record of everything: chat, plus structured event messages for task created, assigned, moved, decision made, run finished, member joined or left.
- The task board and the decisions log are views computed from that log, not separate truth, so they can always be rebuilt from it and never drift from what was said.
- Agents don't get the raw log as context. Feeding the whole history costs more on every call, gets worse as it grows, and is full of superseded plans an agent could act on. They get the views above and search the log when they need the detail.

## Worktrees

- (2026-12-18: the "worktree" of a task is its own checkout inside the room's VM, and the Reviewer checks a second, clean checkout of the same commits. The rules below hold otherwise.)
- **All of a repository's checks run once per change (decided 2026-12-22):** the Engineer runs those that cover the change, and the Reviewer runs them all, on the clean checkout. A suite under a minute the Engineer may run too.
- **VMs start before they are needed (decided 2026-12-22):** a task's while its work is still being planned, and the one for checks as soon as work is handed in. Only when work is sure to come: a plain message may be a question, so it starts none.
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
- **Files:** nothing on the Mac is shared into the VM (changed 2026-12-18; it was to be the task's worktree). Code goes in and commits come back as git bundles over the tunnel, which `orchyd` checks and keeps in its own bare copy of the repository. A shared git folder would let the VM plant hooks or config that run on the Mac as soon as `orchyd` used git there. The cost: you can't open a task's files in your editor while it runs; you see its diff and live output instead. **Network:** the VM reaches `orchyd` and the package registries its person chose, the common ones until they say otherwise (Go modules by way of `orchyd`, which follows Go's proxy to its storage host so the VM needn't); nothing else. `orchyd` answers its DNS lookups with "no such name" at once, since a lookup nobody answers hangs every tool that makes one.
- **No credentials inside.** Pushes and PRs are done by `orchyd` on the host after your approval, given on a card or in advance. Reading needs none (2026-12-21): `orchyd` searches the code and its history for the Director, the Tech Lead and the Reviewer, and reads the room's own repository on GitHub, its issues and pull requests included.
- **Opening a PR (built 2026-12-18).** The Director proposes one for a finished, reviewed task with `request_pr`: a title, a description and the repository's own PR check, which runs in the VM. Before you see a card, `orchyd` tries everything short of publishing: it refuses if the branch already has an open PR, if commits of yours that aren't on GitHub would go out with it, or if a dry-run push fails. The card shows the exact title and description and names one commit; that commit is what goes out, even if the branch moves on. Approving opens it with rebase auto-merge, a second option opens it without, and Hold does nothing.
  - **Approving in advance (2026-12-22).** On the Work page, or with `/ahead` in the TUI, you can say yes to one goal's pull request before there is one; for a repeat, to each time's. Then it opens without a card, if a Reviewer passed the work and every check they ran on it ended well, and the same holds for each unmerged task it builds on. Otherwise you get the card as always. Fixes to it go out the same way. It opens without auto-merge, so merging is still yours to do, from a card once its checks pass, and a notification says it went out. Only you can say it, on the Mac orchy runs on, and you can take it back at any time.
    - The costs: nobody reads the title and description before they are public. A check that is meant to fail counts as a failure, and checks from before `orchyd` last started aren't remembered, so you can get a card you didn't expect.
  - The push goes through your clone, so the hooks you push with check it too (for supernova, commit messages and the private-terms list). They are the hooks checked out there, never the branch's, and nothing in the clone changes.
  - It never overwrites anything on GitHub but its own last push, and an approval cut off by a restart is taken up again without opening a second PR.
  - Commits are made under your name and email, as the clone has them, because they are published as your work.
  - **Following it (built 2026-12-18).** `orchyd` looks at each open PR once a minute, at no model cost. If GitHub couldn't run a check (a runner that never came, no network), it starts the check again, up to three times, 3 and then 6 minutes apart. If a check really fails, or the branch conflicts with the base, it waits for the other checks and sends the task back to the Engineer with the end of the logs, even if its goal is finished. The fix is reviewed as usual, and then you get a card to push it, or to change only the title and description. What it can't judge, such as a cancelled check or a fourth failure, goes to the Director. A PR that has passed but still isn't merged by auto-merge is said once, and is still watched for a conflict. A merge is recorded, and the base branch is now fetched from GitHub rather than your clone, so the next task starts from it.
    - How it tells them apart: only by the lines GitHub marks as errors, not by what a test prints. It got all 15 of supernova's recent failures right (4 broken, 11 real).
    - The costs: a network failure inside a test step looks real, so it costs an Engineer's run to find out; commits on your own `main` that aren't on GitHub are invisible to the crew; review comments count only from people with access to the repository; and fixes to an old PR count against the daily cap, not that goal's budget.
  - **Merging it (built 2026-12-23).** A PR that has passed and doesn't merge by itself gets you a card with Merge on it; one in a repository without checks gets it after 10 minutes. `orchyd` looks at GitHub again first, and merges by rebase only the commit the card named, still open, with every check passed and no conflict. The card goes away if the PR is merged or closed on GitHub, gets other commits or a conflict, or is set to merge by itself. If GitHub refuses, you get the card again with the reason. Hold leaves the PR open, for you to merge on GitHub.
    - The costs: approving on an opened phone can now change your base branch. As the merge is made as you, it can go past rules of the repository that you may bypass, such as a required review; the card says when GitHub reports the merge as blocked. A repository that doesn't allow rebase merges refuses it.
  - The costs: `orchyd` can do whatever your `gh` sign-in can, not only open PRs, so what limits it is `orchyd`'s code and your approval. A room made from a URL has no clone, so no hooks of yours check its pushes. Auto-merge has to be allowed in the repository and have a check to wait for; otherwise the PR stays open and `orchyd` says why.
- **Which VM, per room setting:**
  - **Linux rooms (decided 2026-12-23):** the Engineer has one VM for the whole goal, and the Reviewer's checks have another, so what is installed or remembered for one task is there for the next. It restarts between tasks, so nothing is left running. A helper works beside its Engineer, so it gets a VM for its task, deleted once the task is done. All are deleted when the next goal starts. The cost: what one task leaves on the Engineer's disk can hide a problem from the next; the checks, on their own VM and a clean checkout, are what catch it.
  - **macOS rooms** (supernova, the first job, is one): one VM per room, reset to its snapshot between goals. Apple's licence and its Virtualization framework allow at most **two macOS VMs running at once per Mac**, so at most two macOS rooms can be active together; the governor queues the rest. One unconfirmed report says the framework's VM counter can fail to reset after a shutdown, so `orchyd` must detect a refused start and retry or tell you.
- **VM manager (decided 2026-12-17, spike 1): Tart plus Softnet,** driven by `orchyd`. Tart clones and resets VMs in under a second (APFS copy-on-write) and boots Linux in under ten seconds; `orchyd` drives Softnet over its JSON-RPC control socket. The network blocks everything, `@host` included, because allowing the host exposes every service listening on all interfaces; the VM reaches `orchyd` only through Softnet's WireGuard tunnel to `orchyd`'s own user-space network stack, and registries through a proxy in `orchyd` (proved in spike 3). See `design/spikes/01-vm-manager.md`.
- **Images:** a base image per room type with its toolchains (for supernova: Homebrew, the Command Line Tools with the macOS 26.5 SDK; no full Xcode, spike 4), kept by `orchyd`, rebuilt on demand.
  - **Each Linux room's own image (decided 2026-12-23):** its VMs start as clones of an image with what its repository needs already installed. `orchyd` reads the lock files on the base branch (npm, Go, Rust, Python), at no model cost, and runs the room's setup commands after them, for what no lock file names. The person writes those in Room settings, and the Director can suggest one on a card. It is built when a VM is first needed after any of that changes, from the base branch alone and never from a VM an agent worked in. While it is built, and only then, its VM can also reach Rust's and Debian's download sites.
  - The costs: the first task after a change waits a minute or two; each image takes a few GB; a room's VMs are replaced when its setup changes, so the Engineer forgets that goal's earlier tasks; and a package's own install script runs in the image, as it would have in the task's VM. If something can't be installed, the room is told, the VMs start without it, and it is tried again after an hour.
- **Hard nevers, even inside:** no host paths beyond the worktree, no keys, and nothing that repairs or reconfigures your Mac (`./setup.sh --fix` runs only inside the VM against the VM).

### On your Claude plan (built 2026-12-28, for writing code too since 2026-12-29)

In orchy settings, under Money, you can have Claude run on your plan instead of the API key. It then runs through the Claude Code you installed and signed in to yourself, unmodified, on the Mac orchy runs on. orchy never sees or passes on the login, and none enters a VM.

- **It gets only the room's tools.** Claude Code's own (its shell, files and web) are off, as they would work on your Mac and not in the VM, and so are your settings, projects and plugins. Each turn is one process with the agent's prompt; what it asks for, `orchyd` carries out as always, so approvals, limits and the record are the same.
- **Your share stays yours.** Crews stop when 70% of the plan's 5-hour or weekly limit is used, by them or by you; you set the percent. Then work waits until the limit starts again, or goes on with the API key, as you chose. Each room says so, and you are told once.
- **What it costs:** a run on the plan counts as $0, so dollar caps and goal budgets don't hold it back; the share, step limits and token budgets do. How much is used is known from Claude Code's last answer, so your own use since then isn't counted yet. Such a run has no fallback model when one declines. Anthropic can change what a plan covers.
- **Writing code works the same way (2026-12-29).** Claude Code thinks on the Mac, and `orchyd` carries out each command, read and edit in the task's VM, in a few hundredths of a second. The conversation is one per task, as on the API: it is picked up again, summed up when long, and gone back into. If you switch the plan off in the middle, or its share runs out and the API key takes over, the run starts again there from what is on the branch.
  - Tried on three past changes to orchy itself, against the harness the VM uses: both passed the tests written for those changes, with much the same code.
  - The costs: moving between plan and API starts a fresh conversation; a repository's own Claude Code settings and skills aren't loaded; the conversations are also kept in Claude Code's folder on the Mac, `~/.claude/projects`; and code uses up the 5-hour limit much faster than talk.

**Where logins live:**

| Login | Lives | How a VM uses it |
|---|---|---|
| Model providers (Anthropic, OpenAI) | API keys in the Mac's Keychain, held by `orchyd` | Never sees them; calls go through the model proxy |
| Your Claude plan, if you use it | In Claude Code, where you signed in | Never sees it; those agents run on the Mac with none of its tools |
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

**Kept (2026-12-20, changed 2026-12-22):** the screens are Mission control (All), Constellation and Desks. Focus, Score, Briefing and Cockpit were built, tried and removed, to keep the app simpler; Briefing's catch-up lives on as Brief me.

**Easier to read (2026-12-20):** text a size up and labels in plain sentence case; spend in one place (a line in the header that opens Spend and models, where today's spend by agent and tokens a minute now live); Pause turns red only while the room is paused; the room opens on Main (what's said, decided and asked, and tasks moving) with the rest under All; and a pull request's description is shown formatted, with Raw for exactly what will be published. Shortcut hints show only while ⌘ or Ctrl is held, and every screen uses the person's theme, as a screen switching it was jarring.

**On a phone (2026-12-20):** one page at a time, with five tabs at the bottom, instead of Mission control's cards in one long column. The room you are in is at the top (tap it to switch, with the count waiting in others), then the page's name.
- **Now:** what needs you, the goal, each agent, and what happened since you last looked. Tap an agent to watch their run and steer or stop it.
- **Chat:** the room and the box to write in.
- **Work:** the tasks, the Queue with what was noticed, and the graph as a list.
- **Crew:** a list, or Desks and Constellation, here called Desks and Graph. What needs you isn't repeated on them.
- **More:** everything else: the browser, spend, replay, settings (this room's, and orchy's own), pausing, all rooms, a new room, and the look.
- **Getting around:** every page, panel and switch of room is a step that a swipe from the edge takes back, and each page is where it was left. What a tap opens comes from where the tap was. A whole card or row is what is tapped, not a word in it. What is half written or not saved is kept.

**Six cards instead of nine (2026-12-22):** Mission control shows each thing once, in the style of claude-flightdeck, which the person liked the look of: outlined boxes in each agent's colour, joined by rails with dots that move while there is work.
- **Crew**, on the left, is crew progress and the live run in one. Each agent's box has its model, effort, context, steps or turns, cost, task and time, and under them the latest step and the last lines of its output, always as many so nothing jumps. A click opens the whole run there, with Inspect, Message, Ask a peer and Stop. An agent with nothing under way has two lines.
- **Helpers** have boxes of their own under their lead, with the same figures. One that is finished is ticked off, and stays until the goal is over.
- **Consults** are a box at the end of the crew: when each was asked, and the latest.
- **The left column** has what the person watches and answers: the crew, Needs you, the tasks and what was noticed. While something waits on them, Needs you goes above the crew, which can be taller than the window.
- **The room** has the middle, and the right as well until a file has changed.
- **Tasks and Queue**, under Needs you, has a line for each task of the goal with the runs on it along one stretch of time, one more for work on no task, and what is up next under them. More than three finished tasks share a line. It has the flight recorder's replay, its lengths of time, and its times to drag along.
- **Files changed**, alone on the right, is a tree, with the lines added and removed beside each file and folder.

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
- **Cards:** show or hide each card (crew, room, needs you, tasks and Queue, files changed, noticed) and reorder them; in the full app, drag a card's title bar to move it and an edge to resize it.
- **Saved layouts:** per room and per device, so the laptop and the big monitor can differ; reset to the default any time.

### Layout (web)

- **System bar:** room and repo, live clock, tokens per minute, burn rate with a sparkline, spend against the cap and when the cap will be hit at this rate, the ⌘K palette, Pause.
- **Tabs:** Mission control, Work (task graph, branches, diffs), Spend and models, Room settings, which has the crew in it; and a switcher for the other screens. Both settings pages list their sections at the left and show one at a time; a phone shows the list, then the section.
- **Left column:** the crew, each agent with its run live in its box and its helpers under it, and the latest consults; the Needs you card, which goes above the crew while something waits; the goal's tasks along a stretch of time with the Queue under them; and what was noticed.
- **Middle column:** the room.
- **Right column:** the files changed, as a tree. It closes while there are none, and a narrower window has it under the room.

### Advanced tools

- **Flight recorder** (a phone's Replay page and the terminal app; Mission control has a lane per task instead): a swimlane per agent and subagent over time (15 min to 24 h). Every run is a block, consults are arcs between lanes, the now line moves, and a task that runs past its estimate turns into an amber hatched overrun. Scrub or replay any window; click a run to inspect it.
- **Inspector, the context X-ray:** for any run, what the agent actually saw: its context window as a stacked bar (system, board, decisions, thread, summary, tool results), tokens, cost, cache hit rate, every tool call, the worktree diff and the check that proves it. Actions: open the worktree, replay the run, **fork from here** (rerun from that point with a different model or a steer).
- **Task graph:** each goal as a graph of tasks with dependencies, state and overruns; tasks whose file lists overlap are linked, so you can see what can run in parallel.
- **Burn and forecast:** live burn rate, cost per goal against its budget, and when today's cap will be hit at the current rate.
- **Models panel:** per agent the model, p50 latency, tokens, cost, cache hit rate and refusals or fallbacks; compare a model with what the agent did on others before it. A model is changed in Room settings, one click from its name here.
- **Brief me:** a button on the chat. The Director writes a catch-up of everything since you last looked, with links into the recorder. With nothing new, orchyd says so itself, with what is waiting and under way, and no model is asked (2026-12-22).
- **Command palette (⌘K; built, and removed 2026-12-21 as unused):** every action and every object (agents, tasks, runs, files, decisions) is searchable and reachable by keyboard; full-text search over the room history.
- **One-key decisions:** a needs-you card carries its evidence (review, tests, diff, cost) and answers with one key: approve, hold, or ask why.

### Message kinds in the room stream

Each row has a time, a kind tag and the sender in its hue: CHAT, QUEUE, STATUS, HEARTBEAT (muted), EVENT, CONSULT (expands to the thread), FIXED (cause, fix, check), BEHIND (amber, with the reason), NEEDS YOU (lime). Filters by kind. The composer has @mentions, slash commands, ↵ to send and ⇧↵ for a new line (on a phone ↵ is a new line, and the button sends). Pictures and files go with a message by the paperclip, a paste or a drop: pictures and PDFs are shown to the models, text is read when needed, and an Engineer finds them in its VM.

### TUI

Matches the chosen web design (D) in Ratatui, styled after btop: mockup `TUIStage.dc.html` (the first TUI mockup stays as reference). Three columns of numbered panes, titles set into their borders, the focused pane outlined in lime:

- **Top bar:** room, live clock, the goal's progress bar in coloured blocks, tokens per minute, a cap meter, and a lime NEEDS YOU flag.
- **Left:** `1` crew graph drawn in box characters, with a marching packet along live edges (the Engineer–Reviewer consult) and a pulsing review-passed edge; `2` crew progress, a `▰▱` bar, spinner and ETA per agent and subagent; spend, with burn sparkline, goal budget and a models table (model, p50, cost today).
- **Centre:** `3` flight recorder in block characters with a lime now line and hatched overruns; `4` room stream with kind tags, a typing indicator and the composer.
- **Right:** needs-you card with a waiting timer, answered with `a`, `h` or `w`; `5` live run for the followed run: step trace from the run's start on the left to now on the right, with the estimate marked (`┆`) once it is past and the running step shimmering, live elapsed, tokens and cost, and the output streaming like a terminal. Keys: `s` write to whoever is on it, `p` ask a peer, `f` fork onto another model, `x` stop, `i` inspector, `tab` follow the next run.
- **Footer:** `^k` palette, `1`–`5` focus pane, `⇧tab` message kind, `b` brief me, `/` search history, `+` add member, `c` customize, `P` pause the room (shift, so `p` stays ask-a-peer), `?` keys. Spinners and streaming stop under Reduce Motion (in the terminal, an `--no-motion` flag and `NO_COLOR` too). Works over SSH.

### Both

- Add, remove and edit members live; both use the same API, so anything one can do the other can.
- Narrow web screens stack the columns.
- **How many decisions wait (2026-12-22)** is on the app's icon in the Dock, and on orchy's icon on a phone's Home Screen. A phone's changes only when orchy is open there or a notification comes.
- **Notifications (decided 2026-12-17, changed 2026-12-18):** needs-you cards raise macOS notifications whether or not a page is open; clicking one opens its room, answering the card takes it away, and one still unanswered comes back once after the room's reminder time (30 minutes). `orchyd` shows them through a small app of its own, `~/Applications/Orchy.app` (`mac/`), built by `orchy --install`. They were to be browser notifications, which need an open tab; `orchyd` now runs without one. Costs: one more language to build, and macOS asks you once to allow it. Away from the Mac, Tailscale serves the web UI over HTTPS to your own devices only; on the iPhone you add it to the Home Screen, which lets iOS deliver Web Push, so needs-you cards arrive as real notifications that open the card. A phone needs Face ID, through a passkey, to open orchy, and is told nothing about the rooms before that (changed 2026-12-23); approving is then a tap. It locks again after 15 minutes away.
- **Menu bar item:** the same app can stay in the menu bar with what waits on you; off until turned on in Settings.
- **Its own window (decided 2026-12-21):** on a computer the app is the way in, and a browser the other one. Opening Orchy.app, "Open orchy" in the menu bar and a clicked notification all bring up one window with the page in it, with a place in the Dock while it is open. Links to anywhere else go to the browser. Closing it ends only the window. orchy settings are in its menu, under Settings… (⌘,); a browser and a phone have a button for them. The row of rooms is beside the window's own buttons, and moves the window where there is nothing to click. `bootstrap.sh` and `orchy join` install it and open it, on every Mac, and it takes the person through the setup.
  - **On a Mac that follows another** it is the same window on the other Mac's rooms. Approving there takes Touch ID, or the Mac's password: macOS keeps passkeys to browsers, so the app signs with a key of its own in the Secure Enclave, as it does for orchy-tui. One code from the Mac with the rooms lets it in for both.
  - **The browser stays:** "Open in browser" is in the menu bar item and in the window's View menu, and approving there takes a passkey. On a Mac without the app, the page offers the app first, then to go on in the browser.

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

- **Only a release changes a person's Mac.** A push to `main` changes none. `scripts/release.py --nightly` makes one at 3 AM if a program changed, every test passes, and it works on a clean virtual Mac and a simulated iPhone. The tests run on the person's own Mac, without waiting for GitHub's. The person can ask for one sooner.
- **orchy updates itself.** The Mac with the rooms looks every 15 minutes, and becomes the newest release once no agent works. The person's other Macs follow it, so they always run the same. A build from a checkout doesn't update itself.
- **An update that doesn't hold is undone.** The orchy that ran before puts the new one in place, watches it for a minute and, if it stops or doesn't answer, puts itself back and says so. Other Macs get a version only after that. The rooms are copied first; going back leaves them as they are.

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
- **Notifications, the menu bar item and the window: Swift,** in `mac/`.

Cost of this choice: four languages (Go, Rust, TypeScript, Swift), so as many build and test setups. That is why orchy has its own repository. An all-Rust daemon was the alternative: one language shared with the TUI, but no official provider SDKs, so the API clients would be ours to keep current.

## Costs and risks

- Token spend: agents that talk to each other unattended can burn money fast, so budgets ship in v0.1, not later.
- Two providers mean two bills and two sets of rate limits. Pay per token has no flat-rate ceiling, so the budgets are the only cap.
- Unattended agents with a shell: VMs, worktrees, allowlists, no keys inside, and no push without you.
- Agents agree politely and loop, and reviewers rubber-stamp. Mitigations: the hop limit, a reviewer that must cite evidence (test output), different model families.
- What is in this repository is for strangers to read, so prompts and crew setups here stay general; those of real projects stay in the rooms.
- The OpenAI model is `gpt-6.3-astra` (confirmed 2026-12-17 from OpenAI's model page and launch coverage; released 2026-12-11). It is reached through the Responses API, which orchy's OpenAI adapter uses.
