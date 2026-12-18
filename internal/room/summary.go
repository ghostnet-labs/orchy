package room

import (
	"context"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Summary is what the room tabs show about a room you aren't looking at.
type Summary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Colour    string `json:"colour"`
	Needs     int    `json:"needs"`   // decisions waiting on you
	Paused    bool   `json:"paused"`  // the room is paused
	Behind    bool   `json:"behind"`  // a task still open is past its estimate
	Working   int    `json:"working"` // agents working right now
	Busy      int    `json:"busy"`    // those, and agents thinking: stopping orchyd cuts them off
	Goal      string `json:"goal"`
	Archived  bool   `json:"archived"`
	PausedWhy string `json:"-"`
	Queue     Queue  `json:"queue"`
}

// Spent adds up what runs ending since a time have cost, by provider.
func (r *Room) Spent(ctx context.Context, since time.Time) (map[pb.Provider]int64, error) {
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return nil, err
	}
	out, by, sofar := map[pb.Provider]int64{}, map[string]pb.Provider{}, map[string]int64{}
	for _, ev := range evs {
		switch b := ev.Body.(type) {
		case *pb.Event_RunStarted:
			by[ev.RunId] = b.RunStarted.Provider
		case *pb.Event_RunCostRecorded:
			sofar[ev.RunId] = b.RunCostRecorded.GetCost().GetMicros()
		case *pb.Event_RunFinished:
			if !ev.At.AsTime().Before(since) {
				out[by[ev.RunId]] += b.RunFinished.GetCost().GetMicros()
			}
			delete(sofar, ev.RunId)
		case *pb.Event_RunInterrupted:
			// Cut off by orchyd stopping, so it never finishes.
			if micros, ok := sofar[ev.RunId]; ok && ev.ActorId == "orchyd" && !ev.At.AsTime().Before(since) {
				out[by[ev.RunId]] += micros
				delete(sofar, ev.RunId)
			}
		}
	}
	return out, nil
}

// Summarize folds the room's log into its Summary.
func (r *Room) Summarize(ctx context.Context) (Summary, error) {
	s := Summary{ID: r.ID, Name: r.ID, Colour: "#9BA1AB", Queue: Queue{}}
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return s, err
	}
	open := map[string]bool{}   // approvals waiting
	behind := map[string]bool{} // tasks behind and not finished
	state := map[string]pb.MemberState{}
	for _, ev := range evs {
		s.Queue.Apply(ev)
		switch b := ev.Body.(type) {
		case *pb.Event_RoomCreated:
			s.Name, s.Colour = b.RoomCreated.Name, b.RoomCreated.Colour
		case *pb.Event_RoomPaused:
			s.Paused, s.PausedWhy = true, b.RoomPaused.Reason
		case *pb.Event_RoomArchived:
			s.Archived = true
		case *pb.Event_RoomRestored:
			s.Archived = false
		case *pb.Event_RoomResumed:
			s.Paused = false
		case *pb.Event_GoalStarted:
			s.Goal = b.GoalStarted.Title
		case *pb.Event_ApprovalRequested:
			open[b.ApprovalRequested.ApprovalId] = true
		case *pb.Event_ApprovalAnswered:
			// Asking why gets a reply; the decision still waits.
			if b.ApprovalAnswered.Answer != pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY {
				delete(open, b.ApprovalAnswered.ApprovalId)
			}
		case *pb.Event_TaskBehind:
			behind[b.TaskBehind.TaskId] = true
		case *pb.Event_TaskStateChanged:
			if st := b.TaskStateChanged.State; st == pb.TaskState_TASK_STATE_DONE || st == pb.TaskState_TASK_STATE_DROPPED {
				delete(behind, b.TaskStateChanged.TaskId)
			}
		case *pb.Event_MemberStateChanged:
			state[b.MemberStateChanged.MemberId] = b.MemberStateChanged.State
		case *pb.Event_MemberLeft:
			delete(state, b.MemberLeft.MemberId)
		}
	}
	s.Needs, s.Behind = len(open), len(behind) > 0
	for _, st := range state {
		if st == pb.MemberState_MEMBER_STATE_WORKING {
			s.Working++
		}
		if st == pb.MemberState_MEMBER_STATE_WORKING || st == pb.MemberState_MEMBER_STATE_THINKING {
			s.Busy++
		}
	}
	return s, nil
}
