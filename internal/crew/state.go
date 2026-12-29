package crew

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/room"
)

const (
	person = "you"    // the person's member id
	daemon = "orchyd" // who orchyd's own messages are from
)

// state is the room as an agent needs to see it, folded from its events.
type state struct {
	seq                int64  // the last event in it
	files              []sent // what the person attached, oldest first
	name, repo, branch string
	isolation          pb.Isolation
	settings           *pb.RoomSettings
	paused             bool
	priority           int32
	members            map[string]*member
	order              []string
	goal               *goal // the latest
	goals              map[string]*goal
	tasks              []*task
	queue              room.Queue
	repeats            []*repeat
	decisions          []string
	notices            []*notice
	promoted           []*notice // off the list, for the Director to act on
	approvals          []*approval
	consults           map[string]*consult
	notes              map[string][]string
	talk               []line // what people and agents said and did, oldest first
	summary            string // of the talk up to summed
	summed             int64
	digested           time.Time       // when the last digest was posted
	briefing           bool            // the person asked to be caught up
	briefed            int64           // when they last were, by its place in the record
	heard              map[string]bool // comments on pull requests already in the record
	spend              []spent
	running            map[string]*spent // runs that haven't ended, with what they are known to have cost
	ran                map[string]ran    // every run there has been
	asked              map[string]int    // second opinions each member has had since their work last moved
	lifted             map[string]lift   // daily caps the person raised for a day, by scope
	warned             map[string]bool   // limits they were told are close
	vmGoal             string            // the goal the room's VM was last made clean for
	held               bool              // the person has the room's browser
	ahead              map[string]bool   // goals whose pull request the person approved in advance
}

type ran struct {
	who, task string
	kind      pb.RunKind
}

type member struct {
	id   string
	cfg  *pb.MemberConfig
	stat pb.MemberState
	left bool
	of   string // whose helper it is, if it is one
}

type goal struct {
	id, title string
	budget    int64
	state     pb.GoalState
}

type task struct {
	id, goal, title, owner string
	reason, detail         string // of its last move
	state                  pb.TaskState
	passed                 bool // it is done because a Reviewer said so
	contract               *pb.Contract
	deps                   []string
	files                  []string // ones allowed since it was planned
	sent                   int      // times a review or its pull request's checks sent it back
	pr                     pull
	model                  string      // another than its owner's, if the person moved it onto one
	back                   hands.Point // the step its next run goes back to, if the person chose one
	planned                time.Time   // when its contract was last set
	planner                string      // who set it
}

// pull is a task's pull request, once there is one.
type pull struct {
	*pb.PullRequest // as last approved, with its url
	since           time.Time
	open, merged    bool // on GitHub
	retries         int  // times its checks were started again at this commit
	retried         time.Time
	settled         bool   // this commit's checks have been dealt with
	ready           bool   // they all passed, and nothing has gone wrong since
	log             string // why they failed
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// branch is where a task's commits live, in the VM and in orchyd's copy.
func (t *task) branch() string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(t.title), "-"), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	return "orchy/" + strings.Trim(strings.ToLower(t.id)+"-"+slug, "-")
}

// start is the branch a task begins from: the last task it depends on whose
// work isn't in the base branch yet, or the base branch.
func (s *state) start(t *task) string {
	for i := len(t.deps) - 1; i >= 0; i-- {
		if d := s.task(t.deps[i]); d != nil && d.state == pb.TaskState_TASK_STATE_DONE && !d.pr.merged {
			return d.branch()
		}
	}
	return s.branch
}

// ready are the tasks an Engineer can work on now: ones already begun, then the
// rest whose dependencies are done, in order. Each is one of the active goal's,
// or one whose open pull request needs fixing, whatever became of its goal.
func (s *state) ready(owner string) (out []*task) {
	for _, want := range []pb.TaskState{pb.TaskState_TASK_STATE_DOING, pb.TaskState_TASK_STATE_TODO} {
	next:
		for _, t := range s.tasks {
			if t.owner != owner || t.state != want || (t.goal != s.goalNow() && !t.pr.open) || len(t.contract.GetCriteria()) == 0 {
				continue
			}
			for _, id := range t.deps {
				if d := s.task(id); d != nil && d.state != pb.TaskState_TASK_STATE_DONE && d.state != pb.TaskState_TASK_STATE_DROPPED {
					continue next
				}
			}
			out = append(out, t)
		}
	}
	return out
}

