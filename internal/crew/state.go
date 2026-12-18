package crew

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

const (
	person = "you"    // the person's member id
	daemon = "orchyd" // who orchyd's own messages are from
)

// state is the room as an agent needs to see it, folded from its events.
type state struct {
	name, repo, branch string
	isolation          pb.Isolation
	settings           *pb.RoomSettings
	paused             bool
	members            map[string]*member
	order              []string
	goal               *goal // the latest
	goals              map[string]*goal
	tasks              []*task
	queue              []*queueItem
	decisions          []string
	notices            []*notice
	approvals          []*approval
	consults           map[string]*consult
	notes              map[string][]string
	talk               []line // what people and agents said and did, oldest first
	summary            string // of the talk up to summed
	summed             int64
	digested           time.Time       // when the last digest was posted
	heard              map[string]bool // comments on pull requests already in the record
	spend              []spent
	running            map[string]*spent // runs that haven't ended, with what they are known to have cost
	asked              map[string]int    // second opinions each member has had since their work last moved
	vmGoal             string            // the goal the room's VM was last made clean for
}

type member struct {
	id   string
	cfg  *pb.MemberConfig
	stat pb.MemberState
	left bool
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
	contract               *pb.Contract
	deps                   []string
	files                  []string // ones allowed since it was planned
	sent                   int      // times a review or its pull request's checks sent it back
	pr                     pull
	planned                time.Time // when its contract was last set
}

// pull is a task's pull request, once there is one.
type pull struct {
	*pb.PullRequest // as last approved, with its url
	since           time.Time
	open, merged    bool // on GitHub
	retries         int  // times its checks were started again at this commit
	retried         time.Time
	settled         bool   // this commit's checks have been dealt with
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

// ready is the next task an Engineer can work on: one already begun, else the
// first whose dependencies are done. It is one of the active goal's, or one
// whose open pull request needs fixing, whatever became of its goal.
func (s *state) ready(owner string) *task {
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
			return t
		}
	}
	return nil
}

