package room

import (
	"context"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Goal is a goal as another room needs to know it.
type Goal struct {
	ID, Title string
	State     pb.GoalState
}

// Goals are the room's goals, and the id of the one it is on, or "".
func (r *Room) Goals(ctx context.Context) (all map[string]Goal, active string, err error) {
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return nil, "", err
	}
	all = map[string]Goal{}
	for _, ev := range evs {
		switch b := ev.Body.(type) {
		case *pb.Event_GoalStarted:
			all[b.GoalStarted.GoalId] = Goal{b.GoalStarted.GoalId, b.GoalStarted.Title, pb.GoalState_GOAL_STATE_ACTIVE}
			active = b.GoalStarted.GoalId
		case *pb.Event_GoalStateChanged:
			g := all[b.GoalStateChanged.GoalId]
			g.State = b.GoalStateChanged.State
			all[g.ID] = g
			if g.State == pb.GoalState_GOAL_STATE_ACTIVE {
				active = g.ID
			} else if active == g.ID {
				active = ""
			}
		}
	}
	return all, active, nil
}
