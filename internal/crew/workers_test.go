package crew

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func withHelpers(s *scene, n int32) {
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(20), HopLimit: 8, FixAttempts: 2, PeerConsults: 2, Helpers: n}}}})
}

func plan(s *scene, id string, files ...string) {
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: id, GoalId: "g1", OwnerId: "kai", Title: id,
		Contract: &pb.Contract{Criteria: []string{"x"}, Files: files, Estimate: &pb.Estimate{Minutes: 5}}}}})
}

func TestTasksThatDontTouchEachOtherAreDoneTogether(t *testing.T) {
	free := make(chan struct{})
	wait := func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
		select {
		case <-free:
		case <-ctx.Done():
			return hands.Event{Stopped: true}, nil
		}
		b.office.Spent(j.Run, model.Usage{Output: 5}, 100_000)
		_, err := b.office.Use(ctx, j.Run, toolCall("finish_task", `{"summary":"Did it.","check":"ok"}`))
		return hands.Event{OK: true}, err
	}
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){wait, wait, wait, wait, wait}}
	s := workshop(t, b, model.NewFake(model.Says("ok"), model.Says("ok"), model.Says("ok"), model.Says("ok"), model.Says("ok")), nil, 5)
	s.add(person, &pb.Event{Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{}}}) // so that they are all there at once
	withHelpers(s, 2)
	plan(s, "T-1", "a/")
	plan(s, "T-2", "a/x.go") // in T-1's way
	plan(s, "T-3", "b.go")
	plan(s, "T-4", "c.go")
	plan(s, "T-5", "d.go")
	s.add(person, &pb.Event{Body: &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}})
	b.count(s.ctx, 3)
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	on := map[string]bool{}
	for _, j := range b.jobs {
		on[j.Task] = true
	}
	b.mu.Unlock()
	if len(on) != 3 || !on["T-1"] || !on["T-3"] || !on["T-4"] {
		t.Fatalf("working on %v", on)
	}
	close(free)
	s.until("all five handed in", 5, func(ev *pb.Event) bool {
		return ev.GetTaskStateChanged().GetState() == pb.TaskState_TASK_STATE_REVIEW
	})
	s.until("every run ending", 5, func(ev *pb.Event) bool { return ev.TaskId != "" && finished(ev) })
	s.until("both helpers leaving", 2, func(ev *pb.Event) bool { return ev.GetSubagentFinished() != nil })
	st := fold(s.events())
	who := map[string]int{}
	for _, ev := range s.events() {
		if x := ev.GetRunStarted(); x.GetKind() == pb.RunKind_RUN_KIND_CODING {
			who[st.nameOf(x.MemberId)]++
		}
	}
	if who["Kai·1"] == 0 || who["Kai·2"] == 0 || who["Kai"] == 0 {
		t.Errorf("who worked: %v", who)
	}
	if got := st.spentSince(time.Time{}, "kai"); got != 500_000 {
		t.Errorf("Kai's spend with helpers: %s", dollars(got))
	}
	for _, m := range st.withRole(pb.Role_ROLE_ENGINEER) {
		if m.id != "kai" {
			t.Errorf("%s stayed", m.id)
		}
	}
}

func TestTwoTasksAreNotWorthAHelper(t *testing.T) {
	b := &bench{}
	s := workshop(t, b, model.NewFake(), nil, 5)
	withHelpers(s, 2)
	plan(s, "T-1", "a.go")
	plan(s, "T-2", "b.go")
	b.count(s.ctx, 1)
	time.Sleep(50 * time.Millisecond)
	if n := b.count(s.ctx, 1); n != 1 {
		t.Errorf("%d at once", n)
	}
}

