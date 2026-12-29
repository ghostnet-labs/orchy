package crew

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// still is a crew that doesn't run, on a room with these events.
func still(t testing.TB, evs ...*pb.Event) (*Crew, func(...*pb.Event)) {
	t.Helper()
	r, err := room.Open(filepath.Join(t.TempDir(), "r.sqlite"), "r")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	add := func(evs ...*pb.Event) {
		for _, ev := range evs {
			if _, err := r.Append(context.Background(), ev); err != nil {
				t.Error(err)
			}
		}
	}
	add(evs...)
	return New(r, nil), add
}

func record(t testing.TB, c *Crew) []*pb.Event {
	t.Helper()
	evs, err := c.room.Since(context.Background(), 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// same compares all of two states. A protobuf message notes its type in itself
// when it is first copied, which isn't part of what it says, so all do first.
func same(a, b *state) bool {
	for _, s := range []*state{a, b} {
		for _, t := range s.tasks {
			t.contract.ProtoReflect()
			t.pr.PullRequest.ProtoReflect()
		}
		for _, x := range s.approvals {
			x.pr.ProtoReflect()
		}
	}
	return reflect.DeepEqual(a, b)
}

// kept is a state, and where the record ended when it was handed out.
type kept struct {
	*state
	at int64
}

// eventful is a record that puts something in every part of a state, and then
// changes what it can.
func eventful() []*pb.Event {
	const (
		todo, review, done = pb.TaskState_TASK_STATE_TODO, pb.TaskState_TASK_STATE_REVIEW, pb.TaskState_TASK_STATE_DONE
		coding             = pb.RunKind_RUN_KIND_CODING
	)
	config := func(name string, role pb.Role) *pb.MemberConfig { return &pb.MemberConfig{Name: name, Role: role} }
	contract := func(what string) *pb.Contract {
		return &pb.Contract{Criteria: []string{what}, Estimate: &pb.Estimate{Minutes: 20}}
	}
	moved := func(task string, st pb.TaskState) *pb.Event {
		return &pb.Event{ActorId: "rowan", TaskId: task, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: task, State: st, Reason: "so"}}}
	}
	queued := func(id, repeat string) *pb.Event {
		return &pb.Event{ActorId: person, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: id, Text: "do " + id, RepeatId: repeat}}}
	}
	repeats := func(id, text string) *pb.Event {
		return &pb.Event{ActorId: person, Body: &pb.Event_RepeatSet{RepeatSet: &pb.RepeatSet{RepeatId: id, Text: text, Days: []int32{1}, OpenPr: true}}}
	}
	started := func(run, task string) *pb.Event {
		return &pb.Event{ActorId: "kai", RunId: run, TaskId: task, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{Kind: coding, MemberId: "kai"}}}
	}
	costs := func(run string, n int64) *pb.Event {
		return &pb.Event{ActorId: daemon, RunId: run, Body: &pb.Event_RunCostRecorded{RunCostRecorded: &pb.RunCostRecorded{Cost: &pb.Money{Micros: n}, Tokens: &pb.TokenUsage{Input: n}}}}
	}
	pull := func(st pb.PullRequestState) *pb.Event {
		return &pb.Event{ActorId: daemon, TaskId: "T-1", Body: &pb.Event_PullRequestChanged{PullRequestChanged: &pb.PullRequestChanged{Url: "u", State: st, Log: "log"}}}
	}
	settings := func(setup ...string) *pb.Event {
		return &pb.Event{ActorId: person, Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{HopLimit: 4, Setup: setup}}}}
	}
	return []*pb.Event{
		{ActorId: person, Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "test", Repo: &pb.RepoBinding{Url: "/src", BaseBranch: "main"}, Settings: &pb.RoomSettings{HopLimit: 4}}}},
		{ActorId: person, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "morgan", Config: config("Morgan", pb.Role_ROLE_DIRECTOR)}}},
		{ActorId: person, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "kai", Config: config("Kai", pb.Role_ROLE_ENGINEER)}}},
		{ActorId: person, Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "rowan", Config: config("Rowan", pb.Role_ROLE_REVIEWER)}}},
		{ActorId: daemon, Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{MemberId: "kai", State: pb.MemberState_MEMBER_STATE_WORKING}}},
		{ActorId: person, Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "kai", Config: config("Kay", pb.Role_ROLE_ENGINEER)}}},
		{ActorId: "kai", Body: &pb.Event_SubagentStarted{SubagentStarted: &pb.SubagentStarted{SubagentId: "kai.1", ParentId: "kai", Config: config("Kay·1", pb.Role_ROLE_SUBAGENT)}}},
		{ActorId: daemon, Body: &pb.Event_SubagentFinished{SubagentFinished: &pb.SubagentFinished{SubagentId: "kai.1"}}},
		{ActorId: person, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "hi", Attachments: []*pb.Attachment{{Id: "f1", Name: "a.png"}}}}},
		repeats("R-1", "tidy up"), repeats("R-2", "look around"), queued("Q-1", ""), queued("Q-2", "R-1"), queued("Q-3", "R-2"), queued("Q-4", ""), repeats("R-1", "tidy up well"),
		{ActorId: person, Body: &pb.Event_QueueReordered{QueueReordered: &pb.QueueReordered{ItemIds: []string{"Q-4", "Q-3", "Q-2", "Q-1"}}}},
		{ActorId: person, Body: &pb.Event_QueueItemEdited{QueueItemEdited: &pb.QueueItemEdited{ItemId: "Q-4", Text: "do it well"}}},
		{ActorId: person, Body: &pb.Event_QueueItemHeld{QueueItemHeld: &pb.QueueItemHeld{ItemId: "Q-4", RoomId: "other", GoalId: "g"}}},
		{ActorId: person, Body: &pb.Event_QueueItemReleased{QueueItemReleased: &pb.QueueItemReleased{ItemId: "Q-4"}}},
		{ActorId: person, Body: &pb.Event_QueueItemMarkedUrgent{QueueItemMarkedUrgent: &pb.QueueItemMarkedUrgent{ItemId: "Q-1"}}},
		{ActorId: person, Body: &pb.Event_QueueItemCancelled{QueueItemCancelled: &pb.QueueItemCancelled{ItemId: "Q-3"}}},
		{ActorId: "morgan", Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", Title: "ship", QueueItemId: "Q-2", Budget: &pb.Money{Micros: 1}}}},
		{ActorId: person, Body: &pb.Event_GoalBudgetChanged{GoalBudgetChanged: &pb.GoalBudgetChanged{GoalId: "g1", Budget: &pb.Money{Micros: 2}}}},
		{ActorId: person, Body: &pb.Event_PullRequestsApproved{PullRequestsApproved: &pb.PullRequestsApproved{GoalId: "g1"}}},
		{ActorId: "morgan", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "parse", OwnerId: "kai", Contract: contract("it parses")}}},
		{ActorId: "morgan", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-2", GoalId: "g1", Title: "print", OwnerId: "kai", DependsOn: []string{"T-1"}}}},
		{ActorId: "morgan", Body: &pb.Event_TaskAssigned{TaskAssigned: &pb.TaskAssigned{TaskId: "T-2", OwnerId: "rowan"}}},
		{ActorId: "morgan", Body: &pb.Event_TaskContractSet{TaskContractSet: &pb.TaskContractSet{TaskId: "T-2", Contract: contract("it prints")}}},
		{ActorId: person, Body: &pb.Event_TaskEstimateChanged{TaskEstimateChanged: &pb.TaskEstimateChanged{TaskId: "T-2", Estimate: &pb.Estimate{Minutes: 40}}}},
		{ActorId: "morgan", Body: &pb.Event_TaskFileApproved{TaskFileApproved: &pb.TaskFileApproved{TaskId: "T-1", Path: "a.go"}}},
		{ActorId: "morgan", Body: &pb.Event_TaskFileApproved{TaskFileApproved: &pb.TaskFileApproved{TaskId: "T-1", Path: "b.go"}}},
		{ActorId: daemon, TaskId: "T-1", Body: &pb.Event_VmReset{VmReset: &pb.VmReset{}}},
		started("r1", "T-1"), costs("r1", 5), costs("r1", 9),
		{ActorId: person, RunId: "r1", Body: &pb.Event_RunForked{RunForked: &pb.RunForked{Model: "another", FromStep: 2}}},
		{ActorId: "kai", RunId: "r1", TaskId: "T-1", Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: &pb.Money{Micros: 9}}}},
		started("r2", "T-1"), costs("r2", 3),
		{ActorId: daemon, RunId: "r2", Body: &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{}}},
		{ActorId: "kai", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{ConsultId: "C-1", PeerId: "rowan", Question: "why?"}}},
		moved("T-1", review), moved("T-1", todo), moved("T-1", review), moved("T-1", done),
		{ActorId: "morgan", TaskId: "T-1", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "A-1", Summary: "open it?", Options: prOptions, PullRequest: &pb.PullRequest{Title: "feat: parse"}}}},
		{ActorId: daemon, Body: &pb.Event_ApprovalReminded{ApprovalReminded: &pb.ApprovalReminded{ApprovalId: "A-1"}}},
		{ActorId: person, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: "A-1", Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}},
		{ActorId: daemon, Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{ApprovalId: "A-1", Result: "opened it", Url: "u"}}},
		{ActorId: "morgan", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "A-2", Summary: "install it?", Setup: []string{"make tools"}}}},
		{ActorId: person, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: "A-2", Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}},
		settings("make tools"), settings(),
		pull(pb.PullRequestState_PULL_REQUEST_STATE_RETRYING), pull(pb.PullRequestState_PULL_REQUEST_STATE_FAILED), pull(pb.PullRequestState_PULL_REQUEST_STATE_MERGED),
		{ActorId: daemon, TaskId: "T-1", Body: &pb.Event_PullRequestCommented{PullRequestCommented: &pb.PullRequestCommented{CommentId: "c1", Author: "pat"}}},
		{ActorId: "kai", TaskId: "T-1", Body: &pb.Event_NoticeAdded{NoticeAdded: &pb.NoticeAdded{NoticeId: "N-1", What: "a typo"}}},
		{ActorId: "kai", TaskId: "T-1", Body: &pb.Event_NoticeAdded{NoticeAdded: &pb.NoticeAdded{NoticeId: "N-2", What: "a slow test"}}},
		{ActorId: "kai", TaskId: "T-1", Body: &pb.Event_NoticeAdded{NoticeAdded: &pb.NoticeAdded{NoticeId: "N-3", What: "a stale comment"}}},
		{ActorId: person, Body: &pb.Event_NoticeDismissed{NoticeDismissed: &pb.NoticeDismissed{NoticeId: "N-1"}}},
		{ActorId: person, Body: &pb.Event_NoticePromoted{NoticePromoted: &pb.NoticePromoted{NoticeId: "N-3"}}},
		{ActorId: "morgan", Body: &pb.Event_DecisionMade{DecisionMade: &pb.DecisionMade{What: "use a table", Why: "it is shorter"}}},
		{ActorId: "kai", Body: &pb.Event_NoteWritten{NoteWritten: &pb.NoteWritten{MemberId: "kai", Text: "one"}}},
		{ActorId: "kai", Body: &pb.Event_NoteWritten{NoteWritten: &pb.NoteWritten{MemberId: "kai", Text: "two"}}},
		{ActorId: person, Body: &pb.Event_DailyCapLifted{DailyCapLifted: &pb.DailyCapLifted{Scope: thisRoom, Limit: &pb.Money{Micros: 5}}}},
		{ActorId: person, Body: &pb.Event_DailyCapLifted{DailyCapLifted: &pb.DailyCapLifted{Scope: thisRoom, Limit: &pb.Money{Micros: 9}}}},
		{ActorId: daemon, Body: &pb.Event_CapNear{CapNear: &pb.CapNear{Key: "k"}}},
		{ActorId: "morgan", Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_FINISHED}}},
		{ActorId: "morgan", Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g2", Title: "next"}}},
		{ActorId: "morgan", Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g2", State: pb.GoalState_GOAL_STATE_PAUSED}}},
		{ActorId: "morgan", Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_ACTIVE}}},
		{ActorId: person, Body: &pb.Event_RepeatRemoved{RepeatRemoved: &pb.RepeatRemoved{RepeatId: "R-2"}}},
		{ActorId: person, Body: &pb.Event_MemberLeft{MemberLeft: &pb.MemberLeft{MemberId: "morgan"}}},
		{ActorId: "kai", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{ConsultId: "C-2", PeerId: "rowan", Question: "how?"}}},
		started("r3", "T-2"),
	}
}

