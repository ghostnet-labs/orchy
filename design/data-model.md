# Data model

Status: draft for review, 2026-12-17 (PLAN open question 10). The wire format is in `proto/orchy/v1/`.

The v0.1 rule: this model covers every feature in ROADMAP.md from day one, so later releases add behaviour and screens, never migrations. Fields and events for later features exist now and simply go unused until then.

## Storage

- **One SQLite database per room** (`rooms/<room-id>.sqlite`, WAL mode), plus **one index database** (`orchy.sqlite`) for what spans rooms: the room list and priorities, global settings and caps, crew templates, the rate-limit governor's state, and UI layouts per device.
- Both live in orchy's data folder (`~/Library/Application Support/orchy/`), never in a repository.
- **IDs** are ULIDs (sortable by time). **Money** is integer micro-dollars. **Times** are UTC.
- Archiving a room closes its database and keeps the file; deleting a room deletes the file after your confirmation.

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

- **Live output** of runs (terminal lines, tool output) is high-volume, so it goes to a separate `run_output` table (`run_id`, `seq`, `stream`, `bytes`) that is streamed to clients live and kept for 30 days by default. The run's summary, result and cost are events.
- **Model request and response bodies** for the Inspector are kept in `run_payloads`, compressed, 30 days by default.

## Views (built from the log)

| View | Built from | Used by |
|---|---|---|
| `members` | member events | roster, crew progress, routing |
| `queue`, `goals` | queue and goal events | Queue panel, header progress |
| `tasks` | task events | board, task graph, contracts, estimates against actuals |
| `threads`, `messages` | message, status, consult events | room stream, task threads |
| `notices` | notice events | Noticed list |
| `decisions` | decision events | context for every wake, Brief me |
| `approvals` | approval events | needs-you cards and inbox |
| `runs`, `run_steps` | run events | flight recorder, live run panel, Inspector |
| `spend` | run events, per agent per day | caps, burn, forecast, models panel |
| `summaries`, `notes` | memory events | context building |
| `search` | messages, notices, decisions, run summaries | full-text search (SQLite FTS5) for `search_history` and ⌘K |

Views update in the same transaction that appends the event, so a client never sees an event without its view change.

## The index database

| Table | Holds |
|---|---|
| `rooms` | id, name, colour, repo binding, priority, state, isolation (macOS VM, Linux VM), file path |
| `settings` | global daily cap, provider keys (references to Keychain items, never the keys), defaults |
| `templates` | crew templates: members with names, roles, models, effort, prompts, budgets |
| `governor` | per provider key: recent usage, share by room |
| `layouts` | UI layouts per room and per device |

## Clients and resume

A client subscribes to a room with the last `seq` it saw. `orchyd` sends a snapshot of the views it needs, then every event after that `seq`, then live events and live output as they happen. A client that falls too far behind gets a fresh snapshot instead of a long replay.
