# Agent tools

Status: approved 2026-12-17 (LOG, before v0.1).

Three kinds of tool, so every capability has exactly one place it comes from:

- **Room tools** are served by `orchyd` over MCP and reach every agent the same way, local or in a VM. They change the room's record, so `orchyd` checks each call against the caller's role and the decision rights.
- **Code tools** run inside the room's VM through `orchy-runner`, confined to the task's worktree.
- **Gated actions** (push, open a PR, merge, spend, anything outward-facing, delete) are tools no agent has. `orchyd` performs them itself after you approve a needs-you card.

Every call is logged with the caller, the arguments and the result, and shows in the room.

## Room tools (all agents)

| Tool | Arguments | Does |
|---|---|---|
| `post_message` | thread, text | Writes in a task's thread or the room |
| `post_status` | task, done, doing, next, on_track, eta, behind_why? | A status update in the charter's shape; one compact row in the room, the full text in the task's thread |
| `ask_peer` | peer, question, evidence, theory? | Opens a consult thread and wakes the peer; evidence is shown before theory |
| `escalate` | to, brief: {failed, root_cause, tried[], options[], recommendation} | Climbs the ladder; refuses a brief with no recommendation |
| `notice` | task, what, where | Adds an item to the Noticed list, deduplicated and linked to the task |
| `record_fix` | task, cause, fix, check | The cause-and-fix event for a resolved failure |
| `search_history` | query, kind?, task?, since? | Searches the room's record |
| `read_board` | goal? | The board: goals, tasks, owners, states, estimates against actuals |
| `note` | text | Writes to the agent's own notes, loaded on its next wake |

| `answer_consult` | consult, diagnosis, confidence | Answers a consult a peer opened |
| `no_reply` | why | Ends the wake without a message |

An agent's final text is its message, posted to the room as it ends its wake, so there is no `post_message` call for that; `no_reply` is the "no reply needed" outcome. (Changed 2026-12-18, when the loop was built.)

## Role tools

**Director (Morgan)**

| Tool | Arguments | Does |
|---|---|---|
| `create_task` | goal, title, owner, contract? | Adds a task with its contract, or with why the Tech Lead should write it (`lead_plans`) |
| `assign_task` | task, owner | Changes the owner |
| `set_task_state` | task, state, reason | todo, doing, review, blocked, done |
| `add_to_queue` | text, minutes, cost_usd | Puts your Queue message on the Queue with an estimate, and says its place in line |
| `start_goal`, `finish_goal` | title, item?, budget; state, reason | Makes your ask or the next Queue item the active goal, and closes it. Finishing needs every task done |
| `record_decision` | what, why | Writes a decision into the record every agent works to |
| `promote_notice` | item, goal | Turns a Noticed item into a task, only within the room's budget |
| `pause_agent` | agent, reason | Pauses a looping or stuck agent |
| `request_approval` | gate, summary, evidence, options[], recommendation | The needs-you card; the only way anything reaches you unprompted |
| `write_digest` | text | The scheduled standup and digest |

**Tech Lead (Quinn)**

| Tool | Arguments | Does |
|---|---|---|
| `write_contract` | task, criteria[], files[], estimate {minutes, tokens}, approach? | Sets or updates a task's contract |
| `approve_file` | task, path, reason | Lets the Engineer edit a file outside the contract |
| `rescope_task` | task, change, new_contract | Splits or narrows a task, with the reason |
| `read_code`, `grep_code` | path or pattern | Reads the room's reference checkout |

**Engineer (Kai)**

| Tool | Arguments | Does |
|---|---|---|
| Agent SDK built-ins: Read, Edit, Write, Bash, Grep, Glob | as the SDK defines | Inside the VM, in the task's worktree only; `canUseTool` refuses paths outside it and edits to files outside the contract |
| `commit` | message | Commits on the task's branch, through the repository's own hooks |
| `request_file` | path, why | Asks whoever planned the task to approve an unplanned file |
| `finish_task` | summary, check, notices[] | Hands the task to the Reviewer |

**Reviewer (Rowan)**

| Tool | Arguments | Does |
|---|---|---|
| `read_diff` | task | The task's full diff and file list |
| `read_code`, `grep_code` | path or pattern | Reads the task's worktree |
| `run_check` | command | Runs a check in the task's worktree in the VM; cannot change tracked files |
| `verdict` | task, result (pass or send_back), checks [{command, result}], problems [{evidence, criterion, fix_hint}] | Records the review; a send-back needs at least one problem with evidence |

## Not given to any agent

`git push`, opening or merging PRs, spending money, sending anything outside the room, deleting branches or rooms, changing budgets, models or the roster. These go through `request_approval` (the Director) or your own actions in the UI.

## Later

- **Subagents (v0.4):** `start_subagent(task, model?)` for the Engineer, Reviewer and Tech Lead, within their caps and budget.

## Built so far (2026-12-18)

Everyone: `no_reply`, `search_history`, `note`, `notice`, `ask_peer`, `answer_consult`. The Director: `add_to_queue`, `start_goal` (which sets the active goal aside for an urgent item), `finish_goal`, `create_task`, `assign_task`, `set_task_state`, `record_decision`, `pause_agent`, `request_approval` (decisions only), `request_pr` (proposes a pull request, or a fix to one that is open; `orchyd` opens or pushes it if you approve), and `read_diff`, `read_file` and `run_check` so it can check work when there is no Reviewer. The Engineer: the Agent SDK's `Bash`, `Read`, `Edit`, `Write`, `Glob` and `Grep`, plus `post_status`, `record_fix` and `finish_task`; it commits with git itself, so there is no `commit` tool. The Reviewer: `read_diff`, `read_file` (for both `read_code` and `grep_code`), `run_check` and `verdict`. These two and the Tech Lead also have `search_code` (`grep_code` above), `read_log` for recent commits, and `read_github` for the repository, its issues, pull requests, check runs and releases there, read only (2026-12-21).

The Tech Lead, or the Director without one: `write_contract`, `approve_file`. The Tech Lead also has `set_task_state`, `create_task`, `read_diff`, `read_file` and `run_check`. Everyone but the Director also has `escalate`, the Engineer `request_file`, and the Director `dismiss_notice`.

The Operator: `browse`, `read_page`, `click`, `type_text`, `choose`, `scroll`, `go_back`, `hand_over` (gives the person the browser to sign in, answer a CAPTCHA or enter a code or payment details), `request_press` (proposes a final button, which `orchyd` presses if you approve), `request_site` and `finish_errand`. Passwords, codes and card fields are refused to it, and so is any button that looks like it orders, pays, sends, agrees or deletes.

They are in `internal/crew/tools.go` and `web.go`, and reach a coding run over MCP. The rest arrive with the features that need them.