// apart reports whether two tasks can be worked on at once: both say which
// files they change, and neither touches the other's.
func (t *task) apart(o *task) bool {
	mine, theirs := append(slices.Clone(t.contract.GetFiles()), t.files...), append(slices.Clone(o.contract.GetFiles()), o.files...)
	if len(t.contract.GetFiles()) == 0 || len(o.contract.GetFiles()) == 0 {
		return false
	}
	under := func(a, b string) bool {
		a, b = strings.TrimPrefix(a, "./"), strings.TrimSuffix(strings.TrimPrefix(b, "./"), "/")
		return a == b || strings.HasPrefix(a, b+"/")
	}
	for _, a := range mine {
		for _, b := range theirs {
			if under(a, b) || under(b, a) {
				return false
			}
		}
	}
	return true
}

func (s *state) withRole(role pb.Role) (out []*member) {
	for _, id := range s.order {
		if m := s.members[id]; !m.left && m.of == "" && m.cfg.GetRole() == role {
			out = append(out, m)
		}
	}
	return out
}

// goalNow is the active goal's id, or "".
func (s *state) goalNow() string {
	if s.goal != nil && s.goal.state == pb.GoalState_GOAL_STATE_ACTIVE {
		return s.goal.id
	}
	return ""
}

var taskID = regexp.MustCompile(`\bT-\d+\b`)

// goalFor is the goal an agent works for when it wakes for these reasons: the
// active one, unless all of them are about tasks of one that came before, such
// as a comment on its pull request.
func (s *state) goalFor(why []string) string {
	now, before := s.goalNow(), ""
	for _, w := range why {
		t := s.task(taskID.FindString(w))
		if now != "" && (t == nil || t.goal == now) {
			return now
		}
		if t != nil && before == "" {
			before = t.goal
		}
	}
	if before != "" {
		return before
	}
	return now
}

// goalSpent is what a goal has cost: the work on its tasks, and everything
// else the crew did for it, such as planning and reviews.
func (s *state) goalSpent(goal string) (micros int64) {
	for _, x := range s.spend {
		if x.goal == goal {
			micros += x.micros
		}
	}
	return micros
}

// notice is something found on the way that isn't part of the work.
type notice struct {
	id, what, where, task string
}

type approval struct {
	id, by, summary string
	gate            pb.Gate
	options         []string
	recommended     int32
	open            bool
	at              time.Time
	reminded        bool
	task            string
	pr              *pb.PullRequest // what it asks to open or merge, if it does
	press           *pb.Press       // what it asks to press in the browser, if it does
	setup           []string        // what it asks to add to the room's setup, if anything
	done            bool            // orchyd carried out the answer, or tried to
	failed          string          // why it couldn't
	ahead           bool            // the person had approved it already
}

// asking reports whether something a member asked still waits on the person.
func (s *state) asking(id string) bool {
	return slices.ContainsFunc(s.approvals, func(a *approval) bool { return a.open && a.by == id })
}

type consult struct{ id, from, to, question string }

// sent is a file the person sent, and the message it came with.
type sent struct {
	*pb.Attachment
	seq  int64
	with string
}

type line struct {
	seq  int64
	at   time.Time
	who  string
	text string
	said bool // a message, rather than something that happened
	id   string
	in   string // its thread: the id of what started it, its own if nothing answers yet
	re   string // the part of text that says what it answers
}

type spent struct {
	who    string
	task   string
	goal   string
	tokens int64 // without what was read from the cache
	at     time.Time
	began  time.Time
	long   time.Duration // as far as is known
	micros int64
}

func fold(evs []*pb.Event) *state {
	s := &state{members: map[string]*member{}, consults: map[string]*consult{}, notes: map[string][]string{}, running: map[string]*spent{}, ran: map[string]ran{}, asked: map[string]int{}, goals: map[string]*goal{}, heard: map[string]bool{}, lifted: map[string]lift{}, warned: map[string]bool{}, ahead: map[string]bool{}, settings: &pb.RoomSettings{}}
	for _, ev := range evs {
		s.apply(ev)
	}
	return s
}

// clone is a copy to apply more events to, which leaves s as it is. What apply
// changes in place is copied. What it only adds to the end of is shared, since
// s never looks past its own end; so only the latest state may be cloned, once.
func (s *state) clone() *state {
	n := *s
	n.members, n.goals, n.running = cloneEach(s.members), cloneEach(s.goals), cloneEach(s.running)
	if s.goal != nil {
		n.goal = n.goals[s.goal.id]
	}
	n.tasks, n.repeats, n.approvals = cloneAll(s.tasks), cloneAll(s.repeats), cloneAll(s.approvals)
	n.queue, n.notices, n.promoted = cloneAll(s.queue), slices.Clone(s.notices), slices.Clone(s.promoted)
	n.consults, n.notes, n.heard, n.ran = maps.Clone(s.consults), maps.Clone(s.notes), maps.Clone(s.heard), maps.Clone(s.ran)
	n.asked, n.lifted, n.warned, n.ahead = maps.Clone(s.asked), maps.Clone(s.lifted), maps.Clone(s.warned), maps.Clone(s.ahead)
	return &n
}

