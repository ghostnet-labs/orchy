// Package demo plays scripted crews in rooms, through the same event log real
// agents write to, so the UIs can be built and checked before any model is
// wired in. `orchyd --demo` plays every scenario in Scenarios, one room each.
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
	quinn  = "quinn"
	kai    = "kai"
	kai1   = "kai-1"
	kai2   = "kai-2"
	rowan  = "rowan"
	you    = "you"
)

// Scenario is one room's script.
type Scenario struct {
	ID    string
	Seed  func() []*pb.Event // the room's history before the script starts
	Steps func() []step      // played once, in real time
	// After the script, Idle lines stream on IdleRun, and orchyd heartbeats
	// for IdleTask every 15 minutes.
	IdleRun, IdleTask string
	Idle              []string
	// Answers to the person: per approval id, and per member for a chat.
	Approvals map[string]func(approved bool) []*pb.Event
	Why       map[string]string // the reason, per approval id, when asked why
	Replies   map[string]string
	Lead      string // who answers when no one is @mentioned
}

type player struct {
	r     *room.Room
	sc    Scenario
	speed float64 // 1 is real time; tests run faster
	queue int
}

// Play seeds an empty room, plays its script once someone opens it, so that
// they see it from the start, then keeps the last run's
// output going and answers the person until ctx ends. A room played before
// picks up where its script left off.
func Play(ctx context.Context, r *room.Room, sc Scenario, speed float64) error {
	p := &player{r: r, sc: sc, speed: speed, queue: 1}
	seed := sc.Seed()
	fresh := r.LastSeq() <= int64(len(seed)) // nothing played yet
	if r.LastSeq() == 0 {
		for _, ev := range seed {
			if err := p.add(ctx, ev); err != nil {
				return err
			}
		}
	}
	_, sub, err := r.Subscribe(ctx, r.LastSeq(), false)
	if err != nil {
		return err
	}
	defer r.Unsubscribe(sub)
	go p.answer(ctx, sub)
	for fresh && !r.Watched() {
		if err := p.wait(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
	if fresh {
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

// step is one beat of a script: an event, or a line of output on a run.
type step struct {
	after time.Duration
	ev    *pb.Event
	out   string // "!" marks stderr, "~" narration
	run   string
}

func (p *player) script(ctx context.Context) error {
	for _, st := range p.sc.Steps() {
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

func (p *player) idle(ctx context.Context) error {
	for i := 0; ; i++ {
		if err := p.wait(ctx, 1500*time.Millisecond); err != nil {
			return nil
		}
		if len(p.sc.Idle) > 0 {
			if err := p.output(ctx, p.sc.IdleRun, p.sc.Idle[i%len(p.sc.Idle)]); err != nil {
				return err
			}
		}
		if i%600 == 599 { // every 15 minutes, the room's default heartbeat
			if err := p.add(ctx, &pb.Event{ActorId: "orchyd", TaskId: p.sc.IdleTask, Body: &pb.Event_HeartbeatPosted{HeartbeatPosted: &pb.HeartbeatPosted{
				Text: fmt.Sprintf("no change since the last update, still on %s", p.sc.IdleTask)}}}); err != nil {
				return err
			}
		}
	}
}

var alias = map[string]string{
	morgan: morgan, "director": morgan, quinn: quinn, "lead": quinn, "techlead": quinn,
	kai: kai, "engineer": kai, rowan: rowan, "reviewer": rowan,
}

// answer replies to the person: the agent they @mention, otherwise the lead.
func (p *player) answer(ctx context.Context, sub *room.Sub) {
	for f := range sub.C {
		ev := f.GetEvent()
		if ev == nil || ev.ActorId != you {
			continue
		}
		var reply []*pb.Event
		switch b := ev.Body.(type) {
		case *pb.Event_MessagePosted:
			who := p.sc.Lead
			if to, err := p.r.Event(ctx, b.MessagePosted.ReplyTo); err == nil && p.sc.Replies[to.ActorId] != "" {
				who = to.ActorId
			}
			for _, m := range b.MessagePosted.Mentions {
				if w, ok := alias[m]; ok && p.sc.Replies[w] != "" {
					who = w
				}
			}
			m := b.MessagePosted
			switch m.Kind {
			case pb.MessageKind_MESSAGE_KIND_QUEUE:
				p.queue++
				reply = append(reply,
					&pb.Event{ActorId: morgan, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{
						ItemId: ulid.Make().String(), Text: m.Text, Position: int32(p.queue)}}},
					chat(morgan, fmt.Sprintf("Queued as #%d, after the active goal. I'll estimate it when it's next.", p.queue)))
			case pb.MessageKind_MESSAGE_KIND_STEER:
				reply = append(reply, chat(morgan, "Steer noted; it's taken at the next safe point between steps."))
			default:
				reply = append(reply, chat(who, p.sc.Replies[who]))
			}
			if ev.ThreadId != "" {
				last := reply[len(reply)-1]
				last.ThreadId, last.GetMessagePosted().ReplyTo = ev.ThreadId, ev.Id
			}
		case *pb.Event_ApprovalAnswered:
			id := b.ApprovalAnswered.ApprovalId
			other := fmt.Sprintf("%s/%d", id, b.ApprovalAnswered.ChosenOption) // an option scripted for itself
			if b.ApprovalAnswered.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY {
				reply = append(reply, chat(p.sc.Lead, p.sc.Why[id]))
			} else if f := p.sc.Approvals[other]; f != nil && b.ApprovalAnswered.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION {
				reply = f(true)
			} else if f, ok := p.sc.Approvals[id]; ok {
				reply = f(b.ApprovalAnswered.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE)
			}
		case *pb.Event_RoomPaused:
			reply = append(reply, chat(morgan, "Room paused. Work stopped at a safe point; nothing is lost."))
		case *pb.Event_RoomResumed:
			reply = append(reply, chat(morgan, "Resumed where we left off."))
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
					log.Printf("demo %s: %v", p.sc.ID, err)
					return
				}
			}
		}()
	}
}

// Event helpers for the scenarios.

func usd(d float64) *pb.Money { return &pb.Money{Micros: int64(d * 1e6)} }

func created(name, colour, repo string, iso pb.Isolation, capUSD float64) *pb.Event {
	return &pb.Event{ActorId: you, Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{
		Name: name, Colour: colour, Isolation: iso, Repo: &pb.RepoBinding{Url: repo, BaseBranch: "main"},
		Settings: &pb.RoomSettings{
			DailyCap: usd(capUSD), HeartbeatMinutes: 15, ActiveGoalLimit: 1, HopLimit: 8, FixAttempts: 3, PeerConsults: 2,
			ConsultTokens: 50_000, TaskBudgetFactor: 1.5, NeedsYouReminderMinutes: 30, SummaryAfterMessages: 30, SummaryAfterTokens: 20_000,
		}}}}
}

func member(id, name string, role pb.Role, prov pb.Provider, model string, effort pb.Effort, budget float64, ctxCap int64) *pb.Event {
	return &pb.Event{ActorId: you, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
		Name: name, Role: role, Provider: prov, Model: model, Effort: effort, Budget: usd(budget), ContextCapTokens: ctxCap}}}}
}