func TestAHelpersTaskHearsOfItsPlanAndAHelperCutOffLeavesItsTask(t *testing.T) {
	hold := func(ctx context.Context, _ *bench, _ hands.Job) (hands.Event, error) {
		<-ctx.Done()
		return hands.Event{Stopped: true}, nil
	}
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){hold, hold, hold}}
	s := workshop(t, b, model.NewFake(), nil, 5)
	s.add(person, &pb.Event{Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{}}})
	withHelpers(s, 2)
	for i, f := range []string{"a", "b", "c"} {
		plan(s, fmt.Sprintf("T-%d", i+1), f)
	}
	s.add(person, &pb.Event{Body: &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}})
	b.count(s.ctx, 3)
	time.Sleep(30 * time.Millisecond)
	s.add("morgan", &pb.Event{TaskId: "T-2", Body: &pb.Event_TaskContractSet{TaskContractSet: &pb.TaskContractSet{TaskId: "T-2", Contract: &pb.Contract{Criteria: []string{"blue"}, Files: []string{"b"}}}}})
	for told := ""; !strings.Contains(told, "It is now done when: blue"); time.Sleep(time.Millisecond) {
		if s.ctx.Err() != nil {
			t.Fatal("nobody was told")
		}
		b.mu.Lock()
		told = strings.Join(b.steers, "\n")
		b.mu.Unlock()
	}
	s.stop() // orchyd stops, and starts again
	s.start()
	b.count(s.ctx, 6)
	st := fold(s.events())
	if st.members["kai.1"] == nil || len(b.jobs) != 6 {
		t.Errorf("%d runs after the restart", len(b.jobs)-3)
	}
}

func TestReviewsThatWaitGetHelpers(t *testing.T) {
	gate := make(chan struct{})
	rowan := &gated{open: gate, then: model.NewFake(model.Repeat(model.Calls("q", noReply, map[string]any{"why": "-"}), 6)...)}
	b := &bench{}
	s := workshop(t, b, model.NewFake(), model.NewFake(), 5, "morgan: one", "morgan: two", "morgan: three")
	s.stop()
	withHelpers(s, 1)
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return rowan, nil })
		c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
		return c.Run(ctx)
	}
	s.start()
	for _, id := range []string{"T-1", "T-2", "T-3"} {
		s.add("kai", &pb.Event{TaskId: id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: id, State: pb.TaskState_TASK_STATE_REVIEW, Reason: "done"}}})
	}
	started := func(who string) func(*pb.Event) bool {
		return func(ev *pb.Event) bool { return ev.GetRunStarted().GetMemberId() == who }
	}
	s.until("Rowan on one", 1, started("rowan"))
	s.until("a helper on another", 1, started("rowan.1"))
	time.Sleep(30 * time.Millisecond)
	runs := 0
	for _, ev := range s.events() {
		if strings.HasPrefix(ev.GetRunStarted().GetMemberId(), "rowan") {
			runs++
		}
	}
	if runs != 2 {
		t.Errorf("%d reviews at once, with one helper allowed", runs)
	}
	close(gate)
	s.until("the helper leaving", 1, func(ev *pb.Event) bool { return ev.GetSubagentFinished() != nil })
}

// gated is a provider that answers once it is let.
type gated struct {
	open chan struct{}
	then *model.Fake
}

func (g *gated) Complete(ctx context.Context, r *model.Request) (*model.Response, error) {
	select {
	case <-g.open:
		return g.then.Complete(ctx, r)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestHelpersHaveTheirOwnModelAndTheTechLeadGetsThemToo(t *testing.T) {
	gate := make(chan struct{})
	quinn := &gated{open: gate, then: model.NewFake(model.Repeat(model.Calls("q", noReply, map[string]any{"why": "-"}), 6)...)}
	s := workshop(t, &bench{}, model.NewFake(), model.NewFake(), 5)
	s.stop()
	withHelpers(s, 1)
	s.add(person, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "quinn", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_ANTHROPIC,
		Model: "claude-opus-5-5", Effort: pb.Effort_EFFORT_HIGH, HelperProvider: pb.Provider_PROVIDER_ANTHROPIC, HelperModel: "claude-sonnet-5-5", HelperEffort: pb.Effort_EFFORT_LOW}}}})
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return quinn, nil })
		c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { return &bench{office: o} }
		return c.Run(ctx)
	}
	s.start()
	for _, id := range []string{"T-1", "T-2"} {
		s.add("morgan", &pb.Event{TaskId: id, Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: id, GoalId: "g1", OwnerId: "kai", Title: "build " + id}}})
	}
	s.until("Quinn on one", 1, func(ev *pb.Event) bool { return ev.GetRunStarted().GetMemberId() == "quinn" })
	x := s.until("a helper on the other", 1, func(ev *pb.Event) bool { return ev.GetRunStarted().GetMemberId() == "quinn.1" }).GetRunStarted()
	if x.Model != "claude-sonnet-5-5" || x.Effort != pb.Effort_EFFORT_LOW {
		t.Errorf("the helper runs on %s at %v", x.Model, x.Effort)
	}
	close(gate)
}