// cloneAll copies a list and what is in it.
func cloneAll[S ~[]*T, T any](all S) S {
	all = slices.Clone(all)
	for i, x := range all {
		one := *x
		all[i] = &one
	}
	return all
}

// cloneEach is the same for a map.
func cloneEach[T any](all map[string]*T) map[string]*T {
	all = maps.Clone(all)
	for k, x := range all {
		one := *x
		all[k] = &one
	}
	return all
}

func (s *state) nameOf(id string) string {
	switch m := s.members[id]; {
	case id == person:
		return named("the person")
	case m != nil:
		return m.cfg.GetName()
	}
	return id
}

// find resolves a name, role or id, with or without its @, to an active agent.
func (s *state) find(who string) *member {
	who = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(who), "@"))
	for _, id := range s.order {
		m := s.members[id]
		if !m.left && m.of == "" && m.cfg.GetRole() != pb.Role_ROLE_PERSON && (who == id || who == strings.ToLower(m.cfg.GetName())) {
			return m
		}
	}
	for _, id := range s.order {
		m := s.members[id]
		role := strings.ToLower(strings.TrimPrefix(m.cfg.GetRole().String(), "ROLE_"))
		if !m.left && m.of == "" && m.cfg.GetRole() != pb.Role_ROLE_PERSON && strings.NewReplacer("-", "_", " ", "_").Replace(who) == role {
			return m
		}
	}
	return nil
}

// root is who a helper works for, or the member itself.
func (s *state) root(id string) string {
	if m := s.members[id]; m != nil && m.of != "" {
		return m.of
	}
	return id
}

func (s *state) director() *member { return s.find("director") }

// lead is the Tech Lead, if the room has one.
func (s *state) lead() *member { return s.find("tech lead") }

// cleanFor reports whether a task needs a clean machine first: each goal starts
// on one. Not while the last goal is only set aside, whose work is still there
// and which wants it back.
func (s *state) cleanFor(t *task) bool {
	last := s.goals[s.vmGoal]
	over := last == nil || last.state == pb.GoalState_GOAL_STATE_FINISHED || last.state == pb.GoalState_GOAL_STATE_DROPPED
	return t.goal != s.vmGoal && over
}

// leadPlanned reports whether a task's contract is the Tech Lead's, or waits for
// them. They read the code first, so the files it lists are all it may change.
func (s *state) leadPlanned(t *task) bool {
	l := s.lead()
	return l != nil && (len(t.contract.GetCriteria()) == 0 || s.root(t.planner) == l.id)
}

// plannerOf is who answers for what a task has to deliver: whoever planned it.
func (s *state) plannerOf(t *task) *member {
	if d := s.director(); d != nil && t != nil && !s.leadPlanned(t) {
		return d
	}
	return s.planner()
}

// planner is who unblocks tasks, and plans the ones the Director leaves to them.
func (s *state) planner() *member {
	if l := s.lead(); l != nil {
		return l
	}
	return s.director()
}

// noticed finds what was noticed, on the list or promoted from it.
func (s *state) noticed(id string) *notice {
	for _, n := range slices.Concat(s.notices, s.promoted) {
		if strings.EqualFold(n.id, id) {
			return n
		}
	}
	return nil
}

// settle takes an item off the Noticed list.
func (s *state) settle(id string) {
	s.notices = slices.DeleteFunc(s.notices, func(n *notice) bool { return strings.EqualFold(n.id, id) })
}

// waitingGoal is the goal set aside most recently, if any is.
func (s *state) waitingGoal() (g *goal) {
	aside := func(x *goal) bool {
		return x != nil && x != s.goal && (x.state == pb.GoalState_GOAL_STATE_PAUSED || x.state == pb.GoalState_GOAL_STATE_ACTIVE)
	}
	for _, t := range s.tasks {
		if x := s.goals[t.goal]; aside(x) {
			g = x
		}
	}
	for _, x := range s.goals { // one with no task yet
		if g == nil && aside(x) {
			g = x
		}
	}
	return g
}

// unplanned are the changed files a task's contract doesn't allow for. One
// that names no files allows any.
func (t *task) unplanned(changed []string) (out []string) {
	planned := append(slices.Clone(t.contract.GetFiles()), t.files...)
	if len(t.contract.GetFiles()) == 0 {
		return nil
	}
	for _, f := range changed {
		if !slices.ContainsFunc(planned, func(p string) bool {
			p = strings.TrimSuffix(strings.TrimPrefix(p, "./"), "/")
			return f == p || strings.HasPrefix(f, p+"/")
		}) {
			out = append(out, f)
		}
	}
	return out
}