func (s *state) withRole(role pb.Role) (out []*member) {
	for _, id := range s.order {
		if m := s.members[id]; !m.left && m.cfg.GetRole() == role {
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

// goalSpent is what a goal has cost: the work on its tasks, and everything
// else the crew did while it was active, such as planning and reviews.
func (s *state) goalSpent(goal string) (micros int64) {
	for _, x := range s.spend {
		if x.goal == goal {
			micros += x.micros
		}
	}
	return micros
}

type queueItem struct {
	id, text string
	minutes  int32
	micros   int64
	urgent   bool
}

// notice is something found on the way that isn't part of the work.
type notice struct {
	id, what, where, task string
}

type approval struct {
	id, by, summary string
	options         []string
	recommended     int32
	open            bool
	at              time.Time
	reminded        bool
	task            string
	pr              *pb.PullRequest // what it asks to open, if it does
	done            bool            // orchyd carried out the answer, or tried to
}

type consult struct{ id, from, to, question string }

type line struct {
	seq  int64
	at   time.Time
	text string
	said bool // a message, rather than something that happened
}

type spent struct {
	who    string
	task   string
	goal   string
	tokens int64 // without what was read from the cache
	at     time.Time
	micros int64
}

func fold(evs []*pb.Event) *state {
	s := &state{members: map[string]*member{}, consults: map[string]*consult{}, notes: map[string][]string{}, running: map[string]*spent{}, asked: map[string]int{}, goals: map[string]*goal{}, heard: map[string]bool{}, settings: &pb.RoomSettings{}}
	for _, ev := range evs {
		s.apply(ev)
	}
	return s
}

func (s *state) nameOf(id string) string {
	switch m := s.members[id]; {
	case id == person:
		return "the person"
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
		if !m.left && m.cfg.GetRole() != pb.Role_ROLE_PERSON && (who == id || who == strings.ToLower(m.cfg.GetName())) {
			return m
		}
	}
	for _, id := range s.order {
		m := s.members[id]
		role := strings.ToLower(strings.TrimPrefix(m.cfg.GetRole().String(), "ROLE_"))
		if !m.left && m.cfg.GetRole() != pb.Role_ROLE_PERSON && strings.NewReplacer("-", "_", " ", "_").Replace(who) == role {
			return m
		}
	}
	return nil
}

func (s *state) director() *member { return s.find("director") }

// lead is the Tech Lead, if the room has one.
func (s *state) lead() *member { return s.find("tech lead") }

// planner is who writes contracts and unblocks tasks.
func (s *state) planner() *member {
	if l := s.lead(); l != nil {
		return l
	}
	return s.director()
}

func (s *state) queued(id string) *queueItem {
	for _, q := range s.queue {
		if strings.EqualFold(q.id, id) {
			return q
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

// spentSince adds up what one agent spent, or everyone with who "".
func (s *state) spentSince(t time.Time, who string) (micros int64) {
	for _, x := range s.spend {
		if !x.at.Before(t) && (who == "" || who == x.who) {
			micros += x.micros
		}
	}
	return micros
}

func (s *state) apply(ev *pb.Event) {
	at := ev.At.AsTime().Local()
	say := func(said bool, format string, args ...any) {
		s.talk = append(s.talk, line{ev.Seq, at, s.nameOf(ev.ActorId) + fmt.Sprintf(format, args...), said})
	}
	switch b := ev.Body.(type) {
	case *pb.Event_RoomCreated:
		x := b.RoomCreated
		s.name, s.repo, s.branch = x.Name, x.GetRepo().GetUrl(), x.GetRepo().GetBaseBranch()
		s.isolation = x.Isolation
		if x.Settings != nil {
			s.settings = x.Settings
		}
	case *pb.Event_RoomSettingsChanged:
		s.settings = b.RoomSettingsChanged.GetSettings()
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
		x := b.QueueItemAdded
		q := &queueItem{id: x.ItemId, text: x.Text, minutes: x.GetEstimate().GetMinutes(), micros: x.GetCostEstimate().GetMicros()}
		at := len(s.queue)
		if n := int(x.Position) - 1; n >= 0 && n < at {
			at = n
		}
		s.queue = slices.Insert(s.queue, at, q)
		say(false, " added to the Queue: %s", x.Text)
	case *pb.Event_QueueReordered:
		place := map[string]int{}
		for i, id := range b.QueueReordered.ItemIds {
			place[id] = i + 1
		}
		slices.SortStableFunc(s.queue, func(a, b *queueItem) int { return cmp.Compare(place[a.id], place[b.id]) })
		say(false, " put the Queue in another order")
	case *pb.Event_QueueItemEdited:
		if q := s.queued(b.QueueItemEdited.ItemId); q != nil {
			q.text = b.QueueItemEdited.Text
			say(false, " changed [%s] on the Queue to: %s", q.id, q.text)
		}
	case *pb.Event_QueueItemCancelled:
		if q := s.queued(b.QueueItemCancelled.ItemId); q != nil {
			s.queue = slices.DeleteFunc(s.queue, func(x *queueItem) bool { return x == q })
			say(false, " took off the Queue: %s", q.text)
		}
	case *pb.Event_QueueItemMarkedUrgent:
		if q := s.queued(b.QueueItemMarkedUrgent.ItemId); q != nil {
			q.urgent = true
			s.queue = slices.Insert(slices.DeleteFunc(s.queue, func(x *queueItem) bool { return x == q }), 0, q)
			say(false, " marked as urgent: %s", q.text)
		}
	case *pb.Event_GoalStarted:
		x := b.GoalStarted
		for i, q := range s.queue {
			if q.id == x.QueueItemId {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				break
			}
		}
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
		s.tasks = append(s.tasks, &task{id: x.TaskId, goal: x.GoalId, title: x.Title, owner: x.OwnerId, state: pb.TaskState_TASK_STATE_TODO, contract: x.Contract, deps: x.DependsOn, planned: at})
		say(false, " created %s for %s: %s", x.TaskId, s.nameOf(x.OwnerId), x.Title)
	case *pb.Event_TaskAssigned:
		if t := s.task(b.TaskAssigned.TaskId); t != nil {
			t.owner = b.TaskAssigned.OwnerId
			say(false, " assigned %s to %s", t.id, s.nameOf(t.owner))
		}
	case *pb.Event_TaskContractSet:
		if t := s.task(b.TaskContractSet.TaskId); t != nil {
			t.contract, t.planned = b.TaskContractSet.Contract, at
			say(false, " planned %s again", t.id)
		}
	case *pb.Event_TaskStateChanged:
		if t := s.task(b.TaskStateChanged.TaskId); t != nil {
			if (t.state == pb.TaskState_TASK_STATE_REVIEW || (t.state == pb.TaskState_TASK_STATE_DONE && t.pr.settled)) && b.TaskStateChanged.State == pb.TaskState_TASK_STATE_TODO {
				t.sent++
			}
			clear(s.asked)
			t.state, t.reason, t.detail = b.TaskStateChanged.State, b.TaskStateChanged.Reason, b.TaskStateChanged.Detail
			say(false, " moved %s to %s: %s", t.id, short(t.state.String()), withDetail(b.TaskStateChanged))
		}
	case *pb.Event_MessagePosted:
		if b.MessagePosted.Kind == pb.MessageKind_MESSAGE_KIND_DIGEST {
			s.digested = at
		}
		kind := ""
		if k := b.MessagePosted.Kind; ev.ActorId == person && k != pb.MessageKind_MESSAGE_KIND_CHAT {
			kind = " (" + short(k.String()) + ")"
		}
		say(true, "%s: %s", kind, b.MessagePosted.Text)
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
		s.settle(b.NoticePromoted.NoticeId)
	case *pb.Event_NoticeDismissed:
		s.settle(b.NoticeDismissed.NoticeId)
	case *pb.Event_EscalationRaised:
		x := b.EscalationRaised.GetBrief()
		say(true, " escalated to %s: %s. Cause: %s. Tried: %s. Options: %s. Recommends: %s", s.nameOf(b.EscalationRaised.ToId), x.GetFailed(), x.GetRootCause(),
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
		s.approvals = append(s.approvals, &approval{id: x.ApprovalId, by: ev.ActorId, summary: x.Summary, options: x.Options, recommended: x.RecommendedOption,
			open: true, at: at, task: ev.TaskId, pr: x.PullRequest})
		say(false, " asked the person to decide: %s", x.Summary)
	case *pb.Event_ApprovalAnswered:
		x := b.ApprovalAnswered
		for _, a := range s.approvals {
			if a.id == x.ApprovalId {
				a.open = a.open && x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY
				say(false, " %s: %s", answerText(a, x), a.summary)
			}
		}
	case *pb.Event_ApprovalReminded:
		for _, a := range s.approvals {
			a.reminded = a.reminded || a.id == b.ApprovalReminded.ApprovalId
		}
	case *pb.Event_GateExecuted:
		x := b.GateExecuted
		for _, a := range s.approvals {
			if a.id == x.ApprovalId {
				a.done = true
				if t := s.task(a.task); t != nil && a.pr != nil && !x.Failed {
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
			case pb.PullRequestState_PULL_REQUEST_STATE_MERGED, pb.PullRequestState_PULL_REQUEST_STATE_CLOSED:
				t.pr.open, t.pr.merged = false, x.State == pb.PullRequestState_PULL_REQUEST_STATE_MERGED
			}
		}
		say(false, " %s %s", x.Text, x.Url)
	case *pb.Event_PullRequestCommented:
		x := b.PullRequestCommented
		s.heard[x.CommentId] = true
		say(false, " passed on a comment %s made on the pull request for %s: %s", x.Author, ev.TaskId, x.Text)
	case *pb.Event_SummaryWritten:
		s.summary, s.summed = b.SummaryWritten.Text, b.SummaryWritten.CoversToSeq
	case *pb.Event_NoteWritten:
		s.notes[b.NoteWritten.MemberId] = append(s.notes[b.NoteWritten.MemberId], b.NoteWritten.Text)
	case *pb.Event_RunStarted:
		r := &spent{who: b.RunStarted.MemberId, task: ev.TaskId, goal: s.goalNow()}
		if t := s.task(ev.TaskId); t != nil {
			r.goal = t.goal
		}
		s.running[ev.RunId] = r
	case *pb.Event_RunFinished:
		s.ended(ev.RunId, ev.ActorId, ev.TaskId, at, b.RunFinished.Cost, b.RunFinished.Tokens)
	case *pb.Event_RunCostRecorded:
		if r := s.running[ev.RunId]; r != nil {
			r.micros, r.tokens = b.RunCostRecorded.GetCost().GetMicros(), uncached(b.RunCostRecorded.Tokens)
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
		x.goal = r.goal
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

// taskBudget is how many tokens a task may use before it has to be planned
// again, and how many it has used since it last was.
func (s *state) taskBudget(t *task) (limit, used int64) {
	for _, x := range s.spend {
		if x.task == t.id && !x.at.Before(t.planned) {
			used += x.tokens
		}
	}
	return int64(s.settings.GetTaskBudgetFactor() * float64(t.contract.GetEstimate().GetTokens())), used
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
