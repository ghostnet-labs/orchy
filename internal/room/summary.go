package room

import (
	"context"
	"slices"
	"sync"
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

	Cap     float64   `json:"cap"`    // dollars a day
	Spent   float64   `json:"spent"`  // today
	Hour    float64   `json:"hour"`   // in the last hour
	Active  time.Time `json:"active"` // when someone last said or did something
	Crew    []Agent   `json:"crew"`
	Waiting []Card    `json:"waiting"` // the decisions, oldest first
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

// folded is what a room's log adds up to, kept so that only what is new has to
// be read: the page asks for every room's Summary every few seconds.
type folded struct {
	mu       sync.Mutex
	seq      int64 // the last event in it
	s        Summary
	goal     string
	titles   map[string]string
	tasks    map[string]*tally
	order    []string
	crew     map[string]*Agent
	lifted   float64 // the cap, raised for the day of liftedAt
	liftedAt time.Time

	costs []cost
	by    map[string]pb.Provider // runs, and what those still going have cost
	sofar map[string]int64
	going []string // runs that haven't ended, in the order they started
}

type tally struct {
	goal         string
	done, behind bool
}

// cost is what a run had cost when it ended.
type cost struct {
	at     time.Time
	by     pb.Provider
	micros int64
}

func (r *Room) fold(ctx context.Context) error {
	f := &r.folded
	if f.tasks == nil {
		f.s = Summary{ID: r.ID, Name: r.ID, Colour: "#9BA1AB"}
		f.titles, f.tasks, f.crew = map[string]string{}, map[string]*tally{}, map[string]*Agent{}
		f.by, f.sofar = map[string]pb.Provider{}, map[string]int64{}
	}
	evs, err := r.Since(ctx, f.seq, -1)
	for _, ev := range evs {
		f.apply(ev)
		f.seq = ev.Seq
	}
	return err
}

// Spent adds up what runs ending since a time have cost, by provider.
func (r *Room) Spent(ctx context.Context, since time.Time) (map[pb.Provider]int64, error) {
	r.folded.mu.Lock()
	defer r.folded.mu.Unlock()
	if err := r.fold(ctx); err != nil {
		return nil, err
	}
	return r.folded.spent(since), nil
}

func (f *folded) spent(since time.Time) map[pb.Provider]int64 {
	out := map[pb.Provider]int64{}
	for _, c := range f.costs {
		if !c.at.Before(since) {
			out[c.by] += c.micros
		}
	}
	return out
}

// Going is the runs that haven't ended, in the order they started.
func (r *Room) Going(ctx context.Context) ([]string, error) {
	r.folded.mu.Lock()
	defer r.folded.mu.Unlock()
	if err := r.fold(ctx); err != nil {
		return nil, err
	}
	return slices.Clone(r.folded.going), nil
}

// Summarize is the room's Summary as of now.
func (r *Room) Summarize(ctx context.Context) (Summary, error) {
	r.folded.mu.Lock()
	defer r.folded.mu.Unlock()
	if err := r.fold(ctx); err != nil {
		return Summary{ID: r.ID}, err
	}
	return r.folded.summary(time.Now()), nil
}

func (f *folded) apply(ev *pb.Event) {
	s, at := &f.s, ev.At.AsTime()
	s.Queue.Apply(ev)
	did := func() { s.Active = at }
	ended := func() { f.going = slices.DeleteFunc(f.going, func(id string) bool { return id == ev.RunId }) }
	switch b := ev.Body.(type) {
	case *pb.Event_RunStarted:
		f.by[ev.RunId] = b.RunStarted.Provider
		f.going = append(f.going, ev.RunId)
	case *pb.Event_RunCostRecorded:
		f.sofar[ev.RunId] = b.RunCostRecorded.GetCost().GetMicros()
	case *pb.Event_RunFinished:
		ended()
		f.costs = append(f.costs, cost{at, f.by[ev.RunId], b.RunFinished.GetCost().GetMicros()})
		delete(f.sofar, ev.RunId)
	case *pb.Event_RunInterrupted:
		ended()
		// Cut off by orchyd stopping, so it never finishes.
		if micros, ok := f.sofar[ev.RunId]; ok && ev.ActorId == "orchyd" {
			f.costs = append(f.costs, cost{at, f.by[ev.RunId], micros})
			delete(f.sofar, ev.RunId)
		}
	case *pb.Event_RoomCreated:
		s.Name, s.Colour = b.RoomCreated.Name, b.RoomCreated.Colour
		s.Cap = float64(b.RoomCreated.GetSettings().GetDailyCap().GetMicros()) / 1e6
	case *pb.Event_RoomSettingsChanged:
		s.Cap = float64(b.RoomSettingsChanged.GetSettings().GetDailyCap().GetMicros()) / 1e6
	case *pb.Event_DailyCapLifted:
		if b.DailyCapLifted.Scope == "room" {
			f.lifted, f.liftedAt = float64(b.DailyCapLifted.Limit.GetMicros())/1e6, at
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
		f.goal = b.GoalStarted.GoalId
		s.Open = true
		f.titles[f.goal] = b.GoalStarted.Title
	case *pb.Event_GoalStateChanged:
		if b.GoalStateChanged.State == pb.GoalState_GOAL_STATE_ACTIVE {
			f.goal = b.GoalStateChanged.GoalId // taken up again
		}
		if b.GoalStateChanged.GoalId == f.goal {
			s.Open = b.GoalStateChanged.State == pb.GoalState_GOAL_STATE_ACTIVE
		}
	case *pb.Event_TaskCreated:
		f.tasks[b.TaskCreated.TaskId] = &tally{goal: b.TaskCreated.GoalId}
	case *pb.Event_TaskBehind:
		if t := f.tasks[b.TaskBehind.TaskId]; t != nil {
			t.behind = true
		}
	case *pb.Event_TaskStateChanged:
		did()
		if t := f.tasks[b.TaskStateChanged.TaskId]; t != nil {
			t.done = b.TaskStateChanged.State == pb.TaskState_TASK_STATE_DONE
			if t.done {
				t.behind = false
			}
			if b.TaskStateChanged.State == pb.TaskState_TASK_STATE_DROPPED {
				delete(f.tasks, b.TaskStateChanged.TaskId)
			}
		}
	case *pb.Event_ApprovalRequested:
		x := b.ApprovalRequested
		by := ev.ActorId
		if a := f.crew[by]; a != nil {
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
			if !slices.Contains(f.order, b.MemberJoined.MemberId) {
				f.order = append(f.order, b.MemberJoined.MemberId)
			}
			f.crew[b.MemberJoined.MemberId] = &Agent{Name: c.GetName(), Role: c.GetRole(), State: pb.MemberState_MEMBER_STATE_IDLE}
		}
	case *pb.Event_MemberUpdated:
		if a := f.crew[b.MemberUpdated.MemberId]; a != nil {
			a.Name, a.Role = b.MemberUpdated.GetConfig().GetName(), b.MemberUpdated.GetConfig().GetRole()
		}
	case *pb.Event_MemberStateChanged:
		if a := f.crew[b.MemberStateChanged.MemberId]; a != nil {
			a.State = b.MemberStateChanged.State
		}
	case *pb.Event_MemberLeft:
		delete(f.crew, b.MemberLeft.MemberId)
	case *pb.Event_MessagePosted, *pb.Event_RunStep:
		did()
	}
}

// summary finishes one: what depends on the time, and on everything before it.
func (f *folded) summary(now time.Time) Summary {
	s, goal := f.s, f.goal // its slices are copied: f goes on changing them
	s.Queue = make(Queue, len(f.s.Queue))
	for i, x := range f.s.Queue {
		one := *x
		s.Queue[i] = &one
	}
	s.Waiting, s.Crew = append([]Card{}, f.s.Waiting...), []Agent{}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !f.liftedAt.Before(midnight) {
		s.Cap = max(s.Cap, f.lifted)
	}
	if !s.Open {
		goal = "" // it is over: what is under way is what counts
	}
	s.Goal = f.titles[goal]
	for _, t := range f.tasks {
		s.Behind = s.Behind || t.behind
		if goal != "" && t.goal == goal {
			s.Total++
			if t.done {
				s.Done++
			}
		}
	}
	for _, id := range f.order {
		a := f.crew[id]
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
	for _, micros := range f.spent(midnight) {
		s.Spent += float64(micros) / 1e6
	}
	for _, micros := range f.spent(now.Add(-time.Hour)) {
		s.Hour += float64(micros) / 1e6
	}
	return s
}
