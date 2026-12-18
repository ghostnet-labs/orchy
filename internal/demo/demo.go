// Package demo plays a scripted crew in a room, through the same event log
// real agents write to, so the UIs can be built and checked before any model
// is wired in. Start it with `orchyd --demo`.
package demo

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

const (
	morgan = "morgan"
	kai    = "kai"
	rowan  = "rowan"
	you    = "you"
)

type player struct {
	r     *room.Room
	speed float64 // 1 is real time; tests run faster
	queue int
}

// Run seeds an empty room with the crew and plays the script, then keeps the
// last run's output going and answers the person until ctx ends.
func Run(ctx context.Context, r *room.Room, speed float64) error {
	p := &player{r: r, speed: speed, queue: 1}
	fresh := r.LastSeq() == 0
	if fresh {
		if err := p.seed(ctx); err != nil {
			return err
		}
	}
	_, sub, err := r.Subscribe(ctx, r.LastSeq(), false)
	if err != nil {
		return err
	}
	defer r.Unsubscribe(sub)
	go p.answer(ctx, sub)
	if fresh { // a room played before picks up where the script left off
		if err := p.script(ctx); err != nil {
			return err
		}
	}
	return p.idle(ctx)
}

func (p *player) wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(time.Duration(float64(d) / p.speed))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (p *player) add(ctx context.Context, ev *pb.Event) error {
	_, err := p.r.Append(ctx, ev)
	return err
}

func usd(d float64) *pb.Money { return &pb.Money{Micros: int64(d * 1e6)} }

func member(id, name string, role pb.Role, prov pb.Provider, model string, effort pb.Effort, budget float64) *pb.Event {
	return &pb.Event{ActorId: you, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
		Name: name, Role: role, Provider: prov, Model: model, Effort: effort, Budget: usd(budget)}}}}
}

func msg(actor, thread string, kind pb.MessageKind, text string) *pb.Event {
	return &pb.Event{ActorId: actor, ThreadId: thread, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
		MessageId: ulid.Make().String(), Kind: kind, Text: text}}}
}

func chat(actor, text string) *pb.Event {
	return msg(actor, "", pb.MessageKind_MESSAGE_KIND_CHAT, text)
}

func state(id string, s pb.MemberState) *pb.Event {
	return &pb.Event{ActorId: "orchyd", Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{MemberId: id, State: s}}}
}

func task(id, title string, mins int32, tokens int64, files ...string) *pb.Event {
	return &pb.Event{ActorId: morgan, TaskId: id, Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{
		TaskId: id, GoalId: "g1", Title: title, OwnerId: kai,
		Contract: &pb.Contract{Files: files, Estimate: &pb.Estimate{Minutes: mins, Tokens: tokens}}}}}
}

func taskState(actor, id string, s pb.TaskState, why string) *pb.Event {
	return &pb.Event{ActorId: actor, TaskId: id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: id, State: s, Reason: why}}}
}