func subagent(id, name, parent, model string) *pb.Event {
	return &pb.Event{ActorId: parent, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
		Name: name, Role: pb.Role_ROLE_SUBAGENT, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: model, Effort: pb.Effort_EFFORT_MEDIUM, ParentId: parent}}}}
}

func person() *pb.Event { return member(you, "You", pb.Role_ROLE_PERSON, 0, "", 0, 0, 0) }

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

func goal(item, title string, mins int32, tokens int64, cost, budget float64) []*pb.Event {
	return []*pb.Event{
		{ActorId: morgan, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: item, Text: title, Position: 1,
			Estimate: &pb.Estimate{Minutes: mins, Tokens: tokens}, CostEstimate: usd(cost)}}},
		{ActorId: morgan, Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", QueueItemId: item, Title: title, Budget: usd(budget)}}},
	}
}

func task(id, title string, mins int32, tokens int64, files ...string) *pb.Event {
	return taskFor(kai, id, title, mins, tokens, files...)
}

func taskFor(owner, id, title string, mins int32, tokens int64, files ...string) *pb.Event {
	return &pb.Event{ActorId: morgan, TaskId: id, Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{
		TaskId: id, GoalId: "g1", Title: title, OwnerId: owner,
		Contract: &pb.Contract{Files: files, Estimate: &pb.Estimate{Minutes: mins, Tokens: tokens}}}}}
}