func (s *state) task(id string) *task {
	for _, t := range s.tasks {
		if strings.EqualFold(t.id, id) {
			return t
		}
	}
	return nil
}

// spentSince adds up what one agent and its helpers spent, or everyone with
// who "".
func (s *state) spentSince(t time.Time, who string) (micros int64) {
	for _, x := range s.spend {
		if !x.at.Before(t) && (who == "" || who == s.root(x.who)) {
			micros += x.micros
		}
	}
	return micros
}

func (s *state) apply(ev *pb.Event) {
	s.seq = max(s.seq, ev.Seq) // the loop applies some before they come back
	at := ev.At.AsTime().Local()
	say := func(said bool, format string, args ...any) {
		s.talk = append(s.talk, line{ev.Seq, at, ev.ActorId, s.nameOf(ev.ActorId) + fmt.Sprintf(named(format), args...), said, ev.Id, cmp.Or(ev.ThreadId, ev.Id), ""})
	}
	s.applyRepeat(ev)
	switch b := ev.Body.(type) {
	case *pb.Event_RoomCreated:
		x := b.RoomCreated
		s.name, s.repo, s.branch = x.Name, x.GetRepo().GetUrl(), x.GetRepo().GetBaseBranch()
		s.isolation = x.Isolation
		if x.Settings != nil {
			s.settings = x.Settings
		}
	case *pb.Event_RepoMoved:
		s.repo, s.branch = b.RepoMoved.Url, cmp.Or(b.RepoMoved.BaseBranch, s.branch)
	case *pb.Event_RoomSettingsChanged:
		if was := s.settings.GetSetup(); !slices.Equal(was, b.RoomSettingsChanged.GetSettings().GetSetup()) {
			s.vmGoal = "" // the next task to start gets VMs that have it
		}
		for _, a := range s.approvals { // what an answer adds is added once: they may take it off again
			if !a.open && (len(a.setup) > 0 || askedFor(a.id) != nil) {
				a.done = true
			}
		}
		s.settings = b.RoomSettingsChanged.GetSettings()
	case *pb.Event_RoomPrioritySet:
		s.priority = b.RoomPrioritySet.Priority
	case *pb.Event_RoomPaused:
		s.paused = true
	case *pb.Event_RoomResumed:
		s.paused = false
	case *pb.Event_MemberJoined:
		x := b.MemberJoined
		if s.members[x.MemberId] == nil {
			s.order = append(s.order, x.MemberId)
		}
		s.members[x.MemberId] = &member{id: x.MemberId, cfg: x.Config, stat: pb.MemberState_MEMBER_STATE_IDLE}
	case *pb.Event_SubagentStarted:
		x := b.SubagentStarted
		if lead := s.members[x.ParentId]; lead != nil {
			if s.members[x.SubagentId] == nil {
				s.order = append(s.order, x.SubagentId)
			}
			cfg := proto.CloneOf(x.Config)
			cfg.Role = lead.cfg.GetRole() // it does its lead's work, with its tools
			s.members[x.SubagentId] = &member{id: x.SubagentId, cfg: cfg, stat: pb.MemberState_MEMBER_STATE_IDLE, of: x.ParentId}
		}
	case *pb.Event_SubagentFinished:
		if m := s.members[b.SubagentFinished.SubagentId]; m != nil {
			m.left = true
		}
	case *pb.Event_MemberUpdated:
		if m := s.members[b.MemberUpdated.MemberId]; m != nil {
			m.cfg = b.MemberUpdated.Config
		}
	case *pb.Event_MemberLeft:
		if m := s.members[b.MemberLeft.MemberId]; m != nil {
			say(false, " removed %s from the crew", m.cfg.GetName())
			m.left = true
		}
	case *pb.Event_MemberStateChanged:
		if m := s.members[b.MemberStateChanged.MemberId]; m != nil {
			m.stat = b.MemberStateChanged.State
		}
	case *pb.Event_QueueItemAdded:
		s.queue.Apply(ev)
		say(false, " added to the Queue: %s", b.QueueItemAdded.Text)
	case *pb.Event_QueueReordered:
		s.queue.Apply(ev)
		say(false, " put the Queue in another order")
	case *pb.Event_RepeatSet:
		r := repeat{RepeatSet: b.RepeatSet}
		on := ""
		if r.Off {
			on = " It is off for now."
		}
		say(false, " has this repeat %s, for up to %s each time: %s.%s", r.when(), dollars(r.Budget.GetMicros()), r.Text, on)
	case *pb.Event_QueueItemEdited:
		s.queue.Apply(ev)
		say(false, " changed [%s] on the Queue to: %s", b.QueueItemEdited.ItemId, b.QueueItemEdited.Text)
	case *pb.Event_QueueItemHeld:
		s.queue.Apply(ev)
		say(false, " had [%s] on the Queue wait for %q in the room %s", b.QueueItemHeld.ItemId, b.QueueItemHeld.GoalTitle, b.QueueItemHeld.RoomName)
	case *pb.Event_QueueItemReleased:
		s.queue.Apply(ev)
		say(false, " let [%s] on the Queue go ahead: %s", b.QueueItemReleased.ItemId, b.QueueItemReleased.Reason)
	case *pb.Event_QueueItemCancelled:
		if q := s.queue.Find(b.QueueItemCancelled.ItemId); q != nil {
			say(false, " took off the Queue: %s", q.Text)
		}
		s.queue.Apply(ev)
	case *pb.Event_QueueItemMarkedUrgent:
		s.queue.Apply(ev)
		if q := s.queue.Find(b.QueueItemMarkedUrgent.ItemId); q != nil {
			say(false, " marked as urgent: %s", q.Text)
		}
	case *pb.Event_GoalStarted:
		x := b.GoalStarted
		s.queue.Apply(ev)
		s.goal = &goal{x.GoalId, x.Title, x.GetBudget().GetMicros(), pb.GoalState_GOAL_STATE_ACTIVE}
		s.goals[x.GoalId] = s.goal
		say(false, " started the goal: %s", x.Title)
	case *pb.Event_GoalStateChanged:
		x := b.GoalStateChanged
		if g := s.goals[x.GoalId]; g != nil {
			g.state = x.State
			if x.State == pb.GoalState_GOAL_STATE_ACTIVE {
				s.goal = g // taken up again
			}
			say(false, " marked the goal %s: %s", short(x.State.String()), x.Reason)
		}
	case *pb.Event_GoalBudgetChanged:
		if g := s.goals[b.GoalBudgetChanged.GoalId]; g != nil {
			g.budget = b.GoalBudgetChanged.GetBudget().GetMicros()
			say(false, " raised the goal's budget to %s", dollars(g.budget))
		}
	case *pb.Event_VmReset:
		if t := s.task(ev.TaskId); t != nil {
			s.vmGoal = t.goal
		}
	case *pb.Event_TaskCreated:
		x := b.TaskCreated
		s.tasks = append(s.tasks, &task{id: x.TaskId, goal: x.GoalId, title: x.Title, owner: x.OwnerId, state: pb.TaskState_TASK_STATE_TODO, contract: x.Contract, deps: x.DependsOn, planned: at, planner: ev.ActorId})
		say(false, " created %s for %s: %s", x.TaskId, s.nameOf(x.OwnerId), x.Title)
	case *pb.Event_TaskAssigned:
		if t := s.task(b.TaskAssigned.TaskId); t != nil {
			t.owner = b.TaskAssigned.OwnerId
			say(false, " assigned %s to %s", t.id, s.nameOf(t.owner))
		}
	case *pb.Event_TaskContractSet:
		if t := s.task(b.TaskContractSet.TaskId); t != nil {
			again := ""
			if len(t.contract.GetCriteria()) > 0 {
				again = " again"
			}
			t.contract, t.planned, t.planner = b.TaskContractSet.Contract, at, ev.ActorId
			say(false, " planned %s%s", t.id, again)
		}
	case *pb.Event_TaskEstimateChanged:
		if t := s.task(b.TaskEstimateChanged.TaskId); t != nil {
			t.contract = reestimated(t.contract, b.TaskEstimateChanged.Estimate)
			say(false, " gave %s %s in all", t.id, plural(int(b.TaskEstimateChanged.Estimate.GetMinutes()), "minute"))
		}
	case *pb.Event_TaskStateChanged:
		if t := s.task(b.TaskStateChanged.TaskId); t != nil {
			if (t.state == pb.TaskState_TASK_STATE_REVIEW || (t.state == pb.TaskState_TASK_STATE_DONE && t.pr.settled)) && b.TaskStateChanged.State == pb.TaskState_TASK_STATE_TODO {
				t.sent++
			}
			m := s.members[ev.ActorId]
			t.passed = t.state == pb.TaskState_TASK_STATE_REVIEW && b.TaskStateChanged.State == pb.TaskState_TASK_STATE_DONE && m != nil && m.cfg.GetRole() == pb.Role_ROLE_REVIEWER
			clear(s.asked)
			t.state, t.reason, t.detail = b.TaskStateChanged.State, b.TaskStateChanged.Reason, b.TaskStateChanged.Detail
			say(false, " moved %s to %s: %s", t.id, short(t.state.String()), withDetail(b.TaskStateChanged))
		}
	case *pb.Event_MessagePosted:
		if b.MessagePosted.Kind == pb.MessageKind_MESSAGE_KIND_DIGEST {
			if ev.ActorId != daemon {
				s.digested = at
			}
			if s.briefing {
				s.briefed, s.briefing = ev.Seq, false
			}
			if ev.ActorId == daemon {
				break // that nothing is new isn't news
			}
		}
		kind := ""
		if k := b.MessagePosted.Kind; ev.ActorId == person && k != pb.MessageKind_MESSAGE_KIND_CHAT {
			kind = " (" + short(k.String()) + ")"
		}
		re := ""
		if to := s.line(b.MessagePosted.ReplyTo); to != nil {
			re = fmt.Sprintf(" (answering “%s”)", clip(to.words(), 100))
		}
		say(true, "%s%s: %s", kind, re, withFiles(b.MessagePosted))
		s.talk[len(s.talk)-1].re = re
		for _, f := range b.MessagePosted.Attachments {
			s.files = append(s.files, sent{f, ev.Seq, b.MessagePosted.Text})
		}
	case *pb.Event_BriefRequested:
		s.briefing = true
	case *pb.Event_StatusPosted:
		x := b.StatusPosted
		track := "on track"
		if !x.OnTrack {
			track = "behind: " + x.BehindWhy
		}
		say(false, " reported on %s: done %s; doing %s; next %s; %s", ev.TaskId, x.Done, x.Doing, x.Next, track)
	case *pb.Event_ConsultOpened:
		x := b.ConsultOpened
		s.asked[ev.ActorId]++
		s.consults[x.ConsultId] = &consult{x.ConsultId, ev.ActorId, x.PeerId, x.Question}
		say(true, " asked %s (consult %s): %s Evidence: %s", s.nameOf(x.PeerId), x.ConsultId, x.Question, x.Evidence)
	case *pb.Event_ConsultReplied:
		x := b.ConsultReplied
		say(true, " answered consult %s (confidence %s): %s", x.ConsultId, x.Confidence, x.Diagnosis)
	case *pb.Event_FixRecorded:
		x := b.FixRecorded
		say(false, " fixed: %s; fix: %s; check: %s", x.Cause, x.Fix, x.Check)
	case *pb.Event_NoticeAdded:
		x := b.NoticeAdded
		s.notices = append(s.notices, &notice{x.NoticeId, x.What, x.Where, ev.TaskId})
		say(false, " noticed: %s (%s)", x.What, x.Where)
	case *pb.Event_NoticePromoted:
		if n := s.noticed(b.NoticePromoted.NoticeId); n != nil && !slices.Contains(s.promoted, n) {
			s.promoted = append(s.promoted, n)
		}
		s.settle(b.NoticePromoted.NoticeId)
	case *pb.Event_NoticeDismissed:
		s.settle(b.NoticeDismissed.NoticeId)
	case *pb.Event_EscalationRaised:
		x := b.EscalationRaised.GetBrief()
		say(true, " escalated to %s: %s\n  Cause: %s\n  Tried: %s\n  Options: %s\n  Recommends: %s", s.nameOf(b.EscalationRaised.ToId), x.GetFailed(), x.GetRootCause(),
			strings.Join(x.GetTried(), "; "), strings.Join(x.GetOptions(), "; "), x.GetRecommendation())
	case *pb.Event_TaskFileApproved:
		if t := s.task(b.TaskFileApproved.TaskId); t != nil {
			t.files = append(t.files, b.TaskFileApproved.Path)
			say(false, " allowed %s to change %s: %s", t.id, b.TaskFileApproved.Path, b.TaskFileApproved.Reason)
		}
	case *pb.Event_DecisionMade:
		d := fmt.Sprintf("%s (why: %s)", b.DecisionMade.What, b.DecisionMade.Why)
		s.decisions = append(s.decisions, d)
		say(false, " decided: %s", d)
	case *pb.Event_ApprovalRequested:
		x := b.ApprovalRequested
		s.approvals = append(s.approvals, &approval{id: x.ApprovalId, by: ev.ActorId, gate: x.Gate, summary: x.Summary, options: x.Options, recommended: x.RecommendedOption,
			open: true, at: at, task: ev.TaskId, pr: x.PullRequest, press: x.Press, setup: x.Setup, ahead: x.InAdvance})
		say(false, " asked the person to decide: %s", x.Summary)
	case *pb.Event_ApprovalAnswered:
		x := b.ApprovalAnswered
		for _, a := range s.approvals {
			if a.id == x.ApprovalId {
				a.open = a.open && x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY
				if !a.open && strings.HasPrefix(a.id, handOver) {
					s.held = false
				}
				if x.InAdvance {
					say(false, " takes this as approved, as the person had said yes in advance: %s", a.summary)
				} else {
					say(false, " %s: %s", answerText(a, x), a.summary)
				}
			}
		}
	case *pb.Event_PullRequestsApproved:
		if x := b.PullRequestsApproved; ev.ActorId == person {
			s.ahead[x.GoalId] = !x.Off
			if g := s.goals[x.GoalId]; g != nil && !x.Off {
				say(false, " approved the pull request for “%s” in advance, if review and its checks pass", g.title)
			} else if g != nil {
				say(false, " wants to approve the pull request for “%s” themself", g.title)
			}
		}
	case *pb.Event_ApprovalReminded:
		for _, a := range s.approvals {
			a.reminded = a.reminded || a.id == b.ApprovalReminded.ApprovalId
		}
	case *pb.Event_DailyCapLifted:
		x, day := b.DailyCapLifted, today0(at)
		if was := s.lifted[x.Scope]; !was.day.Equal(day) || x.Limit.GetMicros() > was.micros {
			s.lifted[x.Scope] = lift{day, x.Limit.GetMicros()}
		}
	case *pb.Event_CapNear:
		s.warned[b.CapNear.Key] = true
	case *pb.Event_GateExecuted:
		x := b.GateExecuted
		for _, a := range s.approvals {
			if a.id == x.ApprovalId {
				a.done = true
				if x.Failed {
					a.failed = x.Result
				}
				if t := s.task(a.task); t != nil && a.pr != nil && a.gate != pb.Gate_GATE_MERGE && !x.Failed {
					pr := proto.CloneOf(a.pr)
					pr.Url = x.Url
					t.pr = pull{PullRequest: pr, open: true, since: at}
				}
			}
		}
		say(false, " %s %s", x.Result, x.Url)
	case *pb.Event_PullRequestChanged:
		x := b.PullRequestChanged
		if t := s.task(ev.TaskId); t != nil && t.pr.GetUrl() == x.Url {
			switch x.State {
			case pb.PullRequestState_PULL_REQUEST_STATE_RETRYING:
				t.pr.retries, t.pr.retried = t.pr.retries+1, at
			case pb.PullRequestState_PULL_REQUEST_STATE_FAILED, pb.PullRequestState_PULL_REQUEST_STATE_PASSED:
				t.pr.settled, t.pr.log = true, x.Log
				t.pr.ready = x.State == pb.PullRequestState_PULL_REQUEST_STATE_PASSED
			case pb.PullRequestState_PULL_REQUEST_STATE_MERGED, pb.PullRequestState_PULL_REQUEST_STATE_CLOSED:
				t.pr.open, t.pr.merged = false, x.State == pb.PullRequestState_PULL_REQUEST_STATE_MERGED
			}
		}
		say(false, " %s %s", x.Text, x.Url)
	case *pb.Event_PullRequestCommented:
		x := b.PullRequestCommented
		s.heard[x.CommentId] = true
		say(false, " passed on a comment %s made on the pull request for %s: %s", x.Author, ev.TaskId, x.Text)
	case *pb.Event_RunForked:
		x := b.RunForked
		if t := s.task(s.ran[ev.RunId].task); t != nil && s.ran[ev.RunId].kind == pb.RunKind_RUN_KIND_CODING {
			t.model, t.back = x.Model, hands.Point{}
			at := ""
			if x.FromStep > 0 {
				t.back, at = hands.Point{Run: ev.RunId, Step: x.FromStep}, fmt.Sprintf(" from step %d", x.FromStep)
			}
			say(false, " had %s carry on%s with %s", t.id, at, x.Model)
		}
	case *pb.Event_BrowserHandover:
		s.held = true
		if ev.ActorId == person {
			say(false, " took the room's browser over")
		}
	case *pb.Event_BrowserHandback:
		s.held = false
		say(false, " handed the room's browser back")
	case *pb.Event_SummaryWritten:
		s.summary, s.summed = b.SummaryWritten.Text, b.SummaryWritten.CoversToSeq
	case *pb.Event_NoteWritten:
		s.notes[b.NoteWritten.MemberId] = append(s.notes[b.NoteWritten.MemberId], b.NoteWritten.Text)
	case *pb.Event_RunStarted:
		s.ran[ev.RunId] = ran{b.RunStarted.MemberId, ev.TaskId, b.RunStarted.Kind}
		if t := s.task(ev.TaskId); t != nil && b.RunStarted.Kind == pb.RunKind_RUN_KIND_CODING {
			t.back = hands.Point{} // gone back to
		}
		r := &spent{began: at, who: b.RunStarted.MemberId, task: ev.TaskId, goal: b.RunStarted.GoalId}
		if t := s.task(ev.TaskId); t != nil {
			r.goal = t.goal
		} else if r.goal == "" {
			r.goal = s.goalNow()
		}
		s.running[ev.RunId] = r
	case *pb.Event_RunFinished:
		s.ended(ev.RunId, ev.ActorId, ev.TaskId, at, b.RunFinished.Cost, b.RunFinished.Tokens)
	case *pb.Event_RunCostRecorded:
		if r := s.running[ev.RunId]; r != nil {
			r.micros, r.tokens, r.long = b.RunCostRecorded.GetCost().GetMicros(), uncached(b.RunCostRecorded.Tokens), at.Sub(r.began)
		}
	case *pb.Event_RunInterrupted:
		// Cut off by orchyd stopping: what is known of its cost is all there
		// will be. One the person stops still finishes.
		if r := s.running[ev.RunId]; r != nil && ev.ActorId == daemon {
			r.at = at
			s.spend = append(s.spend, *r)
			delete(s.running, ev.RunId)
		}
	}
}