func TestAStateIsTheWholeRecordAndNeverChangesUnderItsHolder(t *testing.T) {
	c, add := still(t)
	var held []kept
	for i, ev := range eventful() {
		add(ev)
		if i%7 == 5 {
			continue // several are new next time
		}
		s, err := c.state(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, kept{s, int64(i + 1)})
	}
	if again, _ := c.state(t.Context()); again != held[len(held)-1].state {
		t.Error("it folded again with nothing new")
	}
	evs := record(t, c)
	for _, s := range held {
		if !same(s.state, fold(evs[:s.at])) {
			t.Errorf("the state after event %d (%T) isn't what the record adds up to, or changed later", s.at, evs[s.at-1].Body)
		}
	}
	last := reflect.ValueOf(*held[len(held)-1].state)
	for i := range last.NumField() {
		switch f := last.Field(i); f.Kind() {
		case reflect.Map, reflect.Slice:
			if f.Len() == 0 {
				t.Errorf("eventful puts nothing in %s, so this doesn't show that clone copies it", last.Type().Field(i).Name)
			}
		}
	}
}

func TestAStateIsLeftAloneWhenItsReadFails(t *testing.T) {
	c, _ := still(t, eventful()...)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.state(ctx); err == nil {
		t.Error("no error")
	}
	if s, err := c.state(t.Context()); err != nil || !same(s, fold(record(t, c))) {
		t.Errorf("not whole afterwards: %v", err)
	}
}

