package demo

import (
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Scenarios are the demo's rooms: one each for a run that needs a PR approved,
// a decision only you can make, and a goal over budget.
var Scenarios = []Scenario{inkwell, atlas, ballot}

const s = time.Second

var (
	anthropic = pb.Provider_PROVIDER_ANTHROPIC
	openai    = pb.Provider_PROVIDER_OPENAI
	opus      = "claude-opus-5-6"
	sonnet    = "claude-sonnet-5-6"
	astra     = "gpt-6.3-astra"
)

func crew(withQuinn bool) []*pb.Event {
	evs := []*pb.Event{
		person(),
		member(morgan, "Morgan", pb.Role_ROLE_DIRECTOR, anthropic, sonnet, pb.Effort_EFFORT_HIGH, 3, 40_000),
	}
	if withQuinn {
		evs = append(evs, member(quinn, "Quinn", pb.Role_ROLE_TECH_LEAD, openai, astra, pb.Effort_EFFORT_HIGH, 4, 120_000))
	}
	return append(evs,
		member(kai, "Kai", pb.Role_ROLE_ENGINEER, anthropic, opus, pb.Effort_EFFORT_HIGH, 12, 0),
		member(rowan, "Rowan", pb.Role_ROLE_REVIEWER, openai, astra, pb.Effort_EFFORT_HIGH, 5, 200_000))
}

func join(parts ...[]*pb.Event) []*pb.Event {
	var out []*pb.Event
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var demoPR = &pb.PullRequest{Repo: "example/inkwell", Base: "main", Head: "orchy/t-14-launchd-plist", Commit: "4be1c09a7d2f5e8836b1c0d4e9f7a2513c68d0be",
	Title: "feat(install): run inkd as a login agent",
	Body: `## What changed
` + "`inkwell --install`" + ` now sets inkd up as a per-user LaunchAgent, so it starts when you log in and restarts if it stops. The plist sets PATH, and ` + "`--help`" + ` covers the new option.

## Why
inkd had to be started by hand after every restart. A login agent needs no sudo and runs only while you are logged in.

## Checked
- ` + "`make test`" + ` passes, 41 of 41
- ` + "`test_agent_starts`" + ` failed before PATH was set in the plist, and passes now
- Not checked: macOS 26, which the room has no VM for`}

func demoPull(st pb.PullRequestState, text string) *pb.Event {
	return &pb.Event{ActorId: "orchyd", TaskId: "T-14", Body: &pb.Event_PullRequestChanged{PullRequestChanged: &pb.PullRequestChanged{
		Url: "https://github.com/example/inkwell/pull/212", State: st, Commit: demoPR.Commit, Text: text}}}
}

// inkwell: a coding run with a failing test, a consult, the fix, a review
// and a PR waiting on your approval; the next task falls behind.
var inkwell = Scenario{
	ID: "demo-inkwell", Lead: morgan,
	Seed: func() []*pb.Event {
		return join(
			[]*pb.Event{created("inkwell", "#D4FF3F", "github.com/example/inkwell", pb.Isolation_ISOLATION_MACOS_VM, 20)},
			crew(false),
			[]*pb.Event{msg(you, "", pb.MessageKind_MESSAGE_KIND_QUEUE, "@morgan ship `inkwell --install`: the inkd sync daemon as a login agent, with --help and an uninstall.")},
			goal("q1", "inkwell --install", 95, 900_000, 4.1, 5.1),
			[]*pb.Event{
				task("T-12", "install command", 25, 220_000, "inkwell/cli.py"),
				task("T-13", "--help text", 10, 60_000, "inkwell/cli.py"),
				after(task("T-14", "launchd plist", 30, 300_000, "inkwell/launchd.py", "tests/test_install.py"), "T-12"),
				after(task("T-15", "uninstall", 20, 180_000, "inkwell/launchd.py"), "T-14"),
				decided("d1", "Install as a per-user LaunchAgent, not a system daemon", "no sudo, and it runs only while you are logged in"),
				chat(morgan, "Started. Expect it in about 95 minutes, for about $4.10."),
				handedIn(kai, "T-12", "`inkwell --install` puts the daemon in place and starts it.", file("inkwell/cli.py", 64, 3), file("tests/test_cli.py", 41, 0)),
				taskState(kai, "T-12", pb.TaskState_TASK_STATE_DONE, "41/41 tests pass"),
				handedIn(kai, "T-13", "`--help` covers the new option.", file("inkwell/cli.py", 11, 2)),
				taskState(kai, "T-13", pb.TaskState_TASK_STATE_DONE, "help text matches the repo's format"),
			})
	},
	Steps: func() []step {
		return []step{
			{after: 2 * s, ev: state(kai, pb.MemberState_MEMBER_STATE_WORKING)},
			{ev: taskState(kai, "T-14", pb.TaskState_TASK_STATE_DOING, "")},
			{ev: started("run-t14", "T-14", kai, pb.RunKind_RUN_KIND_CODING, pb.Provider_PROVIDER_ANTHROPIC, opus)},
			{ev: status(kai, "T-14", "T-12 install, T-13 help", "T-14 launchd plist", "T-15 uninstall", true, 66*time.Minute, "")},
			{after: s, run: "run-t14", out: "~Reading the install command and launchd helpers"},
			{after: s, ev: stepEv("run-t14", kai, 1, "Read", "inkwell/launchd.py, inkwell/cli.py", 900, false)},
			{after: s, run: "run-t14", out: "~Writing the plist with KeepAlive and RunAtLoad"},
			{after: 2 * s, ev: stepEv("run-t14", kai, 2, "Edit", "plist writer in inkwell/launchd.py (+38 −4)", 2600, false)},
			{after: s, run: "run-t14", out: "$ python -m pytest tests/test_install.py -q"},
			{after: s, run: "run-t14", out: "..F."},
			{after: s, run: "run-t14", out: "!FAILED tests/test_install.py::test_agent_starts - inkd exited 127: command not found"},
			{ev: stepEv("run-t14", kai, 3, "Bash", "pytest tests/test_install.py: 1 failed", 3400, true)},
			{after: 2 * s, ev: &pb.Event{ActorId: kai, TaskId: "T-14", ThreadId: "c1", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{
				ConsultId: "c1", PeerId: rowan, Question: "inkd starts from a shell but exits 127 under launchd. What differs?",
				Evidence: "exit 127 in launchd's log; `which inkd` works in zsh"}}}},
			{ev: stepEv("run-t14", kai, 4, "ask_peer", "Rowan: passes in a shell, fails under launchd", 300, false)},
			{after: 4 * s, ev: &pb.Event{ActorId: rowan, TaskId: "T-14", ThreadId: "c1", Body: &pb.Event_ConsultReplied{ConsultReplied: &pb.ConsultReplied{
				ConsultId: "c1", Diagnosis: "launchd starts agents with PATH=/usr/bin:/bin:/usr/sbin:/sbin, so /opt/homebrew/bin is missing. Set PATH in the plist's EnvironmentVariables.",
				Confidence: "high"}}}},
			{after: s, run: "run-t14", out: "~Rowan: launchd's PATH lacks Homebrew. Setting it in the plist"},
			{after: 2 * s, ev: stepEv("run-t14", kai, 5, "Edit", "EnvironmentVariables.PATH in the plist (+6)", 1800, false)},
			{after: s, run: "run-t14", out: "$ python -m pytest tests/test_install.py -q"},
			{after: s, run: "run-t14", out: "...."},
			{after: s, run: "run-t14", out: "4 passed in 2.31s"},
			{ev: stepEv("run-t14", kai, 6, "Bash", "pytest tests/test_install.py: 4 passed", 2300, false)},
			{ev: &pb.Event{ActorId: kai, TaskId: "T-14", Body: &pb.Event_FixRecorded{FixRecorded: &pb.FixRecorded{
				Cause: "launchd's PATH lacked /opt/homebrew/bin", Fix: "the plist sets PATH", Check: "test_agent_starts ✗ → ✓"}}}},
			{after: s, ev: finished("run-t14", kai, "T-14", 0.86, 182_000, 9_400, "plist writer with KeepAlive and PATH", "41/41 tests pass", 142, 18)},
			{ev: handedIn(kai, "T-14", "The daemon starts when you log in, and again if it stops.", file("inkwell/launchd.py", 88, 12), file("tests/test_install.py", 47, 0), file("inkwell/cli.py", 7, 6))},
			{ev: state(rowan, pb.MemberState_MEMBER_STATE_WORKING)},
			{ev: started("run-t14-review", "T-14", rowan, pb.RunKind_RUN_KIND_CHECK, pb.Provider_PROVIDER_OPENAI, "gpt-6.3-astra")},
			{after: s, run: "run-t14-review", out: "$ make test\n(for at most 5 min)"},
			{after: 2 * s, run: "run-t14-review", out: "lint ✓  41/41 tests ✓"},
			{ev: stepEv("run-t14-review", rowan, 1, "Bash", "make test: 41/41", 5200, false)},
			{after: 2 * s, ev: stepEv("run-t14-review", rowan, 2, "Read", "diff against T-14's criteria and files", 2100, false)},
			{after: s, ev: finished("run-t14-review", rowan, "T-14", 0.31, 96_000, 2_100, "Meets the criteria; only the listed files changed", "41/41 tests pass", 0, 0)},
			{ev: taskState(rowan, "T-14", pb.TaskState_TASK_STATE_DONE, "review passed")},
			{ev: state(rowan, pb.MemberState_MEMBER_STATE_IDLE)},
			{ev: &pb.Event{ActorId: morgan, TaskId: "T-14", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
				ApprovalId: "a1", Gate: pb.Gate_GATE_OPEN_PR, Summary: "Open the pull request “feat(install): run inkd as a login agent” on example/inkwell?",
				Evidence: []string{"review ✓ by Rowan", "41/41 tests", "+142 −18", "$0.86"}, Options: []string{"Open and auto-merge", "Open only"}, Cost: usd(0.86), PullRequest: demoPR}}}},
			{ev: state(morgan, pb.MemberState_MEMBER_STATE_WAITING_ON_YOU)},
			{after: s, ev: taskState(kai, "T-15", pb.TaskState_TASK_STATE_DOING, "")},
			{ev: started("run-t15", "T-15", kai, pb.RunKind_RUN_KIND_CODING, pb.Provider_PROVIDER_ANTHROPIC, opus)},
			{after: s, run: "run-t15", out: "~Reading how launchctl unloads agents on macOS 27"},
			{after: 2 * s, ev: stepEv("run-t15", kai, 1, "Bash", "launchctl bootout gui/501 … : exit 5", 1200, true)},
			{after: s, run: "run-t15", out: "!Boot-out failed: 5: Input/output error"},
			{ev: &pb.Event{ActorId: "orchyd", TaskId: "T-15", Body: &pb.Event_TaskBehind{TaskBehind: &pb.TaskBehind{TaskId: "T-15",
				Estimate: &pb.Estimate{Minutes: 20, Tokens: 180_000}, Actual: &pb.Estimate{Minutes: 32, Tokens: 210_000}}}}},
			{ev: status(kai, "T-15", "T-14 plist", "T-15 uninstall", "back to Morgan for review", false, 25*time.Minute, "bootout differs on macOS 27; retrying the gui/ domain")},
		}
	},
	IdleRun: "run-t15", IdleTask: "T-15",
	Idle: []string{
		"~Trying bootout in the gui/ domain with the agent's label",
		"$ launchctl bootout gui/501/dev.inkwell.inkd",
		"$ launchctl print gui/501/dev.inkwell.inkd",
		"!Could not find service \"dev.inkwell.inkd\" in domain for user gui: 501",
		"~Unloaded. Checking the plist is removed and inkd stopped",
		"$ python -m pytest tests/test_uninstall.py -q",
		"...",
		"3 passed in 1.12s",
		"~Re-running the full suite before handing back",
		"$ make test",
	},
	Why: map[string]string{
		"a1": "Review passed, all tests are green and the diff stays inside T-14's contract. It's waiting only because opening a PR is yours to allow.",
		"a2": "You opened it without auto-merge, so merging it is yours to do. Its checks passed, and T-15 starts from main once it's in.",
	},
	Approvals: map[string]func(bool) []*pb.Event{
		"a1": func(ok bool) []*pb.Event {
			if !ok {
				return []*pb.Event{state(morgan, pb.MemberState_MEMBER_STATE_IDLE), chat(morgan, "Holding T-14's PR. Say when.")}
			}
			return []*pb.Event{
				{ActorId: "orchyd", TaskId: "T-14", Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: "a1", Gate: pb.Gate_GATE_OPEN_PR,
					Result: "opened the pull request for T-14; it merges once its checks pass", Url: "https://github.com/example/inkwell/pull/212"}}},
				state(morgan, pb.MemberState_MEMBER_STATE_IDLE),
				chat(morgan, "PR #212 is open with rebase auto-merge. Kai stays on T-15."),
				demoPull(pb.PullRequestState_PULL_REQUEST_STATE_RETRYING, "started “Test on macOS” again on the pull request for T-14 (1 of 3): GitHub couldn't run it, so it says nothing about the code"),
			}
		},
		"a1/1": func(bool) []*pb.Event {
			open := proto.CloneOf(demoPR)
			open.Url = "https://github.com/example/inkwell/pull/212"
			return []*pb.Event{
				{ActorId: "orchyd", TaskId: "T-14", Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: "a1", Gate: pb.Gate_GATE_OPEN_PR,
					Result: "opened the pull request for T-14", Url: open.Url}}},
				state(morgan, pb.MemberState_MEMBER_STATE_IDLE),
				demoPull(pb.PullRequestState_PULL_REQUEST_STATE_PASSED, "saw every check pass on the pull request for T-14. It doesn't merge by itself, so merging it is up to you"),
				{ActorId: "orchyd", TaskId: "T-14", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
					ApprovalId: "a2", Gate: pb.Gate_GATE_MERGE, Summary: "Merge the pull request “feat(install): run inkd as a login agent” into main on example/inkwell?",
					Evidence: []string{"every check passed", "2 commits", "3 files", "+142 −18"}, Options: []string{"Merge it"}, PullRequest: open}}},
			}
		},
		"a2": func(ok bool) []*pb.Event {
			if !ok {
				return nil
			}
			return []*pb.Event{
				{ActorId: "orchyd", TaskId: "T-14", Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: "a2", Gate: pb.Gate_GATE_MERGE,
					Result: "merged the pull request for T-14", Url: "https://github.com/example/inkwell/pull/212"}}},
				demoPull(pb.PullRequestState_PULL_REQUEST_STATE_MERGED, "saw the pull request for T-14 merge"),
			}
		},
	},
	Replies: map[string]string{
		morgan: "The install part is done; uninstall is running late.\n- What's wrong:\n  - macOS 27 stops the agent differently, so Kai is trying another way\n  - about 12 minutes behind\n- What I need from you:\n  - your OK to open the pull request",
		kai:    "On T-15 uninstall: bootout behaves differently on macOS 27, retrying in the gui/ domain. ETA ~25 min.",
		rowan:  "T-14 passed: 41/41, only the listed files changed. Nothing waiting on me now.",
	},
}