// ended settles what a run cost.
func (s *state) ended(run, who, taskID string, at time.Time, cost *pb.Money, tokens *pb.TokenUsage) {
	x := spent{who: who, task: taskID}
	if r := s.running[run]; r != nil {
		x.goal, x.long = r.goal, at.Sub(r.began)
	}
	if t := s.task(taskID); t != nil {
		x.goal = t.goal
	} else if x.goal == "" {
		x.goal = s.goalNow() // the run that started it
	}
	x.at, x.micros, x.tokens = at, cost.GetMicros(), uncached(tokens)
	s.spend = append(s.spend, x)
	delete(s.running, run)
}

func uncached(t *pb.TokenUsage) int64 { return t.GetInput() + t.GetOutput() + t.GetCacheWrite() }

// startUp is what an agent's instructions and tools take before it has done
// anything. No estimate counts it, and a small task's was used up by it alone.
const startUp = 15_000

// taskBudget is how many tokens a task may use before it has to be planned
// again, and how many it has used since it last was.
func (s *state) taskBudget(t *task) (limit, used int64) {
	for _, x := range s.spend {
		if x.task == t.id && !x.at.Before(t.planned) {
			used += x.tokens
		}
	}
	if limit = int64(s.settings.GetTaskBudgetFactor() * float64(t.contract.GetEstimate().GetTokens())); limit > 0 {
		limit += startUp
	}
	return limit, used
}

