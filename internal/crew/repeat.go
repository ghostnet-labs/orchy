package crew

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// repeat is work the person has go on the Queue by itself.
type repeat struct {
	*pb.RepeatSet
	since time.Time // when it was set, or last came up or was over
	item  string    // on the Queue now
	goal  string    // or under way
}

// next is when it comes up after since, in the time where orchyd runs. A time
// that passes while the last one is still open is skipped, and of those missed
// while the Mac slept only one is made up for.
func (r *repeat) next() time.Time {
	at := r.since.Local()
	for i := range 8 {
		day := time.Date(at.Year(), at.Month(), at.Day()+i, int(r.Minute/60), int(r.Minute%60), 0, 0, time.Local)
		if day.After(at) && slices.Contains(r.Days, int32(day.Weekday())) {
			return day
		}
	}
	return time.Time{} // it has no days
}

func (r *repeat) when() string {
	var days []string
	for _, d := range r.Days {
		days = append(days, time.Weekday(d).String())
	}
	return fmt.Sprintf("every %s at %02d:%02d", strings.Join(days, ", "), r.Minute/60, r.Minute%60)
}

// repeats keeps up with one event.
func (s *state) applyRepeat(ev *pb.Event) {
	at := ev.At.AsTime()
	of := func(is func(*repeat) bool) *repeat {
		if i := slices.IndexFunc(s.repeats, is); i >= 0 {
			return s.repeats[i]
		}
		return nil
	}
	switch b := ev.Body.(type) {
	case *pb.Event_RepeatSet:
		if r := of(func(r *repeat) bool { return r.RepeatId == b.RepeatSet.RepeatId }); r != nil {
			r.RepeatSet, r.since = b.RepeatSet, at
			if !r.OpenPr {
				delete(s.ahead, r.goal) // also for the one under way
			}
		} else {
			s.repeats = append(s.repeats, &repeat{RepeatSet: b.RepeatSet, since: at})
		}
	case *pb.Event_RepeatRemoved:
		if r := of(func(r *repeat) bool { return r.RepeatId == b.RepeatRemoved.RepeatId }); r != nil && r.OpenPr {
			delete(s.ahead, r.goal)
		}
		s.repeats = slices.DeleteFunc(s.repeats, func(r *repeat) bool { return r.RepeatId == b.RepeatRemoved.RepeatId })
	case *pb.Event_QueueItemAdded:
		if r := of(func(r *repeat) bool { return r.RepeatId == b.QueueItemAdded.RepeatId }); r != nil {
			r.item, r.since = b.QueueItemAdded.ItemId, at
		}
	case *pb.Event_QueueItemCancelled:
		if r := of(func(r *repeat) bool { return strings.EqualFold(r.item, b.QueueItemCancelled.ItemId) }); r != nil {
			r.item, r.since = "", at
		}
	case *pb.Event_GoalStarted:
		if r := of(func(r *repeat) bool { return r.item != "" && strings.EqualFold(r.item, b.GoalStarted.QueueItemId) }); r != nil {
			r.item, r.goal = "", b.GoalStarted.GoalId
			if r.OpenPr {
				s.ahead[r.goal] = true
			}
		}
	case *pb.Event_GoalStateChanged:
		if st := b.GoalStateChanged.State; st != pb.GoalState_GOAL_STATE_FINISHED && st != pb.GoalState_GOAL_STATE_DROPPED {
			return
		}
		if r := of(func(r *repeat) bool { return r.goal != "" && r.goal == b.GoalStateChanged.GoalId }); r != nil {
			r.goal, r.since = "", at
		}
	}
}

// comeUp puts what is due on the Queue.
func (c *Crew) comeUp(ctx context.Context, now time.Time) error {
	if c.now.paused {
		return nil
	}
	for _, r := range c.now.repeats {
		if at := r.next(); r.Off || r.item != "" || r.goal != "" || at.IsZero() || at.After(now) {
			continue
		}
		r.item = "Q-" + ulid.Make().String()[20:] // before the event comes back
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{
			ItemId: r.item, Text: r.Text, CostEstimate: r.Budget, RepeatId: r.RepeatId}}}); err != nil {
			return err
		}
	}
	return nil
}
