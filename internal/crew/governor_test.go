package crew

import (
	"context"
	"slices"
	"strings"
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
