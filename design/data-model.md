# Data model

Status: approved 2026-12-17, corrected to what was built 2026-12-20. The wire format is in `proto/orchy/v1/`.

The v0.1 rule: this model covers every feature in ROADMAP.md from day one, so later releases add behaviour and screens, never migrations. Fields and events for later features exist now and simply go unused until then.

## Storage

- **One SQLite database per room** (`rooms/<room-id>.sqlite`, WAL mode), in orchy's data folder (`~/Library/Application Support/orchy/`), never in a repository. The folder is the list of rooms; there is no index.
- **What spans rooms** is in small JSON files beside them, such as `limits.json` (caps and each key's month) and `phone.json` (other devices' access). Layouts are kept in each browser.
- **IDs** are ULIDs (sortable by time). **Money** is integer micro-dollars. **Times** are UTC.
- Archiving a room keeps its file; deleting it deletes the file.

## The event log: the record

Every room database has one append-only table:

| Column | Type | Notes |
|---|---|---|
| `seq` | integer, primary key | Strictly increasing per room; clients resume from the last `seq` they saw |
| `id` | ULID | Stable id for the event |
| `at` | timestamp | When `orchyd` recorded it |
| `actor` | member id | Who caused it: an agent, a subagent, the person, or `orchyd` itself |
| `type` | text | The event type, from the catalogue below |
| `task_id`, `thread_id`, `run_id` | ULID, nullable | For fast filtering |
| `body` | blob | The event's protobuf message (`orchy.v1.Event`) |

Nothing is ever updated or deleted in this table. Everything else in the database is a **view built from it**, and can be rebuilt by replaying it.

### Event catalogue

| Group | Events |
|---|---|
| Room | `room.created`, `room.settings_changed`, `room.repo_bound`, `room.paused`, `room.resumed`, `room.archived` |
| Members | `member.joined`, `member.updated` (name, model, effort, prompt, tools, budget), `member.left`, `member.state_changed` (idle, thinking, working, waiting on you, paused), `subagent.started`, `subagent.finished` |
| Goals and Queue | `queue.item_added`, `queue.reordered`, `queue.item_edited`, `queue.item_cancelled`, `queue.item_marked_urgent`, `goal.started`, `goal.paused`, `goal.resumed`, `goal.finished`, `goal.dropped` |
| Tasks | `task.created`, `task.assigned`, `task.contract_set` (criteria, files, estimate, approach), `task.state_changed`, `task.file_approved`, `task.rescoped`, `task.behind` (measured against its estimate), `task.finished` |
| Messages | `message.posted` (kind: chat, ask, queue, steer, digest), `status.posted` (done, doing, next, on track, ETA, why), `heartbeat.posted` (written by `orchyd`, no model call) |
| Consults and escalation | `consult.opened` (peer, question, evidence, theory), `consult.replied`, `consult.closed`, `escalation.raised` (the brief), `fix.recorded` (cause, fix, check) |
| Noticed list | `notice.added`, `notice.merged`, `notice.promoted`, `notice.dismissed` |
| Decisions | `decision.made` (by whom, what, why; includes decisions made without you, for Brief me) |
| Approvals (gates) | `approval.requested` (gate, summary, evidence, options, recommendation), `approval.reminded`, `approval.answered` (approve, hold, ask why, a chosen option), `gate.executed` (the PR opened, the push, the order placed) |
| Runs | `run.started` (kind: model call, coding run, check, browser), `run.step` (a tool call or step, with timing), `run.steered`, `run.interrupted`, `run.finished` (tokens, cost, cache hits, latency, result), `run.forked` |
| Spend and limits | `budget.exceeded`, `limit.hit` (hop, attempts, consults), `cap.reached` |
| VM | `vm.started`, `vm.reset`, `vm.refused` (the two-macOS-VM limit), `vm.stopped` |
| Memory | `summary.written` (thread, covers up to `seq`), `note.written` |
| Browser (v0.6) | `browser.session_started`, `browser.handover` (sign-in, CAPTCHA, code), `browser.handback` |

### What stays out of the event log

- **Live output** of runs (terminal lines, tool output) is high-volume, so it goes to a separate `run_output` table that is streamed to clients live. The run's summary, result and cost are events. It is kept as long as the room.
- **What a run was shown,** for the Inspector, is in `run_context`.

## Views (built from the log)

`members` and `messages` are tables, updated in the same transaction that appends the event, so a client never sees an event without its view change. Everything else (board, Queue, decisions, cards, spend) is worked out from the events when it is needed: for agents in `internal/crew/state.go`, for the page in `web/src/lib/state.ts`, for the terminal in `tui/src/state.rs`.

## Clients and resume

A client subscribes to a room with the last `seq` it saw. `orchyd` sends every event after it, then live events and live output as they happen. A subscribe with a request id is answered before anything of that subscription is sent, so a client that leaves a room and comes back can tell which frames are the new one's. The client folds them into what it shows, so it can also show the room as it was at any earlier time.
