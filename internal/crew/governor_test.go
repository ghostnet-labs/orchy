package crew

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestWhatACutOffRunCostIsKept(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
			b.office.Spent(j.Run, model.Usage{Output: 5}, 700_000)
			<-ctx.Done()
			return hands.Event{Stopped: true}, nil
		}, handsIn}}
	s := workshop(t, b, model.NewFake(), nil, 5, "kai: parse")
	b.count(s.ctx, 1)
	time.Sleep(50 * time.Millisecond)
	s.stop() // orchyd stops in the middle of the run
	s.start()
	s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
	s.until("the run ending", 1, func(ev *pb.Event) bool { return ev.ActorId == "kai" && finished(ev) })
	if got := fold(s.events()).goalSpent("g1"); got != 800_000 {
		t.Errorf("the goal cost %s, not $0.80", dollars(got))
	}
	by, err := s.r.Spent(context.Background(), time.Time{})
	if err != nil || by[pb.Provider_PROVIDER_ANTHROPIC] != 800_000 {
		t.Errorf("the room's own sum: %v %v", by, err)
	}
}

func TestATaskThatOutgrowsItsPlanIsPlannedAgain(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
			b.office.Spent(j.Run, model.Usage{Input: 100, Output: 1500, CacheWrite: 15_000, CacheRead: 90_000}, 10_000)
			return hands.Event{OK: true, Text: "stopped"}, b.office.Allow(ctx, j.Run)
		}}}
	s := workshop(t, b, model.NewFake(model.Says("I'll split it.")), nil, 5)
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(20), HopLimit: 8, TaskBudgetFactor: 1.5}}}})
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", OwnerId: "kai", Title: "parse",
		Contract: &pb.Contract{Criteria: []string{"x"}, Estimate: &pb.Estimate{Minutes: 5, Tokens: 1000}}}}})
	ev := s.until("the block", 1, became("T-1", pb.TaskState_TASK_STATE_BLOCKED))
	if x := ev.GetTaskStateChanged(); !strings.Contains(x.Reason, "new plan") || !strings.Contains(x.Detail, "used 16600 tokens; its estimate allows 16500") {
		t.Errorf("%v", x)
	}
	s.until("Morgan", 1, said("morgan", "I'll split it."))
}

func TestTheCapAcrossRoomsHoldsEveryRoom(t *testing.T) {
	g := NewGovernor(map[string]int64{"other": 900_000}, func() int64 { return 1_000_000 })
	s := play(t, 20)
	s.stop()
	c := New(s.r, nil)
	c.Governor = g
	if x := c.capOf(fold(nil), everyRoom); x.reached() {
		t.Errorf("held early at %d", x.spent)
	}
	New(s.r, nil).Governor.add("r", 5_000_000) // another orchyd's, in a test
	g.add("other", 100_000)                    // another room's
	if x := c.reached(fold(nil), "morgan", ""); x.name != "the $1.00 daily cap across all rooms" || x.spent != 1_000_000 {
		t.Errorf("%+v", x)
	}
}

func TestABusyProviderIsWaitedForByAll(t *testing.T) {
	g := NewGovernor(nil, func() int64 { return 0 })
	g.hold(pb.Provider_PROVIDER_ANTHROPIC, 80*time.Millisecond)
	began := time.Now()
	if err := g.wait(context.Background(), pb.Provider_PROVIDER_OPENAI, "r"); err != nil || time.Since(began) > 50*time.Millisecond {
		t.Errorf("another provider waited %s: %v", time.Since(began), err)
	}
	if err := g.wait(context.Background(), pb.Provider_PROVIDER_ANTHROPIC, "r"); err != nil || time.Since(began) < 80*time.Millisecond {
		t.Errorf("waited only %s: %v", time.Since(began), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	g.hold(pb.Provider_PROVIDER_ANTHROPIC, time.Minute)
	if g.wait(ctx, pb.Provider_PROVIDER_ANTHROPIC, "r") == nil {
		t.Error("it didn't stop with its context")
	}
}

func TestSecondOpinionsRunOut(t *testing.T) {
	st := fold([]*pb.Event{
		{ActorId: "kai", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{ConsultId: "C-1", PeerId: "rowan"}}},
		{ActorId: "kai", Body: &pb.Event_ConsultOpened{ConsultOpened: &pb.ConsultOpened{ConsultId: "C-2", PeerId: "rowan"}}}})
	if st.asked["kai"] != 2 || st.asked["rowan"] != 0 {
		t.Errorf("counted %v", st.asked)
	}
	st.tasks = []*task{{id: "T-1"}}
	st.apply(&pb.Event{Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: "T-1", State: pb.TaskState_TASK_STATE_DONE}}})
	if st.asked["kai"] != 0 {
		t.Error("progress didn't start the count over")
	}
}