func (p *player) seed(ctx context.Context) error {
	evs := []*pb.Event{
		{ActorId: you, Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{
			Name: "supernova (demo)", Colour: "#D4FF3F", Isolation: pb.Isolation_ISOLATION_MACOS_VM,
			Repo:     &pb.RepoBinding{Url: "github.com/ghostnet-labs/supernova", BaseBranch: "main"},
			Settings: &pb.RoomSettings{DailyCap: usd(20), HeartbeatMinutes: 15, ActiveGoalLimit: 1, HopLimit: 8, FixAttempts: 3, PeerConsults: 2}}}},
		member(you, "You", pb.Role_ROLE_PERSON, 0, "", 0, 0),
		member(morgan, "Morgan", pb.Role_ROLE_DIRECTOR, pb.Provider_PROVIDER_ANTHROPIC, "claude-opus-5-5", pb.Effort_EFFORT_MEDIUM, 3),
		member(kai, "Kai", pb.Role_ROLE_ENGINEER, pb.Provider_PROVIDER_ANTHROPIC, "claude-opus-5-5", pb.Effort_EFFORT_HIGH, 12),
		member(rowan, "Rowan", pb.Role_ROLE_REVIEWER, pb.Provider_PROVIDER_OPENAI, "gpt-6.3-astra", pb.Effort_EFFORT_HIGH, 5),
		msg(you, "", pb.MessageKind_MESSAGE_KIND_QUEUE, "@morgan ship `orchy --install`: orchyd as a login agent, with --help and an uninstall."),
		{ActorId: morgan, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: "q1", Text: "orchy --install", Position: 1,
			Estimate: &pb.Estimate{Minutes: 95, Tokens: 900_000}, CostEstimate: usd(4.1)}}},
		{ActorId: morgan, Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", QueueItemId: "q1", Title: "orchy --install", Budget: usd(5.1)}}},
		task("T-12", "install command", 25, 220_000, "orchy/cli.py"),
		task("T-13", "--help text", 10, 60_000, "orchy/cli.py"),
		task("T-14", "launchd plist", 30, 300_000, "orchy/launchd.py", "tests/test_install.py"),
		task("T-15", "uninstall", 20, 180_000, "orchy/launchd.py"),
		{ActorId: morgan, Body: &pb.Event_DecisionMade{DecisionMade: &pb.DecisionMade{DecisionId: "d1",
			What: "Install as a per-user LaunchAgent, not a system daemon", Why: "no sudo, and it runs only while you are logged in", WithoutPerson: true}}},
		chat(morgan, "Goal started: orchy --install. 4 tasks for Kai, ~95 min, ~$4.10. Rowan reviews each."),
		taskState(kai, "T-12", pb.TaskState_TASK_STATE_DONE, "41/41 tests pass"),
		taskState(kai, "T-13", pb.TaskState_TASK_STATE_DONE, "help text matches the repo's format"),
	}
	for _, ev := range evs {
		if err := p.add(ctx, ev); err != nil {
			return err
		}
	}
	return nil
}

// step is one beat of the script: an event, or output on the current run.
type step struct {
	after time.Duration
	ev    *pb.Event
	out   string // a line of output on run, prefixed "!" for stderr, "~" for narration
	run   string
}

