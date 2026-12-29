package crew

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Who works where, and the helpers an Engineer or Reviewer gets when there is
// enough to do at once (PLAN: Subagents).

// fanOut is how many tasks must be workable at the same time before helpers
// are worth what they cost.
const fanOut = 3

// at is a worker's place to work, made the first time.
func (c *Crew) at(worker string) Hands {
	c.handsMu.Lock()
	defer c.handsMu.Unlock()
	h := c.workers[worker]
	if h == nil {
		s := c.now
		h = c.Hands(c, &pb.RepoBinding{Url: s.repo, BaseBranch: s.branch}, s.isolation, worker)
		c.workers[worker] = h
	}
	return h
}

// alone reports whether the room has only one VM: macOS allows too few.
func (c *Crew) alone() bool { return c.now.isolation == pb.Isolation_ISOLATION_MACOS_VM }

// coderAt is where a member codes, and checksAt where finished work is checked:
// never on a machine someone is coding on, except in a macOS room.
func (c *Crew) coderAt(id string) Hands {
	if c.alone() {
		return c.hands
	}
	return c.at(id)
}

func (c *Crew) checksAt() Hands {
	if c.alone() {
		return c.hands
	}
	return c.at("check")
}

// newWork reports whether a reason to wake the Director is surely new work: a
// plain message may only be a question, and that needs no machine.
func newWork(why string) bool {
	return (strings.Contains(why, "start_goal") || strings.Contains(why, sentAs(pb.MessageKind_MESSAGE_KIND_QUEUE))) && !strings.Contains(why, sortIt)
}

// soon is the task the crew is about to start on, while it is still being
// planned: one waiting for its contract, or the first of new work.
func (c *Crew) soon() string {
	s, now := c.now, c.now.goalNow()
	next, planned := fmt.Sprintf("T-%d", len(s.tasks)+1), false
	for _, t := range s.tasks {
		if t.goal != now {
			continue
		}
		if m := s.members[t.owner]; m != nil && isEngineer(m) && t.state == pb.TaskState_TASK_STATE_TODO && len(t.contract.GetCriteria()) == 0 {
			return t.id
		}
		planned = true
	}
	if now != "" && !planned {
		return next
	}
	if d := s.director(); d != nil && now == "" && slices.ContainsFunc(c.pending[d.id], newWork) {
		return next
	}
	return ""
}

// warm starts the machine that work will need while it is still being planned
// or read, as booting one takes most of a minute. A wrong guess costs a VM that
// stops when it has been idle a while, and what fails here is met again, and
// said, when the work starts.
func (c *Crew) warm(ctx context.Context) {
	if c.hands == nil {
		return
	}
	s := c.now
	if c.toCheck && !c.alone() {
		h := c.at("check")
		c.errands.Go(func() { h.Warm(ctx, "") })
	}
	c.toCheck = false
	es, id := s.withRole(pb.Role_ROLE_ENGINEER), c.soon()
	if id == "" {
		c.warmed = ""
	}
	if id == "" || id == c.warmed || len(es) == 0 || len(c.on) > 0 {
		return
	}
	for who := range c.busy { // a check may be running on what would be wiped
		if m := s.members[s.root(who)]; m == nil || (m.cfg.GetRole() != pb.Role_ROLE_DIRECTOR && m.cfg.GetRole() != pb.Role_ROLE_TECH_LEAD) {
			return
		}
	}
	if !c.warming.TryLock() { // here, so that a run started next waits for it
		return
	}
	c.warmed = id
	h, wipe := c.coderAt(es[0].id), s.cleanFor(&task{goal: cmp.Or(s.goalNow(), "the next")})
	c.errands.Go(func() {
		defer c.warming.Unlock()
		if wipe && !c.clean {
			c.stopVMs()
			if c.hands.Reset(ctx) != nil {
				return
			}
			c.clean = true
		}
		h.Warm(ctx, id)
	})
}

