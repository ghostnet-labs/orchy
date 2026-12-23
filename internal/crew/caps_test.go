package crew

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func asks(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil }

func (s *scene) pick(card string, option int32) {
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card,
		Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION, ChosenOption: option}}})
}

func TestACapWarnsThenAsksAndWorkGoesOnOnceItIsRaised(t *testing.T) {
	// The second call is refused in the middle of a turn.
	s := play(t, 1, costs(model.Says("first"), 0.85), costs(model.Calls("1", "search_history", map[string]any{"query": "x"}), 0.2),
		costs(model.Says("carried on"), 0.6), model.Says("last"))
	s.write("one")
	near := s.until("the warning", 1, func(ev *pb.Event) bool { return ev.GetCapNear() != nil }).GetCapNear()
	if near.Text != "This room has spent $0.85 of its $1.00 daily cap." {
		t.Errorf("warned: %s", near.Text)
	}
	s.write("two")
	card := s.until("the card", 1, asks).GetApprovalRequested()
	if card.Summary != "This room has used up its $1.00 daily cap. Raise it?" || strings.Join(card.Options, "; ") != "Raise it to $1.50 for today; Raise it to $2.00 for today; Raise it to $1.50 from now on" {
		t.Errorf("card: %s %q", card.Summary, card.Options)
	}
	s.stop() // and asked only once, whatever happens
	s.start()
	time.Sleep(60 * time.Millisecond) // past the record
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY}}})
	s.until("why", 1, said(daemon, "Spent today: Morgan $1.05."))
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
	s.until("the turn that was cut off", 1, said("morgan", "carried on"))
	calls := s.fake.Calls()
	if got := calls[len(calls)-1].Messages[0].Text; !strings.Contains(got, "two") || !strings.Contains(got, "was cut off: the room's $1.00 daily cap is reached") {
		t.Errorf("Morgan carried on from:\n%s", got)
	}
	if st := fold(s.events()); st.roomCap() != 1_500_000 || st.settings.DailyCap.Micros != 1_000_000 {
		t.Errorf("the cap is %d today and %d after", st.roomCap(), st.settings.DailyCap.Micros)
	}
	// The raised cap is reached too, and this time it is raised for good.
	s.write("three")
	again := s.until("the second card", 2, asks).GetApprovalRequested()
	if !strings.Contains(again.Summary, "$1.50") {
		t.Errorf("second card: %s", again.Summary)
	}
	s.pick(again.ApprovalId, 2)
	s.until("the third answered", 1, said("morgan", "last"))
	if st := fold(s.events()); st.settings.DailyCap.Micros != 2_500_000 || st.settings.HopLimit != 4 {
		t.Errorf("settings: %v", st.settings)
	}
	// Restarting mustn't carry the answers out again.
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(9), HopLimit: 8}}}})
	s.stop()
	n := len(s.events())
	s.start()
	time.Sleep(60 * time.Millisecond)
	for _, ev := range s.events()[n:] {
		if ev.GetRoomSettingsChanged() != nil || ev.GetDailyCapLifted() != nil || asks(ev) {
			t.Errorf("after a restart: %v", ev)
		}
	}
}

func TestACapCardClosesWhenItIsntNeeded(t *testing.T) {
	s := play(t, 1, costs(model.Says("first"), 1), model.Says("second"))
	s.stop()
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
		c.every = 5 * time.Millisecond
		return c.Run(ctx)
	}
	s.start()
	s.write("one")
	s.until("the first run", 1, finished)
	s.write("two")
	s.until("the card", 1, asks)
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(5)}}}})
	s.until("the card closed", 1, func(ev *pb.Event) bool { return ev.ActorId == daemon && ev.GetApprovalAnswered() != nil })
}

func TestOneRoomAsksAboutTheCapTheyShare(t *testing.T) {
	var mu sync.Mutex
	kept := int64(0)
	g := NewGovernor(map[string]int64{"other": 1_000_000}, func() int64 { mu.Lock(); defer mu.Unlock(); return max(1_000_000, kept) })
	g.SetCap = func(n int64) error { mu.Lock(); defer mu.Unlock(); kept = n; return nil }
	s := play(t, 20, model.Says("here"))
	s.stop()
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
		c.Governor, c.every = g, 5*time.Millisecond
		return c.Run(ctx)
	}
	s.start()
	s.write("one")
	card := s.until("the card", 1, asks).GetApprovalRequested()
	if card.Summary != "All rooms together have used up their $1.00 daily cap. Raise it?" {
		t.Errorf("card: %s", card.Summary)
	}
	if g.first(card.ApprovalId) {
		t.Error("another room would ask too")
	}
	s.pick(card.ApprovalId, 1)
	s.until("work going on", 1, said("morgan", "here"))
	if g.limit() != 2_000_000 || kept != 0 {
		t.Errorf("the cap is %d today and %d after", g.limit(), kept)
	}
	s.until("the card carried out", 1, func(ev *pb.Event) bool {
		return ev.GetGateExecuted().GetResult() == "raised the daily cap across all rooms to $2.00 for today"
	})
}

func TestAFinishedGoalsBudgetHoldsNothingBack(t *testing.T) {
	s := play(t, 5)
	s.stop()
	c := New(s.r, nil)
	for state, held := range map[pb.GoalState]bool{pb.GoalState_GOAL_STATE_ACTIVE: true, pb.GoalState_GOAL_STATE_FINISHED: false} {
		st := fold(nil)
		st.settings = &pb.RoomSettings{DailyCap: micros(5)}
		st.goal = &goal{id: "g", state: state, budget: 1_000_000}
		st.goals["g"] = st.goal
		st.tasks = []*task{{id: "T-1", goal: "g", pr: pull{PullRequest: &pb.PullRequest{Url: link}, open: true}}}
		st.spend = []spent{{who: "kai", task: "T-1", goal: "g", micros: 2_000_000, at: time.Now()}}
		if x := c.reached(st, "kai", "T-1"); (x != nil) != held { // a fix to its pull request counts against the daily cap
			t.Errorf("%s: %+v", short(state.String()), x)
		}
	}
}