func (p *player) script(ctx context.Context) error {
	s := time.Second
	r1, r2, r3 := "run-t14", "run-t14-review", "run-t15"
	started := func(run, task, who string, kind pb.RunKind, prov pb.Provider, model string) *pb.Event {
		return &pb.Event{ActorId: who, TaskId: task, RunId: run, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{
			Kind: kind, MemberId: who, Provider: prov, Model: model, Effort: pb.Effort_EFFORT_HIGH, SessionId: "sess-" + run}}}
	}
	stepEv := func(run, who string, i int32, tool, summary string, ms int64, failed bool) *pb.Event {
		return &pb.Event{ActorId: who, RunId: run, Body: &pb.Event_RunStep{RunStep: &pb.RunStep{
			Index: i, Tool: tool, Summary: summary, Started: timestamppb.Now(), DurationMs: ms, Failed: failed}}}
	}
	finished := func(run, who, task string, cost float64, in, out int64, summary, check string, add, rm int32) *pb.Event {
		return &pb.Event{ActorId: who, TaskId: task, RunId: run, Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{
			Result: pb.RunResult_RUN_RESULT_OK, Tokens: &pb.TokenUsage{Input: in, Output: out, CacheRead: in / 2}, Cost: usd(cost),
			LatencyMs: 4100, Summary: summary, Check: check, LinesAdded: add, LinesRemoved: rm}}}
	}
	status := func(who, task, done, doing, next string, onTrack bool, eta time.Duration, why string) *pb.Event {
		return &pb.Event{ActorId: who, TaskId: task, Body: &pb.Event_StatusPosted{StatusPosted: &pb.StatusPosted{
			Done: done, Doing: doing, Next: next, OnTrack: onTrack, Eta: timestamppb.New(time.Now().Add(eta)), BehindWhy: why}}}
	}
	steps := []step{
		{after: 2 * s, ev: state(kai, pb.MemberState_MEMBER_STATE_WORKING)},
		{ev: taskState(kai, "T-14", pb.TaskState_TASK_STATE_DOING, "")},
		{ev: started(r1, "T-14", kai, pb.RunKind_RUN_KIND_CODING, pb.Provider_PROVIDER_ANTHROPIC, "claude-opus-5-5")},
		{ev: status(kai, "T-14", "T-12 install, T-13 help", "T-14 launchd plist", "T-15 uninstall", true, 66*time.Minute, "")},
		{after: s, run: r1, out: "~Reading the install command and launchd helpers"},
		{after: s, ev: stepEv(r1, kai, 1, "Read", "orchy/launchd.py, orchy/cli.py", 900, false)},
		{after: s, run: r1, out: "~Writing the plist with KeepAlive and RunAtLoad"},
		{after: 2 * s, ev: stepEv(r1, kai, 2, "Edit", "plist writer in orchy/launchd.py (+38 −4)", 2600, false)},
		{after: s, run: r1, out: "$ python -m pytest tests/test_install.py -q"},
		{after: s, run: r1, out: "..F."},
		{after: s, run: r1, out: "!FAILED tests/test_install.py::test_agent_starts - orchyd exited 127: command not found"},
		{ev: stepEv(r1, kai, 3, "Bash", "pytest tests/test_install.py: 1 failed", 3400, true)},
		{after: 2 * s, ev: &pb.Event{ActorId: kai, TaskId: "T-14", ThreadId: "c1", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{
			ConsultId: "c1", PeerId: rowan, Question: "orchyd starts from a shell but exits 127 under launchd. What differs?",
			Evidence: "exit 127 in launchd's log; `which orchyd` works in zsh"}}}},
		{ev: stepEv(r1, kai, 4, "ask_peer", "Rowan: passes in a shell, fails under launchd", 300, false)},
		{after: 4 * s, ev: &pb.Event{ActorId: rowan, TaskId: "T-14", ThreadId: "c1", Body: &pb.Event_ConsultReplied{ConsultReplied: &pb.ConsultReplied{
			ConsultId: "c1", Diagnosis: "launchd starts agents with PATH=/usr/bin:/bin:/usr/sbin:/sbin, so /opt/homebrew/bin is missing. Set PATH in the plist's EnvironmentVariables.",
			Confidence: "high"}}}},
		{after: s, run: r1, out: "~Rowan: launchd's PATH lacks Homebrew. Setting it in the plist"},
		{after: 2 * s, ev: stepEv(r1, kai, 5, "Edit", "EnvironmentVariables.PATH in the plist (+6)", 1800, false)},
		{after: s, run: r1, out: "$ python -m pytest tests/test_install.py -q"},
		{after: s, run: r1, out: "...."},
		{after: s, run: r1, out: "4 passed in 2.31s"},
		{ev: stepEv(r1, kai, 6, "Bash", "pytest tests/test_install.py: 4 passed", 2300, false)},
		{ev: &pb.Event{ActorId: kai, TaskId: "T-14", Body: &pb.Event_FixRecorded{FixRecorded: &pb.FixRecorded{
			Cause: "launchd's PATH lacked /opt/homebrew/bin", Fix: "the plist sets PATH", Check: "test_agent_starts ✗ → ✓"}}}},
		{after: s, ev: finished(r1, kai, "T-14", 0.86, 182_000, 9_400, "plist writer with KeepAlive and PATH", "41/41 tests pass", 142, 18)},
		{ev: taskState(kai, "T-14", pb.TaskState_TASK_STATE_REVIEW, "")},
		{ev: state(rowan, pb.MemberState_MEMBER_STATE_WORKING)},
		{ev: started(r2, "T-14", rowan, pb.RunKind_RUN_KIND_CHECK, pb.Provider_PROVIDER_OPENAI, "gpt-6.3-astra")},
		{after: s, run: r2, out: "$ ./setup.sh --test"},
		{after: 2 * s, run: r2, out: "Syntax ✓  Lint ✓  Regression 41/41 ✓"},
		{ev: stepEv(r2, rowan, 1, "Bash", "./setup.sh --test: 41/41", 5200, false)},
		{after: 2 * s, ev: stepEv(r2, rowan, 2, "Read", "diff against T-14's criteria and files", 2100, false)},
		{after: s, ev: finished(r2, rowan, "T-14", 0.31, 96_000, 2_100, "Meets the criteria; only the listed files changed", "41/41 tests pass", 0, 0)},
		{ev: taskState(rowan, "T-14", pb.TaskState_TASK_STATE_DONE, "review passed")},
		{ev: state(rowan, pb.MemberState_MEMBER_STATE_IDLE)},
		{ev: &pb.Event{ActorId: morgan, TaskId: "T-14", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
			ApprovalId: "a1", Gate: pb.Gate_GATE_OPEN_PR, Summary: "T-14 passed review. Open a PR from feat/orchy-install?",
			Evidence: []string{"review ✓ by Rowan", "41/41 tests", "+142 −18", "$0.86"}, Options: []string{"Open the PR", "Hold"}, RecommendedOption: 0, Cost: usd(0.86)}}}},
		{ev: state(morgan, pb.MemberState_MEMBER_STATE_WAITING_ON_YOU)},
		{after: s, ev: taskState(kai, "T-15", pb.TaskState_TASK_STATE_DOING, "")},
		{ev: started(r3, "T-15", kai, pb.RunKind_RUN_KIND_CODING, pb.Provider_PROVIDER_ANTHROPIC, "claude-opus-5-5")},
		{after: s, run: r3, out: "~Reading how launchctl unloads agents on macOS 27"},
		{after: 2 * s, ev: stepEv(r3, kai, 1, "Bash", "launchctl bootout gui/501 … : exit 5", 1200, true)},
		{after: s, run: r3, out: "!Boot-out failed: 5: Input/output error"},
		{ev: &pb.Event{ActorId: "orchyd", TaskId: "T-15", Body: &pb.Event_TaskBehind{TaskBehind: &pb.TaskBehind{TaskId: "T-15",
			Estimate: &pb.Estimate{Minutes: 20, Tokens: 180_000}, Actual: &pb.Estimate{Minutes: 32, Tokens: 210_000}}}}},
		{ev: status(kai, "T-15", "T-14 plist", "T-15 uninstall", "back to Morgan for review", false, 25*time.Minute, "bootout differs on macOS 27; retrying the gui/ domain")},
	}
	for _, st := range steps {
		if err := p.wait(ctx, st.after); err != nil {
			return err
		}
		if st.ev != nil {
			if err := p.add(ctx, st.ev); err != nil {
				return err
			}
		} else if err := p.output(ctx, st.run, st.out); err != nil {
			return err
		}
	}
	return nil
}