// discard deletes the machines helpers had for tasks that are done, once nobody
// is on them: each takes several GB. After a restart it looks again at every
// task done.
func (c *Crew) discard(ctx context.Context) {
	if c.hands == nil {
		return
	}
	var tasks []string
	for id := range c.over {
		if !slices.Contains(slices.Collect(maps.Values(c.on)), id) {
			tasks = append(tasks, id)
			delete(c.over, id)
		}
	}
	if len(tasks) == 0 {
		return
	}
	c.errands.Go(func() {
		if err := c.hands.Discard(ctx, tasks...); err != nil && ctx.Err() == nil {
			c.oops(err)
		}
	})
}

func (c *Crew) stopVMs() {
	c.handsMu.Lock()
	all := slices.Collect(maps.Values(c.workers))
	c.handsMu.Unlock()
	for _, h := range all {
		h.Stop()
	}
}

// worksOn is who to tell about a task under way: the helper on it, or its owner.
func (c *Crew) worksOn(t *task) string {
	for id, on := range c.on {
		if on == t.id {
			return id
		}
	}
	return t.owner
}

// dispatchEngineer passes what people say to the runs under way, and starts
// what is ready: the next task for the Engineer, and others beside it for
// helpers. Anything else said to an Engineer is answered in an ordinary wake.
func (c *Crew) dispatchEngineer(ctx context.Context, m *member) error {
	s := c.now
	for id := range c.on {
		why := c.pending[id]
		if s.root(id) != m.id || len(why) == 0 {
			continue
		}
		c.liveMu.Lock()
		run := ""
		for r, l := range c.live {
			if l.who == id && l.task != "" {
				run = r
			}
		}
		c.liveMu.Unlock()
		if run == "" {
			continue
		}
		to := s.answering(why)
		c.liveMu.Lock()
		if l := c.live[run]; l != nil {
			l.asked = ""
			if to != nil {
				l.asked = to.id
			}
		}
		c.liveMu.Unlock()
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.coderAt(id).Steer(sctx, run, "While you work, this came in. Take it into account, and if it needs an answer, give it with the answer tool:\n"+strings.Join(why, "\n"))
		cancel()
		if err == nil { // otherwise it hasn't started yet; the next event tries again
			delete(c.pending, id)
		}
	}
	if m.stat == pb.MemberState_MEMBER_STATE_PAUSED || (c.alone() && len(c.on) > 0) {
		return nil
	}

	// What can be worked on beside what already is.
	var taken, free []*task
	for _, id := range c.on {
		if t := s.task(id); t != nil {
			taken = append(taken, t)
		}
	}
	for _, t := range s.ready(m.id) {
		if !slices.ContainsFunc(append(slices.Clone(taken), free...), func(o *task) bool { return o == t || !t.apart(o) }) || len(taken)+len(free) == 0 {
			free = append(free, t)
		}
	}
	if len(free) == 0 {
		return nil
	}
	if c.hands == nil {
		return c.tell(ctx, "hands:"+free[0].id, fmt.Sprintf("%s can't start %s: this room has no repository to work on.", m.cfg.Name, free[0].id))
	}
	start := func(id string, t *task, why []string) (bool, error) {
		if s.cleanFor(t) && len(c.on) > 0 {
			return false, nil // the VMs are made clean once nobody uses them
		}
		if over, err := c.overCap(ctx, s, id, t.id); over || err != nil {
			return false, err
		}
		c.on[id] = t.id
		c.start(ctx, id, func(wctx context.Context) {
			c.code(wctx, ctx, id, t.id, why)
			if id != m.id {
				c.dismiss(ctx, id)
			}
		})
		return true, nil
	}
	if c.busy[m.id] == nil {
		why := c.pending[m.id]
		ok, err := start(m.id, free[0], why)
		if err != nil || !ok {
			return err
		}
		delete(c.pending, m.id)
		free, taken = free[1:], append(taken, free[0])
	}
	for _, t := range free {
		if c.alone() || len(taken)+len(free) < fanOut || s.cleanFor(t) {
			return nil
		}
		id := c.hire(s, m)
		if id == "" {
			return nil
		}
		if err := c.join(ctx, m, id, t.id); err != nil {
			return err
		}
		if ok, err := start(id, t, nil); err != nil || !ok {
			if !ok {
				c.dismiss(ctx, id)
			}
			return err
		}
	}
	return nil
}

