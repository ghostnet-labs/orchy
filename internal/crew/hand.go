package crew

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// What the person may do to a task by hand: give it to someone else, or give
// it more time. Each returns the events that do it, from a room's record.

const longest = 24 * 60 // minutes

func underWay(evs []*pb.Event, id string) (*state, *task, error) {
	s := fold(evs)
	t := s.task(id)
	switch {
	case t == nil:
		return nil, nil, fmt.Errorf("there is no task %q", id)
	case t.state == pb.TaskState_TASK_STATE_REVIEW || t.state == pb.TaskState_TASK_STATE_DONE || t.state == pb.TaskState_TASK_STATE_DROPPED:
		return nil, nil, fmt.Errorf("the work on %s is over: it is %s", t.id, map[pb.TaskState]string{
			pb.TaskState_TASK_STATE_REVIEW: "in review", pb.TaskState_TASK_STATE_DONE: "done", pb.TaskState_TASK_STATE_DROPPED: "dropped"}[t.state])
	}
	return s, t, nil
}

// HandOver gives a task to another member who does the same kind of work. One
// that was stopped starts again with them, and a run under way on it ends.
func HandOver(evs []*pb.Event, id, to string) ([]*pb.Event, error) {
	s, t, err := underWay(evs, id)
	if err != nil {
		return nil, err
	}
	m, was := s.members[to], s.members[t.owner]
	switch {
	case m == nil || m.left:
		return nil, errors.New("they aren't in this room")
	case m.id == t.owner:
		return nil, fmt.Errorf("%s has %s already", m.cfg.Name, t.id)
	case was != nil && m.cfg.Role != was.cfg.Role, was == nil && !isEngineer(m) && !isOperator(m):
		return nil, fmt.Errorf("%s can't take %s: a task goes to someone who does the same kind of work", m.cfg.Name, t.id)
	}
	out := []*pb.Event{{ActorId: person, TaskId: t.id, Body: &pb.Event_TaskAssigned{TaskAssigned: &pb.TaskAssigned{TaskId: t.id, OwnerId: m.id}}}}
	if t.state == pb.TaskState_TASK_STATE_BLOCKED {
		out = append(out, &pb.Event{ActorId: person, TaskId: t.id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{
			TaskId: t.id, State: pb.TaskState_TASK_STATE_TODO, Reason: "Handed to " + m.cfg.Name + "."}}})
	}
	return out, nil
}

// GiveTime sets how long a task should take, and its tokens in proportion, so
// that the time given isn't cut short by what it was meant to use. One that had
// stopped, as when it outgrew its plan, starts again.
func GiveTime(evs []*pb.Event, id string, minutes int32) ([]*pb.Event, error) {
	_, t, err := underWay(evs, id)
	if err != nil {
		return nil, err
	}
	was := t.contract.GetEstimate()
	switch {
	case was.GetMinutes() <= 0:
		return nil, fmt.Errorf("%s has no estimate yet", t.id)
	case minutes < 1 || minutes > longest:
		return nil, fmt.Errorf("give it between 1 minute and %d hours", longest/60)
	}
	out := []*pb.Event{{ActorId: person, TaskId: t.id, Body: &pb.Event_TaskEstimateChanged{TaskEstimateChanged: &pb.TaskEstimateChanged{
		TaskId: t.id, Estimate: &pb.Estimate{Minutes: minutes, Tokens: was.Tokens * int64(minutes) / int64(was.Minutes)}}}}}
	if t.state == pb.TaskState_TASK_STATE_BLOCKED && minutes > was.Minutes {
		out = append(out, &pb.Event{ActorId: person, TaskId: t.id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{
			TaskId: t.id, State: pb.TaskState_TASK_STATE_TODO, Reason: fmt.Sprintf("It may take %s in all now.", plural(int(minutes), "minute"))}}})
	}
	return out, nil
}

// reestimated is a contract with another estimate.
func reestimated(c *pb.Contract, e *pb.Estimate) *pb.Contract {
	if c == nil {
		c = &pb.Contract{}
	}
	c = proto.CloneOf(c)
	c.Estimate = e
	return c
}

// handed stops a run on a task that the person gave to someone else. What it
// did is kept on the branch, for them to carry on from.
func (c *Crew) handed(task string, to *member) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	for _, l := range c.live {
		if l.task == task && c.now.root(l.who) != to.id && c.busy[l.who] != nil {
			l.handed = to.cfg.Name
			c.busy[l.who]()
		}
	}
}