// after has a task wait for others.
func after(ev *pb.Event, tasks ...string) *pb.Event {
	ev.GetTaskCreated().DependsOn = tasks
	return ev
}

func taskState(actor, id string, s pb.TaskState, why string) *pb.Event {
	return &pb.Event{ActorId: actor, TaskId: id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: id, State: s, Reason: why}}}
}

// handedIn is a task given to review, with what its branch changes.
func handedIn(actor, id, why string, files ...*pb.FileChange) *pb.Event {
	ev := taskState(actor, id, pb.TaskState_TASK_STATE_REVIEW, why)
	ev.GetTaskStateChanged().Files = files
	return ev
}

func file(path string, added, removed int32) *pb.FileChange {
	return &pb.FileChange{Path: path, Added: added, Removed: removed}
}

func decided(id, what, why string) *pb.Event {
	return &pb.Event{ActorId: morgan, Body: &pb.Event_DecisionMade{DecisionMade: &pb.DecisionMade{DecisionId: id, What: what, Why: why, WithoutPerson: true}}}
}

func started(run, task, who string, kind pb.RunKind, prov pb.Provider, model string) *pb.Event {
	return &pb.Event{ActorId: who, TaskId: task, RunId: run, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{
		Kind: kind, MemberId: who, Provider: prov, Model: model, Effort: pb.Effort_EFFORT_HIGH, SessionId: "sess-" + run, ContextLimit: 200_000}}}
}

func stepEv(run, who string, i int32, tool, summary string, ms int64, failed bool) *pb.Event {
	return &pb.Event{ActorId: who, RunId: run, Body: &pb.Event_RunStep{RunStep: &pb.RunStep{
		Index: i, Tool: tool, Summary: summary, Started: timestamppb.Now(), DurationMs: ms, Failed: failed, ContextTokens: 31_000 + 16_400*int64(i)}}}
}

func finished(run, who, task string, cost float64, in, out int64, summary, check string, add, rm int32) *pb.Event {
	return &pb.Event{ActorId: who, TaskId: task, RunId: run, Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{
		Result: pb.RunResult_RUN_RESULT_OK, Tokens: &pb.TokenUsage{Input: in, Output: out, CacheRead: in / 2}, Cost: usd(cost),
		LatencyMs: 4100, Summary: summary, Check: check, LinesAdded: add, LinesRemoved: rm, ContextTokens: in / 2}}}
}

func status(who, task, done, doing, next string, onTrack bool, eta time.Duration, why string) *pb.Event {
	return &pb.Event{ActorId: who, TaskId: task, Body: &pb.Event_StatusPosted{StatusPosted: &pb.StatusPosted{
		Done: done, Doing: doing, Next: next, OnTrack: onTrack, Eta: timestamppb.New(time.Now().Add(eta)), BehindWhy: why}}}
}

func behind(task string, est, actual int32) *pb.Event {
	return &pb.Event{ActorId: "orchyd", TaskId: task, Body: &pb.Event_TaskBehind{TaskBehind: &pb.TaskBehind{TaskId: task,
		Estimate: &pb.Estimate{Minutes: est}, Actual: &pb.Estimate{Minutes: actual}}}}
}

func ask(id, actor, task string, gate pb.Gate, summary string, evidence, options []string, cost float64) *pb.Event {
	return &pb.Event{ActorId: actor, TaskId: task, Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
		ApprovalId: id, Gate: gate, Summary: summary, Evidence: evidence, Options: options, Cost: usd(cost)}}}
}