func TestTheRoomPutFirstKeepsAShareAndGoesFirst(t *testing.T) {
	g := NewGovernor(nil, func() int64 { return 10_000_000 })
	g.set("top", "Top", 1)
	g.set("low", "Low", 2)
	g.set("rest", "Rest", 0)
	g.add("low", 7_000_000)
	for room, held := range map[string]bool{"top": false, "low": true, "rest": true} {
		if limit, spent, kept := g.today(room); (spent >= limit) != held || (kept == "Top") != held {
			t.Errorf("%s: %d of %d, kept for %q", room, spent, limit, kept)
		}
	}
	g.add("top", 3_000_000) // it had its share
	if limit, _, kept := g.today("low"); limit != 10_000_000 || kept != "" {
		t.Errorf("still keeping some: %d %q", limit, kept)
	}
	if g.rank("top") != 0 || g.rank("low") != 1 || g.rank("rest") != 2 {
		t.Errorf("order %d %d %d", g.rank("top"), g.rank("low"), g.rank("rest"))
	}
	g.gone("top")
	if g.rank("low") != 0 {
		t.Error("a room that is gone still goes first")
	}
}

func TestTheCardSaysWhatIsKeptForAnotherRoom(t *testing.T) {
	g := NewGovernor(nil, func() int64 { return 10_000_000 })
	g.set("top", "Top", 1)
	s := play(t, 20)
	s.stop()
	g.set(s.r.ID, "Low", 2)
	g.add(s.r.ID, 7_000_000)
	c := New(s.r, nil)
	c.Governor = g
	if held, err := c.overCap(t.Context(), fold(nil), "morgan", ""); !held || err != nil {
		t.Fatal(held, err)
	}
	evs := s.events()
	card := evs[len(evs)-1].GetApprovalRequested()
	if card.GetSummary() != "What Top leaves of the $10.00 daily cap across all rooms is used up. Raise it?" || !slices.Contains(card.GetEvidence(), "$3.00 is kept for Top, which goes first") {
		t.Errorf("%v", card)
	}
}

