package room

import (
	"context"
	"slices"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Summary is what the room tabs and the fleet show about a room.
type Summary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Colour    string `json:"colour"`
	Priority  int32  `json:"priority"` // 1 goes first, 0 is unset
	Needs     int    `json:"needs"`    // decisions waiting on you
	Paused    bool   `json:"paused"`
	PausedWhy string `json:"-"`
	Behind    bool   `json:"behind"`  // a task still open is past its estimate
	Working   int    `json:"working"` // agents working right now
	Busy      int    `json:"busy"`    // those, and agents thinking: stopping orchyd cuts them off
	Archived  bool   `json:"archived"`

	Goal  string `json:"goal"`
	Open  bool   `json:"open"` // it isn't over yet
	Done  int    `json:"done"` // of the goal's tasks
	Total int    `json:"total"`
	Queue Queue  `json:"queue"`

	Cap      float64   `json:"cap"`      // dollars a day
	Spent    float64   `json:"spent"`    // today
	Hour     float64   `json:"hour"`     // in the last hour
	Activity [30]int   `json:"activity"` // steps and messages in the last hour, two minutes each
	Crew     []Agent   `json:"crew"`
	Waiting  []Card    `json:"waiting"` // the decisions, oldest first
	Last     time.Time `json:"last"`    // when something last happened
}

// Agent is a crew member at a glance.
type Agent struct {
	Name  string         `json:"name"`
	Role  pb.Role        `json:"role"`
	State pb.MemberState `json:"state"`
}

// Card is a decision waiting on the person.
type Card struct {
	ID          string    `json:"id"`
	By          string    `json:"by"`
	Summary     string    `json:"summary"`
	Options     []string  `json:"options"`
	Recommended int32     `json:"recommended"`
	PR          bool      `json:"pr"` // read what it will publish before answering
	At          time.Time `json:"at"`
}

// Spent adds up what runs ending since a time have cost, by provider.
func (r *Room) Spent(ctx context.Context, since time.Time) (map[pb.Provider]int64, error) {
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return nil, err
	}
	return spent(evs, since), nil
}

func spent(evs []*pb.Event, since time.Time) map[pb.Provider]int64 {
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
	return out
}

// Summarize folds the room's log into its Summary.
func (r *Room) Summarize(ctx context.Context) (Summary, error) {
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return Summary{ID: r.ID}, err
	}
	return r.summary(evs, time.Now()), nil
}