func TestStatesAreReadWhileEventsAreAdded(t *testing.T) {
	c, add := still(t)
	var wg sync.WaitGroup
	done := make(chan struct{})
	held := make([][]kept, 6)
	for i := range held {
		wg.Go(func() {
			for over := false; !over; {
				select {
				case <-done:
					over = true // once more, for the last ones
				default:
				}
				s, err := c.state(context.Background())
				if err != nil {
					t.Error(err)
					return
				}
				if n := len(held[i]); n > 0 && s.seq < held[i][n-1].at {
					t.Errorf("went back from %d to %d", held[i][n-1].at, s.seq)
				} else if n == 0 || s.seq > held[i][n-1].at {
					held[i] = append(held[i], kept{s, s.seq})
				}
				s.standing() // reads what others may be adding to
				happened(s, func(l line) bool { return l.text != "" })
				s.spentSince(s.digested, "")
			}
		})
	}
	add(eventful()...)
	for range 2 {
		add(eventful()[8:]...) // nobody joins twice
	}
	close(done)
	wg.Wait()
	evs := record(t, c)
	for _, states := range held {
		if n := states[len(states)-1].at; n != int64(len(evs)) {
			t.Errorf("ended at %d of %d", n, len(evs))
		}
		for _, s := range states {
			if !same(s.state, fold(evs[:s.at])) {
				t.Errorf("the state after event %d isn't what the record adds up to, or changed later", s.at)
			}
		}
	}
}

// long is a room some way into its work: mostly steps, and talk.
func long(b *testing.B) (*Crew, func(...*pb.Event)) {
	evs := eventful()
	for i := len(evs); i < 10_000; i++ {
		ev := &pb.Event{ActorId: "kai", RunId: "r3", Body: &pb.Event_RunStep{RunStep: &pb.RunStep{Index: int32(i), Tool: "Bash", Summary: "go test ./..."}}}
		if i%3 == 0 {
			ev.Body = &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{MessageId: fmt.Sprint(i), Text: "The parser now reads every line of the file, and its tests pass."}}
		}
		evs = append(evs, ev)
	}
	c, add := still(b, evs...)
	if s, err := c.state(b.Context()); err != nil || len(s.talk) < 3000 {
		b.Fatal(err)
	}
	return c, add
}

func BenchmarkStateWithNothingNew(b *testing.B) {
	c, _ := long(b)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := c.state(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStateWithOneNew(b *testing.B) {
	c, add := long(b)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		add(&pb.Event{ActorId: "kai", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "One more."}}})
		b.StartTimer()
		if _, err := c.state(b.Context()); err != nil {
			b.Fatal(err)
		}
	}
}