func TestCrewsLeaveThePersonsShareOfTheirPlan(t *testing.T) {
	var mu sync.Mutex
	used, api := 0.71, false
	now := time.Now() // a limit resets at one moment, however often it is asked
	g := NewGovernor(nil, func() int64 { return 0 })
	g.Plan = func() (int64, bool) { mu.Lock(); defer mu.Unlock(); return 70, api }
	g.PlanUsed = func() map[string]model.Window {
		mu.Lock()
		defer mu.Unlock()
		return map[string]model.Window{model.FiveHours: {Used: 0.1, Resets: now.Add(time.Hour)}, model.Week: {Used: used, Resets: now.Add(50 * time.Hour)}}
	}
	s := play(t, 5, model.Says("here"), model.Step{Err: &model.PlanOver{Until: time.Now().Add(time.Hour)}}, model.Says("again"))
	s.stop()
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
		c.Governor, c.every = g, 5*time.Millisecond
		return c.Run(ctx)
	}
	s.start()
	s.write("one")
	waits := func(ev *pb.Event) bool {
		return strings.Contains(ev.GetMessagePosted().GetText(), "work here waits until ")
	}
	s.until("being told that it waits", 1, waits)
	time.Sleep(60 * time.Millisecond)
	if n := len(s.fake.Calls()); n != 0 {
		t.Errorf("%d calls past the share", n)
	}
	mu.Lock()
	used = 0.5
	mu.Unlock()
	s.until("work going on", 1, said("morgan", "here"))
	s.write("two") // the plan itself refuses, and the turn is taken up again
	s.until("the turn that was cut off", 1, said("morgan", "again"))
	n := 0
	for _, ev := range s.events() {
		if waits(ev) {
			n++
		}
		if x := ev.GetRunStarted(); x != nil && !x.OnPlan {
			t.Error("a run on the plan isn't marked as one")
		}
	}
	if n != 1 {
		t.Errorf("told %d times", n)
	}

	c, st := New(s.r, nil), fold(s.events())
	c.Governor = g
	mu.Lock()
	used = 0.71
	mu.Unlock()
	if !strings.Contains(c.reached(st, "rowan", "").name, "Claude plan") {
		t.Error("the Reviewer isn't held")
	}
	st.tasks = []*task{{id: "T-1"}}
	if x := c.reached(st, "kai", "T-1"); x == nil || x.scope != ofPlan {
		t.Errorf("the Engineer is held by %v", x)
	}
	mu.Lock()
	api = true
	mu.Unlock()
	if x := c.reached(st, "rowan", ""); x != nil || g.OnPlan() {
		t.Error("the API key doesn't take over")
	}
}

func TestCodeIsWrittenOnThePlan(t *testing.T) {
	var mu sync.Mutex
	share := int64(70)
	g := NewGovernor(nil, func() int64 { return 0 })
	g.Plan = func() (int64, bool) { mu.Lock(); defer mu.Unlock(); return share, false }
	g.PlanUsed = func() map[string]model.Window { return nil }
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(context.Context, *bench, hands.Job) (hands.Event, error) { // the plan itself is used up for a moment
			return hands.Event{}, &model.PlanOver{Until: time.Now()}
		},
		func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) { // switched off while it works
			if err := b.office.Allow(ctx, j.Run); err != nil {
				return hands.Event{}, err
			}
			mu.Lock()
			share = 0
			mu.Unlock()
			err := b.office.Allow(ctx, j.Run)
			return hands.Event{Text: err.Error()}, nil
		},
		handsIn,
	}}
	s := workshop(t, b, model.NewFake(model.Says("ok")), nil, 5)
	s.stop()
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
		c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
		c.Governor, c.every = g, 5*time.Millisecond
		return c.Run(ctx)
	}
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "parse", OwnerId: "kai", Contract: &pb.Contract{Criteria: []string{"tests pass"}}}}})
	s.start()
	s.until("the task handed in", 1, func(ev *pb.Event) bool { x := ev.GetRunFinished(); return x != nil && x.Check != "" })
	var on []bool
	var ends []pb.RunResult
	for _, ev := range s.events() {
		if x := ev.GetRunStarted(); x != nil && x.Kind == pb.RunKind_RUN_KIND_CODING {
			on = append(on, x.OnPlan)
		}
		if x := ev.GetRunFinished(); x != nil && ev.TaskId == "T-1" {
			ends = append(ends, x.Result)
		}
		if became("T-1", pb.TaskState_TASK_STATE_BLOCKED)(ev) {
			t.Errorf("it was blocked: %v", ev)
		}
	}
	if !slices.Equal(on, []bool{true, true, false}) || !slices.Equal(ends, []pb.RunResult{pb.RunResult_RUN_RESULT_BUDGET_EXCEEDED, pb.RunResult_RUN_RESULT_INTERRUPTED, pb.RunResult_RUN_RESULT_OK}) {
		t.Errorf("on the plan: %v, ending %v", on, ends)
	}
	if len(b.jobs) != 3 || b.jobs[1].Plan == nil || b.jobs[2].Plan != nil || !strings.Contains(b.jobs[2].Prompt, "What was done is on the branch") {
		t.Errorf("jobs %+v", b.jobs)
	}
}