// atlas: the full four-role crew; Quinn needs you to pick a migration plan
// while Kai keeps to the parts both plans share.
var atlas = Scenario{
	ID: "demo-atlas", Lead: morgan,
	Seed: func() []*pb.Event {
		return join(
			[]*pb.Event{created("atlas", "#5CC8FF", "github.com/example/atlas", pb.Isolation_ISOLATION_LINUX_VM, 15)},
			crew(true),
			goal("q1", "Settings store to SQLite", 120, 1_100_000, 5.4, 7),
			[]*pb.Event{
				taskFor(quinn, "T-1", "migration plan", 20, 120_000, "docs/settings-store.md"),
				task("T-2", "SQLite schema", 25, 200_000, "store/schema.sql", "store/store.go"),
				after(task("T-3", "copy settings across", 40, 380_000, "store/migrate.go", "store/migrate_test.go"), "T-2"),
				after(task("T-4", "remove the JSON store", 20, 160_000, "settings/json.go"), "T-3"),
				decided("d1", "One SQLite file per profile, WAL mode", "matches how atlas already keeps one folder per profile"),
				taskState(quinn, "T-1", pb.TaskState_TASK_STATE_DONE, "plan written"),
				handedIn(kai, "T-2", "Settings have a SQLite store of their own.", file("store/schema.sql", 38, 0), file("store/store.go", 121, 9), file("store/store_test.go", 96, 0)),
				taskState(rowan, "T-2", pb.TaskState_TASK_STATE_DONE, "schema reviewed, 18/18 tests"),
				chat(morgan, "T-2 is in. Kai starts on T-3; Quinn has a question for you about cut-over."),
			})
	},
	Steps: func() []step {
		r := "run-n3"
		return []step{
			{after: s, ev: state(kai, pb.MemberState_MEMBER_STATE_WORKING)},
			{ev: taskState(kai, "T-3", pb.TaskState_TASK_STATE_DOING, "")},
			{ev: started(r, "T-3", kai, pb.RunKind_RUN_KIND_CODING, anthropic, opus)},
			{after: s, run: r, out: "~Reading the JSON store and the new schema"},
			{after: s, ev: stepEv(r, kai, 1, "Read", "settings/json.go, store/schema.sql", 1100, false)},
			{after: 2 * s, ev: state(quinn, pb.MemberState_MEMBER_STATE_THINKING)},
			{after: 3 * s, ev: ask("n1", quinn, "T-3", pb.Gate_GATE_DECISION,
				"Cut-over: migrate in place (A, recommended) or dual-write for a week (B)?",
				[]string{"A: 1 PR, ~10 min downtime", "B: 3 PRs, no downtime", "41k settings rows"},
				[]string{"Migrate in place", "Dual-write for a week"}, 0)},
			{ev: state(quinn, pb.MemberState_MEMBER_STATE_WAITING_ON_YOU)},
			{ev: chat(quinn, "Kai keeps to what both plans share (the copy and its tests) until you pick.")},
			{after: s, run: r, out: "~Writing the copier; it's the same under both plans"},
			{after: 2 * s, ev: stepEv(r, kai, 2, "Edit", "store/migrate.go (+164)", 3800, false)},
			{after: s, run: r, out: "$ go test ./store/... -run Migrate"},
			{after: 2 * s, run: r, out: "ok  \tatlas/store\t0.84s"},
			{ev: stepEv(r, kai, 3, "Bash", "go test ./store/...: ok", 2100, false)},
			{ev: status(kai, "T-3", "T-2 schema", "T-3 copier", "T-4 once the plan is picked", true, 35*time.Minute, "")},
		}
	},
	IdleRun: "run-n3", IdleTask: "T-3",
	Idle: []string{
		"~Copying a sample profile end to end",
		"$ go run ./cmd/migrate --dry-run --profile sample",
		"read 41,203 rows from settings.json",
		"would write 41,203 rows to settings.sqlite",
		"!warning: 12 keys have mixed types; storing as text",
		"~Adding a test for the mixed-type keys",
		"$ go test ./store/... -run MixedTypes",
		"ok  \tatlas/store\t0.31s",
	},
	Why: map[string]string{"n1": "In place is one PR with a simple rollback for about ten minutes of downtime. Dual-write avoids the downtime but is three PRs and a week of two stores to keep in step."},
	Approvals: map[string]func(bool) []*pb.Event{
		"n1": func(ok bool) []*pb.Event {
			if !ok {
				return []*pb.Event{state(quinn, pb.MemberState_MEMBER_STATE_IDLE), chat(quinn, "Holding the cut-over plan. Kai stays on the copier.")}
			}
			return []*pb.Event{
				{ActorId: quinn, Body: &pb.Event_DecisionMade{DecisionMade: &pb.DecisionMade{DecisionId: "d2",
					What: "Migrate in place with ~10 min downtime", Why: "your call: one PR, simpler rollback"}}},
				state(quinn, pb.MemberState_MEMBER_STATE_IDLE),
				chat(quinn, "In place it is. T-3's contract now includes the downtime window; T-4 follows straight after."),
			}
		},
	},
	Replies: map[string]string{
		morgan: "On track: T-3 is under way, and Quinn needs your pick on the cut-over to plan T-4.",
		quinn:  "A is one PR and ~10 min of downtime; B avoids downtime but costs two more PRs and a week of dual writes. I recommend A.",
		kai:    "Copier written and tested on a sample profile; 12 keys with mixed types are stored as text.",
		rowan:  "T-2 passed. I'll review T-3 when Kai hands it over.",
	},
}