func (r *Room) summary(evs []*pb.Event, now time.Time) Summary {
	s := Summary{ID: r.ID, Name: r.ID, Colour: "#9BA1AB", Queue: Queue{}, Crew: []Agent{}, Waiting: []Card{}}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	type task struct {
		goal         string
		done, behind bool
	}
	var goal string
	var lifted float64 // the cap, raised for today
	titles, tasks := map[string]string{}, map[string]*task{}
	var order []string
	crew := map[string]*Agent{}
	for _, ev := range evs {
		at := ev.At.AsTime()
		s.Last = at
		s.Queue.Apply(ev)
		did := func() {
			if n := int(now.Sub(at) / (2 * time.Minute)); n >= 0 && n < len(s.Activity) {
				s.Activity[len(s.Activity)-1-n]++
			}
		}
		switch b := ev.Body.(type) {
		case *pb.Event_RoomCreated:
			s.Name, s.Colour = b.RoomCreated.Name, b.RoomCreated.Colour
			s.Cap = float64(b.RoomCreated.GetSettings().GetDailyCap().GetMicros()) / 1e6
		case *pb.Event_RoomSettingsChanged:
			s.Cap = float64(b.RoomSettingsChanged.GetSettings().GetDailyCap().GetMicros()) / 1e6
		case *pb.Event_DailyCapLifted:
			if b.DailyCapLifted.Scope == "room" && !at.Before(midnight) {
				lifted = float64(b.DailyCapLifted.Limit.GetMicros()) / 1e6
			}
		case *pb.Event_RoomPaused:
			s.Paused, s.PausedWhy = true, b.RoomPaused.Reason
		case *pb.Event_RoomResumed:
			s.Paused = false
		case *pb.Event_RoomArchived:
			s.Archived = true
		case *pb.Event_RoomRestored:
			s.Archived = false
		case *pb.Event_RoomPrioritySet:
			s.Priority = b.RoomPrioritySet.Priority
		case *pb.Event_GoalStarted:
			goal = b.GoalStarted.GoalId
			s.Open = true
			titles[goal] = b.GoalStarted.Title
		case *pb.Event_GoalStateChanged:
			if b.GoalStateChanged.State == pb.GoalState_GOAL_STATE_ACTIVE {
				goal = b.GoalStateChanged.GoalId // taken up again
			}
			if b.GoalStateChanged.GoalId == goal {
				s.Open = b.GoalStateChanged.State == pb.GoalState_GOAL_STATE_ACTIVE
			}
		case *pb.Event_TaskCreated:
			tasks[b.TaskCreated.TaskId] = &task{goal: b.TaskCreated.GoalId}
		case *pb.Event_TaskBehind:
			if t := tasks[b.TaskBehind.TaskId]; t != nil {
				t.behind = true
			}
		case *pb.Event_TaskStateChanged:
			did()
			if t := tasks[b.TaskStateChanged.TaskId]; t != nil {
				t.done = b.TaskStateChanged.State == pb.TaskState_TASK_STATE_DONE
				if t.done {
					t.behind = false
				}
				if b.TaskStateChanged.State == pb.TaskState_TASK_STATE_DROPPED {
					delete(tasks, b.TaskStateChanged.TaskId)
				}
			}
		case *pb.Event_ApprovalRequested:
			x := b.ApprovalRequested
			by := ev.ActorId
			if a := crew[by]; a != nil {
				by = a.Name
			}
			s.Waiting = append(s.Waiting, Card{ID: x.ApprovalId, By: by, Summary: x.Summary, Options: x.Options, Recommended: x.RecommendedOption, PR: x.PullRequest != nil, At: at})
		case *pb.Event_ApprovalAnswered:
			// Asking why gets a reply; the decision still waits.
			if b.ApprovalAnswered.Answer != pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY {
				s.Waiting = slices.DeleteFunc(s.Waiting, func(c Card) bool { return c.ID == b.ApprovalAnswered.ApprovalId })
			}
		case *pb.Event_MemberJoined:
			if c := b.MemberJoined.Config; c.GetRole() != pb.Role_ROLE_PERSON {
				if !slices.Contains(order, b.MemberJoined.MemberId) {
					order = append(order, b.MemberJoined.MemberId)
				}
				crew[b.MemberJoined.MemberId] = &Agent{Name: c.GetName(), Role: c.GetRole(), State: pb.MemberState_MEMBER_STATE_IDLE}
			}
		case *pb.Event_MemberUpdated:
			if a := crew[b.MemberUpdated.MemberId]; a != nil {
				a.Name, a.Role = b.MemberUpdated.GetConfig().GetName(), b.MemberUpdated.GetConfig().GetRole()
			}
		case *pb.Event_MemberStateChanged:
			if a := crew[b.MemberStateChanged.MemberId]; a != nil {
				a.State = b.MemberStateChanged.State
			}
		case *pb.Event_MemberLeft:
			delete(crew, b.MemberLeft.MemberId)
		case *pb.Event_MessagePosted, *pb.Event_RunStep:
			did()
		}
	}
	s.Cap = max(s.Cap, lifted)
	s.Goal = titles[goal]
	for _, t := range tasks {
		s.Behind = s.Behind || t.behind
		if t.goal == goal {
			s.Total++
			if t.done {
				s.Done++
			}
		}
	}
	for _, id := range order {
		a := crew[id]
		if a == nil {
			continue
		}
		s.Crew = append(s.Crew, *a)
		switch a.State {
		case pb.MemberState_MEMBER_STATE_WORKING:
			s.Working++
			s.Busy++
		case pb.MemberState_MEMBER_STATE_THINKING:
			s.Busy++
		}
	}
	s.Needs = len(s.Waiting)
	for _, micros := range spent(evs, midnight) {
		s.Spent += float64(micros) / 1e6
	}
	for _, micros := range spent(evs, now.Add(-time.Hour)) {
		s.Hour += float64(micros) / 1e6
	}
	return s
}