// took is what the latest finished tasks were planned to take, and took.
func (s *state) took() (out []string) {
	for _, t := range s.tasks {
		var tokens int64
		var long time.Duration
		for _, x := range s.spend {
			if x.task == t.id {
				tokens += x.tokens
				long += x.long
			}
		}
		if e := t.contract.GetEstimate(); t.state == pb.TaskState_TASK_STATE_DONE && long > 0 && e.GetMinutes() > 0 {
			out = append(out, fmt.Sprintf("- %s, %s: planned %d min and %d tokens, took %d min and %d tokens", t.id, t.title, e.Minutes, e.Tokens, max(1, int(long.Round(time.Minute).Minutes())), tokens))
		}
	}
	return out[max(0, len(out)-8):]
}

// withDetail is why a task moved, as the crew needs it.
func withDetail(x *pb.TaskStateChanged) string {
	if x.Detail == "" {
		return x.Reason
	}
	return x.Reason + "\n  Details: " + x.Detail
}

func answerText(a *approval, x *pb.ApprovalAnswered) string {
	out := map[pb.ApprovalAnswer]string{
		pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE:       "approved",
		pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD:          "put on hold",
		pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY:       "asked why about (it still waits on them)",
		pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION: "chose",
	}[x.Answer]
	if out == "" {
		out = "answered"
	}
	// Approving means the recommended option, whatever else the client sent.
	pick := int32(-1)
	switch x.Answer {
	case pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE:
		pick = a.recommended
	case pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION:
		pick = x.ChosenOption
	}
	if pick >= 0 && int(pick) < len(a.options) {
		out += fmt.Sprintf(" %q for", a.options[pick])
	}
	if x.Note != "" {
		out += fmt.Sprintf(" (note: %s)", x.Note)
	}
	return out
}

// short turns an enum's name, such as TASK_STATE_DOING, into its last word.
func short(enum string) string {
	for _, p := range []string{"TASK_STATE_", "GOAL_STATE_", "MESSAGE_KIND_", "ROLE_", "EFFORT_"} {
		enum = strings.TrimPrefix(enum, p)
	}
	return strings.ToLower(enum)
}