// ballot: Kai fans tasks out to two subagents, one falls behind, and the goal
// needs more budget to finish.
var ballot = Scenario{
	ID: "demo-ballot", Lead: morgan,
	Seed: func() []*pb.Event {
		return join(
			[]*pb.Event{created("ballot", "#B79CFF", "local: ~/dev/ballot", pb.Isolation_ISOLATION_LINUX_VM, 5)},
			crew(false),
			[]*pb.Event{subagent(kai1, "Kai·1", kai, opus), subagent(kai2, "Kai·2", kai, opus)},
			goal("q1", "Ranked-choice results", 70, 600_000, 2.6, 3),
			[]*pb.Event{
				taskFor(kai2, "T-6", "ballot format", 15, 90_000, "lib/ballot.js"),
				task("T-7", "round runner", 30, 260_000, "lib/rounds.js"),
				taskFor(kai1, "T-8", "vote tally", 20, 150_000, "lib/tally.js", "test/tally.test.js"),
				handedIn(kai2, "T-6", "Ballots can rank their choices.", file("lib/ballot.js", 88, 4)),
				taskState(rowan, "T-6", pb.TaskState_TASK_STATE_DONE, "format reviewed"),
				started("run-s6", "T-6", kai2, pb.RunKind_RUN_KIND_CODING, anthropic, opus),
				finished("run-s6", kai2, "T-6", 0.74, 160_000, 8_000, "ballot format with ranked choices", "dry run: 3 ballots", 88, 4),
				{ActorId: "orchyd", Body: &pb.Event_SubagentFinished{SubagentFinished: &pb.SubagentFinished{SubagentId: kai2, Result: pb.RunResult_RUN_RESULT_OK}}},
				started("run-s6r", "T-6", rowan, pb.RunKind_RUN_KIND_CHECK, openai, astra),
				finished("run-s6r", rowan, "T-6", 0.22, 70_000, 1_500, "format matches the plan", "dry run", 0, 0),
				{ActorId: rowan, Body: &pb.Event_NoticeAdded{NoticeAdded: &pb.NoticeAdded{NoticeId: "o1", What: "An empty ballot counts as a vote for no one, and still raises the turnout.", Where: "lib/ballot.js"}}},
				chat(morgan, "T-6 is in. Kai takes T-7 and hands T-8 to Kai·1 so they run side by side."),
			})
	},
	Steps: func() []step {
		r7, r8 := "run-s7", "run-s8"
		return []step{
			{after: s, ev: state(kai, pb.MemberState_MEMBER_STATE_WORKING)},
			{ev: state(kai1, pb.MemberState_MEMBER_STATE_WORKING)},
			{ev: taskState(kai, "T-7", pb.TaskState_TASK_STATE_DOING, "")},
			{ev: taskState(kai1, "T-8", pb.TaskState_TASK_STATE_DOING, "")},
			{ev: started(r7, "T-7", kai, pb.RunKind_RUN_KIND_CODING, anthropic, opus)},
			{ev: started(r8, "T-8", kai1, pb.RunKind_RUN_KIND_CODING, anthropic, opus)},
			{after: s, run: r8, out: "~Tallying votes per round, with ties going to the earliest ballot"},
			{after: s, ev: stepEv(r8, kai1, 1, "Edit", "lib/tally.js (+61)", 2400, false)},
			{after: s, run: r8, out: "$ node --test test/tally.test.js"},
			{after: s, run: r8, out: "!not ok 3 - a tie between three candidates"},
			{ev: stepEv(r8, kai1, 2, "Bash", "node --test: 1 of 6 failed", 1900, true)},
			{after: s, run: r7, out: "~Eliminating the last candidate each round"},
			{after: s, ev: stepEv(r7, kai, 1, "Edit", "lib/rounds.js (+112 −9)", 3100, false)},
			{after: 2 * s, ev: behind("T-8", 20, 31)},
			{ev: status(kai, "T-8", "T-6 ballot format", "T-7 rounds, T-8 via Kai·1", "hand both to Rowan", false, 30*time.Minute, "T-8's tie rule needs a third pass")},
			{after: 2 * s, ev: ask("s1", morgan, "", pb.Gate_GATE_SPEND_PAST_BUDGET,
				"Raise the goal budget from $3 to $5 to finish ranked-choice results?",
				[]string{"92% of $3 spent", "1 of 3 tasks done", "est. $1.60 left"},
				[]string{"Raise to $5", "Stop at $3"}, 2)},
			{ev: state(morgan, pb.MemberState_MEMBER_STATE_WAITING_ON_YOU)},
		}
	},
	IdleRun: "run-s8", IdleTask: "T-8",
	Idle: []string{
		"~Trying ties broken by first-choice votes instead",
		"$ node --test test/tally.test.js",
		"ok 1 - unanimous",
		"ok 2 - two against one",
		"!not ok 3 - a tie between three candidates",
		"~Asking Kai whether a tie should eliminate both candidates",
	},
	Why: map[string]string{"s1": "T-8's tie rule took longer than its estimate, so $3 won't cover finishing and reviewing it. Stopping now closes the goal with T-7 and T-8 unfinished."},
	Approvals: map[string]func(bool) []*pb.Event{
		"s1": func(ok bool) []*pb.Event {
			if !ok {
				return []*pb.Event{state(morgan, pb.MemberState_MEMBER_STATE_IDLE),
					chat(morgan, "Stopped at $3, so this goal is closed with T-7 and T-8 unfinished. Say so if you want them later."),
					{ActorId: morgan, Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_DROPPED, Reason: "stopped at its budget"}}}}
			}
			return []*pb.Event{
				{ActorId: morgan, Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: "s1", Gate: pb.Gate_GATE_SPEND_PAST_BUDGET,
					Result: "Goal budget raised to $5"}}},
				state(morgan, pb.MemberState_MEMBER_STATE_IDLE),
				chat(morgan, "Budget is $5 now. Kai·1 keeps going on T-8's tie rule."),
			}
		},
	},
	Replies: map[string]string{
		morgan: "Behind on T-8 (+11 min): ties between candidates need a rule. The goal needs ~$1.60 more; that's waiting on you.",
		kai:    "T-7 is nearly done; Kai·1 is on T-8's tie rule. Both go to Rowan together.",
		rowan:  "T-6 passed. Nothing waiting on me.",
	},
}

// Diff is what a task's change looks like in the demo, where there is no branch.
func Diff(task string) string {
	if task != "T-2" {
		return ""
	}
	return `diff --git a/store/schema.sql b/store/schema.sql
new file mode 100644
--- /dev/null
+++ b/store/schema.sql
@@ -0,0 +1,5 @@
+CREATE TABLE settings (
+	profile TEXT NOT NULL,
+	key     TEXT NOT NULL,
+	value   TEXT NOT NULL
+);
diff --git a/store/store.go b/store/store.go
--- a/store/store.go
+++ b/store/store.go
@@ -12,7 +12,9 @@ func Open(dir string) (*Store, error) {
 	path := filepath.Join(dir, "settings")
-	b, err := os.ReadFile(path + ".json")
+	db, err := sql.Open("sqlite", path+".sqlite")
 	if err != nil {
 		return nil, err
 	}
+	db.SetMaxOpenConns(1)
+	return &Store{db: db}, nil
`
}