func (p *player) output(ctx context.Context, run, line string) error {
	stream := pb.OutputStream_OUTPUT_STREAM_STDOUT
	switch {
	case strings.HasPrefix(line, "!"):
		stream, line = pb.OutputStream_OUTPUT_STREAM_STDERR, line[1:]
	case strings.HasPrefix(line, "~"):
		stream, line = pb.OutputStream_OUTPUT_STREAM_NARRATION, line[1:]
	}
	return p.r.AppendOutput(ctx, run, stream, []byte(line+"\n"))
}

// idle keeps T-15's run producing output and posts a heartbeat now and then.
func (p *player) idle(ctx context.Context) error {
	lines := []string{
		"~Trying bootout in the gui/ domain with the agent's label",
		"$ launchctl bootout gui/501/dev.orchy.orchyd",
		"$ launchctl print gui/501/dev.orchy.orchyd",
		"!Could not find service \"dev.orchy.orchyd\" in domain for user gui: 501",
		"~Unloaded. Checking the plist is removed and orchyd stopped",
		"$ python -m pytest tests/test_uninstall.py -q",
		"...",
		"3 passed in 1.12s",
		"~Re-running the full suite before handing back",
		"$ ./setup.sh --test",
	}
	for i := 0; ; i++ {
		if err := p.wait(ctx, 1500*time.Millisecond); err != nil {
			return nil
		}
		if err := p.output(ctx, "run-t15", lines[i%len(lines)]); err != nil {
			return err
		}
		if i%600 == 599 { // every 15 minutes, the room's default heartbeat
			if err := p.add(ctx, &pb.Event{ActorId: "orchyd", TaskId: "T-15", Body: &pb.Event_HeartbeatPosted{HeartbeatPosted: &pb.HeartbeatPosted{
				Text: "no change since the last update, still on T-15 uninstall"}}}); err != nil {
				return err
			}
		}
	}
}