// hire is the id of the next helper a member may have, or "".
func (c *Crew) hire(s *state, m *member) string {
	for n := 1; n <= int(s.settings.GetHelpers()); n++ {
		if id := fmt.Sprintf("%s.%d", m.id, n); c.busy[id] == nil {
			return id
		}
	}
	return ""
}

// join puts a helper in the room, under its lead: its role, model and budget.
func (c *Crew) join(ctx context.Context, lead *member, id, task string) error {
	cfg := proto.CloneOf(lead.cfg)
	cfg.Name += "·" + id[strings.LastIndex(id, ".")+1:]
	cfg.Role, cfg.ParentId = pb.Role_ROLE_SUBAGENT, lead.id
	if m := lead.cfg.GetHelperModel(); m != "" {
		cfg.Model, cfg.Provider = m, lead.cfg.HelperProvider
	}
	if e := lead.cfg.GetHelperEffort(); e != pb.Effort_EFFORT_UNSPECIFIED {
		cfg.Effort = e
	}
	ev := &pb.Event{ActorId: lead.id, TaskId: task, Body: &pb.Event_SubagentStarted{SubagentStarted: &pb.SubagentStarted{SubagentId: id, ParentId: lead.id, TaskId: task, Config: cfg}}}
	got, err := c.room.Append(ctx, ev)
	if err == nil {
		c.now.apply(got) // it is wanted before the event comes back, and applying it twice is harmless
	}
	return err
}

// dismiss ends a helper's stay, and gives its VM's memory back.
func (c *Crew) dismiss(ctx context.Context, id string) {
	c.handsMu.Lock()
	h := c.workers[id]
	delete(c.workers, id)
	c.handsMu.Unlock()
	if h != nil {
		h.Stop()
	}
	if ctx.Err() != nil {
		return
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_SubagentFinished{SubagentFinished: &pb.SubagentFinished{SubagentId: id, Result: pb.RunResult_RUN_RESULT_OK}}}); err != nil {
		c.oops(err)
	}
}

// split finds the task in a reason to wake that a helper can take by itself: a
// review to make, or a contract to write.
var split = regexp.MustCompile(`^- (?:.* handed in (T-\d+) for review: |.* created (T-\d+), ".*", for .*\. Write its contract )`)

// shareOut lets a Reviewer or Tech Lead who is already on one such thing have
// helpers for the others that wait.
func (c *Crew) shareOut(ctx context.Context, m *member) error {
	s := c.now
	if s.settings.GetHelpers() == 0 || c.alone() || m.stat == pb.MemberState_MEMBER_STATE_PAUSED {
		return nil
	}
	var rest []string
	first := c.busy[m.id] == nil // it takes one itself
	for _, why := range c.pending[m.id] {
		x := split.FindStringSubmatch(why)
		id := ""
		if x != nil && !first {
			id = c.hire(s, m)
		}
		if x != nil {
			first = false
		}
		if id == "" {
			rest = append(rest, why)
			continue
		}
		if over, err := c.overCap(ctx, s, m.id, ""); over || err != nil {
			return err
		}
		if err := c.join(ctx, m, id, x[1]+x[2]); err != nil {
			return err
		}
		c.start(ctx, id, func(wctx context.Context) {
			c.wake(wctx, ctx, id, []string{why})
			c.dismiss(ctx, id)
		})
	}
	if len(rest) == 0 {
		delete(c.pending, m.id)
	} else {
		c.pending[m.id] = rest
	}
	return nil
}
