package crew

import (
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestARepeatComesUpOnItsDays(t *testing.T) {
	monday := time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)
	r := &repeat{RepeatSet: &pb.RepeatSet{Days: []int32{1, 4}, Minute: 9 * 60}}
	for _, x := range []struct {
		since, next time.Time
	}{
		{monday.Add(-time.Minute), monday},
		{monday, monday.AddDate(0, 0, 3)},
		{monday.AddDate(0, 0, 4), monday.AddDate(0, 0, 7)},
	} {
		if r.since = x.since; !r.next().Equal(x.next) {
			t.Errorf("after %s it is next due %s, not %s", x.since, r.next(), x.next)
		}
	}
	r.Days = []int32{1}
	if r.since = monday; !r.next().Equal(monday.AddDate(0, 0, 7)) {
		t.Errorf("a week later is %s", r.next())
	}
}

// What is due goes on the Queue once, starts with the person's own budget, and
// doesn't come up again before it is over.
func TestARepeatRunsOnceAndOnItsOwnBudget(t *testing.T) {
	s := play(t, 20, calls("start_goal", `{"title":"Update the dependencies","item":"Q-1","budget_usd":15}`), model.Step{Reply: &model.Response{Stop: model.EndTurn, Text: "Started."}})
	s.add(person, &pb.Event{Body: &pb.Event_RepeatSet{RepeatSet: &pb.RepeatSet{RepeatId: "R-1", Text: "update the dependencies", Days: []int32{0, 1, 2, 3, 4, 5, 6}, Minute: 0, Budget: micros(3)}}})
	c := New(s.r, nil)
	due := func(now time.Time) int {
		t.Helper()
		items := func() (n int) { // the room's own crew is at work too
			for _, ev := range s.events() {
				if ev.GetQueueItemAdded() != nil {
					n++
				}
			}
			return n
		}
		c.now = fold(s.events())
		before := items()
		if err := c.comeUp(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		return items() - before
	}
	tomorrow := time.Now().Add(25 * time.Hour)
	if due(time.Now()) != 0 {
		t.Error("it came up before its time")
	}
	s.add(person, &pb.Event{Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{}}})
	if due(tomorrow) != 0 {
		t.Error("it came up in a paused room")
	}
	s.add(person, &pb.Event{Body: &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}})
	s.add(daemon, &pb.Event{Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: "Q-1", Text: "update the dependencies", RepeatId: "R-1"}}})
	s.until("the goal", 1, func(ev *pb.Event) bool { return ev.GetGoalStarted() != nil })
	var g *pb.GoalStarted
	for _, ev := range s.events() {
		if x := ev.GetGoalStarted(); x != nil {
			g = x
		}
	}
	if g.Budget.Micros != 3_000_000 {
		t.Errorf("its budget is %d", g.Budget.Micros)
	}
	if due(tomorrow) != 0 {
		t.Error("it came up again while the last one was open")
	}
	s.add("morgan", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: g.GoalId, State: pb.GoalState_GOAL_STATE_FINISHED}}})
	if due(tomorrow) != 1 || due(time.Now()) != 0 {
		t.Error("it didn't come up once, the next day")
	}
}