var alias = map[string]string{morgan: morgan, "director": morgan, kai: kai, "engineer": kai, rowan: rowan, "reviewer": rowan}

// answer replies to the person: the agent they @mention, otherwise Morgan.
func (p *player) answer(ctx context.Context, sub *room.Sub) {
	for f := range sub.C {
		ev := f.GetEvent()
		if ev == nil || ev.ActorId != you {
			continue
		}
		var reply []*pb.Event
		switch b := ev.Body.(type) {
		case *pb.Event_MessagePosted:
			who := morgan
			for _, m := range b.MessagePosted.Mentions {
				if w, ok := alias[m]; ok {
					who = w
				}
			}
			if b.MessagePosted.Kind == pb.MessageKind_MESSAGE_KIND_QUEUE {
				reply = append(reply, &pb.Event{ActorId: morgan, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{
					ItemId: ulid.Make().String(), Text: b.MessagePosted.Text, Position: int32(p.queue + 1)}}})
			}
			reply = append(reply, chat(who, replyTo(who, b.MessagePosted, &p.queue)))
		case *pb.Event_ApprovalAnswered:
			if b.ApprovalAnswered.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE {
				reply = append(reply,
					&pb.Event{ActorId: morgan, Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: b.ApprovalAnswered.ApprovalId,
						Gate: pb.Gate_GATE_OPEN_PR, Result: "PR #212 opened with rebase auto-merge", Url: "https://github.com/ghostnet-labs/supernova/pull/212"}}},
					state(morgan, pb.MemberState_MEMBER_STATE_IDLE),
					chat(morgan, "PR #212 is open with rebase auto-merge. Kai stays on T-15."))
			} else {
				reply = append(reply, state(morgan, pb.MemberState_MEMBER_STATE_IDLE), chat(morgan, "Holding T-14's PR. Say when."))
			}
		case *pb.Event_RoomPaused:
			reply = append(reply, chat(morgan, "Room paused. Kai stopped at a safe point; nothing is lost."))
		case *pb.Event_RoomResumed:
			reply = append(reply, chat(morgan, "Resumed. Kai is back on T-15."))
		}
		if len(reply) == 0 {
			continue
		}
		go func() {
			if p.wait(ctx, 1200*time.Millisecond) != nil {
				return
			}
			for _, ev := range reply {
				if err := p.add(ctx, ev); err != nil {
					log.Printf("demo: %v", err)
					return
				}
			}
		}()
	}
}

func replyTo(who string, m *pb.MessagePosted, queue *int) string {
	switch {
	case m.Kind == pb.MessageKind_MESSAGE_KIND_QUEUE:
		*queue++
		return fmt.Sprintf("Queued as #%d, after orchy --install. I'll estimate it when it's next.", *queue)
	case m.Kind == pb.MessageKind_MESSAGE_KIND_STEER:
		return "Steer noted; Kai takes it at the next safe point between steps."
	case who == kai:
		return "On T-15 uninstall: bootout behaves differently on macOS 27, retrying in the gui/ domain. ETA ~25 min."
	case who == rowan:
		return "T-14 passed: 41/41, only the listed files changed. Nothing waiting on me now."
	default:
		return "On track except T-15 (+12 min, bootout on macOS 27). T-14 waits on your OK to open its PR."
	}
}
