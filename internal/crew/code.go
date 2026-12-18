package crew

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/roles"
)

// Office is what a coding run asks of the crew; Crew is one.
type Office = hands.Office

// Hands is where code is worked on: a VM, or a stand-in in tests.
type Hands interface {
	Code(ctx context.Context, job hands.Job, on func(hands.Event)) (hands.Event, error)
	Steer(ctx context.Context, run, text string) error
	Collect(ctx context.Context, task, base, branch string, rescue bool) (hands.Change, error)
	Check(ctx context.Context, task, branch, command string, timeout time.Duration) (string, int, error)
	Diff(ctx context.Context, base, branch string, limit int) (string, error)
	File(ctx context.Context, branch, path string) (string, error)
	Tree(ctx context.Context, branch string) (string, error)
	Change(ctx context.Context, base, branch string) (hands.Change, error)
	Refresh(ctx context.Context) error
	Reset(ctx context.Context) error
	StopIdle(d time.Duration)
	Stop()
	Repo() string
	GitHub(ctx context.Context) string
	Propose(ctx context.Context, branch string, was *pb.PullRequest) (*pb.PullRequest, error)
	Open(ctx context.Context, pr *pb.PullRequest, merge bool) (link, note string, err error)
	Follow(ctx context.Context, link string) (hands.Pull, error)
	Explain(ctx context.Context, link string, f *hands.Failure) error
	Rerun(ctx context.Context, link string, run int64) error
}

func isEngineer(m *member) bool { return m.cfg.GetRole() == pb.Role_ROLE_ENGINEER }

// coding is the run an agent is coding in, or "".
func (c *Crew) coding(id string) string {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	for run, l := range c.live {
		if l.task != "" && (id == "" || l.who == id) {
			return run
		}
	}
	return ""
}

// dispatchEngineer passes what people say to a run under way, or starts the
// next task that is ready. Anything else said to an Engineer is answered in an
// ordinary wake.
func (c *Crew) dispatchEngineer(ctx context.Context, m *member) error {
	s := c.now
	why := c.pending[m.id]
	if c.busy[m.id] != nil {
		run := c.coding(m.id)
		if len(why) == 0 || run == "" {
			return nil
		}
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := c.hands.Steer(sctx, run, "While you work, this came in. Take it into account, and answer if it needs an answer:\n"+strings.Join(why, "\n")); err != nil {
			return nil // not started yet; the next event tries again
		}
		delete(c.pending, m.id)
		return nil
	}
	t := s.ready(m.id)
	if t == nil || m.stat == pb.MemberState_MEMBER_STATE_PAUSED || c.coding("") != "" {
		return nil
	}
	if c.hands == nil {
		return c.tell(ctx, "hands:"+t.id, fmt.Sprintf("%s can't start %s: this room has no repository to work on.", m.cfg.Name, t.id))
	}
	if over, err := c.overCap(ctx, s, m.id, t.id); over || err != nil {
		return err
	}
	delete(c.pending, m.id)
	c.start(ctx, m.id, func(wctx context.Context) { c.code(wctx, ctx, m.id, t.id, why) })
	return nil
}

// code is one run of the coding harness on a task. Like wake, one cut off by
// orchyd stopping is left open and started again; its commits are in the VM.
func (c *Crew) code(ctx, life context.Context, id, taskID string, why []string) {
	run := ulid.Make().String()
	c.begin(run, id, taskID)
	defer c.end(run)
	fin := &pb.RunFinished{Result: pb.RunResult_RUN_RESULT_OK}
	add := func(ev *pb.Event) {
		ev.RunId, ev.TaskId = run, taskID
		if _, err := c.room.Append(life, ev); err != nil {
			c.oops(err)
		}
	}
	s, err := c.state(life)
	if err != nil {
		c.oops(err)
		return
	}
	me, t := s.members[id], s.task(taskID)
	add(&pb.Event{ActorId: id, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{
		Kind: pb.RunKind_RUN_KIND_CODING, MemberId: id, Provider: me.cfg.Provider, Model: me.cfg.Model, Effort: me.cfg.Effort}}})
	if t.state != pb.TaskState_TASK_STATE_DOING {
		add(&pb.Event{ActorId: id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: t.id, State: pb.TaskState_TASK_STATE_DOING, Reason: "started"}}})
	}
	add(&pb.Event{ActorId: daemon, Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{MemberId: id, State: pb.MemberState_MEMBER_STATE_WORKING}}})

	end, err := c.harness(ctx, life, run, s, me, t, why, fin, add)
	if life.Err() != nil {
		c.recordCost(run)
		return
	}
	c.liveMu.Lock()
	l := *c.live[run]
	c.liveMu.Unlock()

	var blocked string // why the task can't go on by itself
	switch {
	case l.finished:
		fin.Check, fin.LinesAdded, fin.LinesRemoved = l.check, int32(l.change.Added), int32(l.change.Removed)
	case l.setAside: // for something urgent; it carries on afterwards
		fin.Result, fin.Summary = pb.RunResult_RUN_RESULT_INTERRUPTED, "set aside for something urgent"
	case l.capped != "": // the task waits on the board until the cap is raised
		fin.Result, fin.Summary = pb.RunResult_RUN_RESULT_BUDGET_EXCEEDED, l.capped+" is reached"
	case ctx.Err() != nil:
		fin.Result, blocked = pb.RunResult_RUN_RESULT_INTERRUPTED, "the person stopped the run"
	case err != nil:
		fin.Result, blocked = pb.RunResult_RUN_RESULT_FAILED, err.Error()
	case !end.OK:
		fin.Result, blocked = pb.RunResult_RUN_RESULT_FAILED, "the run failed: "+clip(end.Text, 500)
	default:
		blocked = me.cfg.Name + " ended without handing the task in: " + clip(end.Text, 500)
	}
	if !l.finished && c.hands != nil { // keep what was done, committed or not
		rctx, cancel := context.WithTimeout(life, 2*time.Minute)
		if ch, err := c.hands.Collect(rctx, t.id, s.start(t), t.branch(), true); err == nil && ch.Commits > 0 {
			blocked = strings.TrimPrefix(blocked+fmt.Sprintf(" (%s so far on %s)", plural(ch.Commits, "commit"), t.branch()), " ")
		}
		cancel()
	}
	if blocked != "" {
		fin.Summary = blocked
		if fin.Result == pb.RunResult_RUN_RESULT_OK {
			fin.Result = pb.RunResult_RUN_RESULT_FAILED
		}
	}
	c.bill(run, fin)
	add(&pb.Event{ActorId: id, Body: &pb.Event_RunFinished{RunFinished: fin}})
	if l.setAside {
		add(&pb.Event{ActorId: daemon, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: t.id, State: pb.TaskState_TASK_STATE_TODO,
			Reason: "Set aside for something urgent.", Detail: "What was done is on the branch; a \"wip\" commit on top holds what wasn't committed. Carry on from there, and fold it in."}}})
	} else if strings.HasPrefix(l.capped, taskBudget) {
		if s, err := c.state(life); err == nil {
			limit, used := s.taskBudget(s.task(t.id))
			if err := c.replan(life, t, limit, used); err != nil {
				c.oops(err)
			}
		}
	} else if blocked != "" && l.capped == "" {
		add(&pb.Event{ActorId: daemon, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: t.id, State: pb.TaskState_TASK_STATE_BLOCKED, Reason: blocked}}})
	}
	if s, err := c.state(life); err == nil {
		c.rest(life, s, id)
	}
}

// harness makes the VM ready, runs the harness and records what it does.
func (c *Crew) harness(ctx, life context.Context, run string, s *state, me *member, t *task, why []string, fin *pb.RunFinished, add func(*pb.Event)) (hands.Event, error) {
	if s.vmGoal != t.goal { // each goal starts on a clean machine
		if err := c.hands.Reset(ctx); err != nil {
			return hands.Event{}, err
		}
		add(&pb.Event{ActorId: daemon, Body: &pb.Event_VmReset{VmReset: &pb.VmReset{VmId: c.room.ID}}})
	}
	role, err := roles.Prompt(me.cfg.Role)
	if err != nil {
		return hands.Event{}, err
	}
	job := hands.Job{Run: run, Task: t.id, Branch: t.branch(), Start: s.start(t), Model: me.cfg.Model, Effort: me.cfg.Effort,
		Role: role + "\n\n" + inTheVM(s.settings.GetRegistries()), Prompt: assignment(s, me, t, why), Author: me.cfg.Name}

	out := func(stream pb.OutputStream, text string) {
		c.room.AppendOutput(life, run, stream, []byte(strings.TrimRight(text, "\n")+"\n"))
	}
	began := time.Now()
	var steps atomic.Int32
	var doing atomic.Value
	doing.Store("starting")
	watch, stopWatching := context.WithCancel(life)
	defer stopWatching()
	go c.heartbeat(watch, s, t, began, &steps, &doing, add)

	about := map[string]string{}
	return c.hands.Code(ctx, job, func(ev hands.Event) {
		switch ev.Type {
		case "ready":
			if ev.Tools != "connected" {
				out(pb.OutputStream_OUTPUT_STREAM_STDERR, "the room tools aren't connected: "+ev.Tools)
			}
		case "text":
			out(pb.OutputStream_OUTPUT_STREAM_NARRATION, ev.Text)
		case "tool":
			about[ev.ID] = ev.About
			doing.Store(strings.TrimSpace(ev.Name + " " + ev.About))
			if ev.Name == "Bash" {
				out(pb.OutputStream_OUTPUT_STREAM_STDOUT, "$ "+ev.About)
			} else {
				out(pb.OutputStream_OUTPUT_STREAM_STDOUT, strings.TrimSpace(ev.Name+" "+ev.About))
			}
		case "tool_done":
			if ev.Failed {
				out(pb.OutputStream_OUTPUT_STREAM_STDERR, clip(ev.Output, 4000))
			} else if ev.Name == "Bash" && strings.TrimSpace(ev.Output) != "" {
				out(pb.OutputStream_OUTPUT_STREAM_STDOUT, clip(ev.Output, 4000))
			}
			took := time.Duration(max(ev.MS, 0)) * time.Millisecond
			add(&pb.Event{ActorId: me.id, Body: &pb.Event_RunStep{RunStep: &pb.RunStep{
				Index: steps.Add(1), Tool: ev.Name, Summary: about[ev.ID], Started: timestamppb.New(time.Now().Add(-took)), DurationMs: ev.MS, Failed: ev.Failed}}})
			delete(about, ev.ID)
		}
	})
}

// heartbeat reports on a long run with no model call: that it is still going,
// and, measured against its estimate, when it falls behind.
func (c *Crew) heartbeat(ctx context.Context, s *state, t *task, began time.Time, steps *atomic.Int32, doing *atomic.Value, add func(*pb.Event)) {
	every := time.Duration(max(s.settings.GetHeartbeatMinutes(), 1)) * time.Minute
	estimate := t.contract.GetEstimate().GetMinutes()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	last, behind := began, false
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			spent := int32(now.Sub(began).Minutes())
			if estimate > 0 && spent > estimate && !behind {
				behind = true
				add(&pb.Event{ActorId: daemon, Body: &pb.Event_TaskBehind{TaskBehind: &pb.TaskBehind{TaskId: t.id,
					Estimate: &pb.Estimate{Minutes: estimate}, Actual: &pb.Estimate{Minutes: spent}}}})
			}
			if now.Sub(last) >= every {
				last = now
				add(&pb.Event{ActorId: daemon, Body: &pb.Event_HeartbeatPosted{HeartbeatPosted: &pb.HeartbeatPosted{
					Text: fmt.Sprintf("Still on %s: %s in, %s. Now: %s", t.id, plural(int(spent), "minute"), plural(int(steps.Load()), "step"), clip(doing.Load().(string), 120))}}})
			}
		}
	}
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// inTheVM is what the Engineer needs to know about the machine it works on.
func inTheVM(registries []string) string {
	reach := "The VM has no internet and no package registries, only the tools already installed."
	if len(registries) > 0 {
		reach = "The VM has no internet but these package registries, through a proxy that is set up already: " + strings.Join(registries, ", ") + ". Add a dependency only if the task needs it, and say so when you hand in."
	}
	return strings.Replace(theVM, "{reach}", reach, 1)
}

const theVM = `# Where you are working

- You are in a VM made for this room, in the task's own checkout, on its branch. The machine is yours: run what you need.
- {reach} If the task needs something that isn't here, say exactly what, and stop.
- You can't push, and there is nothing to push to. orchyd collects your commits when you call finish_task, and only commits count: leave nothing uncommitted.
- Your plain text goes to the live output, which the person may be watching; nobody is asked to reply to it. To tell the room something, use post_status, but not just before finish_task: that says it. To ask a peer, use ask_peer; their answer arrives as a message while you work.
- When the criteria pass, commit and call finish_task. Then stop.`

// assignment is the message a coding run starts from.
func assignment(s *state, me *member, t *task, why []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Your task is %s: %s\n\nThe goal it is part of: %s\n\n## Contract\n", t.id, t.title, s.goals[t.goal].title)
	for _, c := range t.contract.GetCriteria() {
		fmt.Fprintf(&b, "- %s\n", c)
	}
	if f := append(slices.Clone(t.contract.GetFiles()), t.files...); len(f) > 0 && s.lead() != nil {
		fmt.Fprintf(&b, "\nFiles you may change: %s. If the criteria can't be met without another, ask for it with request_file before you hand in.\n", strings.Join(f, ", "))
	} else if len(f) > 0 {
		fmt.Fprintf(&b, "\nFiles expected to change: %s. Touch others only if the criteria need it, and say so when you hand it in.\n", strings.Join(f, ", "))
	}
	if a := t.contract.GetApproach(); a != "" {
		fmt.Fprintf(&b, "\nApproach: %s\n", a)
	}
	fmt.Fprintf(&b, "\nEstimate: %d minutes.\n\nYou are on branch %s, which starts from %s.", t.contract.GetEstimate().GetMinutes(), t.branch(), s.start(t))
	for _, id := range t.deps {
		if d := s.task(id); d != nil && d.state == pb.TaskState_TASK_STATE_DONE && d.branch() != s.start(t) {
			fmt.Fprintf(&b, " %s is done on its own branch, %s, which isn't in yours.", d.id, d.branch())
		}
	}
	b.WriteString(" Start by looking at git log and git status: earlier work on this task may already be there. Read the repository's AGENTS.md or CLAUDE.md first and follow it.\n")
	if t.reason != "" && t.reason != "started" {
		fmt.Fprintf(&b, "\n## What was said when it came back to you\n%s\n", strings.TrimSpace(t.reason+"\n"+t.detail))
	}
	if t.pr.open {
		fmt.Fprintf(&b, "\n## Its pull request\nThis task's work is already in an open pull request, %s, titled %q. What you hand in goes there once it is reviewed and the person approves, replacing what is there. Whether to amend the commits or add one is the repository's rule to make. If the failure isn't from this change, or can't be fixed in this repository, change nothing: say so in your last message and stop.\n", t.pr.Url, t.pr.Title)
		if t.pr.log != "" {
			fmt.Fprintf(&b, "\nThe end of what its failed checks printed:\n%s\n", t.pr.log)
		}
	}
	if len(s.decisions) > 0 {
		fmt.Fprintf(&b, "\n## The room's decisions\n%s\n", strings.Join(bullets(s.decisions), "\n"))
	}
	if n := s.notes[me.id]; len(n) > 0 {
		fmt.Fprintf(&b, "\n## Your notes\n%s\n", strings.Join(bullets(n), "\n"))
	}
	if len(why) > 0 {
		fmt.Fprintf(&b, "\n## Said to you since\n%s\n", strings.Join(why, "\n"))
	}
	return b.String()
}

// Diff is what a task has changed so far, as it was last collected.
func (c *Crew) Diff(ctx context.Context, id string) (string, error) {
	select {
	case <-c.ready:
	default:
		return "", errors.New("the room is still starting")
	}
	s, err := c.state(ctx)
	if err != nil {
		return "", err
	}
	t := s.task(id)
	if t == nil || c.hands == nil {
		return "", fmt.Errorf("there is no change for %s", id)
	}
	return c.hands.Diff(ctx, s.start(t), t.branch(), 200_000)
}

// Registries are the package registries the room's VM may reach.
func (c *Crew) Registries() []string {
	s, err := c.state(context.Background())
	if err != nil {
		return nil
	}
	return s.settings.GetRegistries()
}

// ---- What a coding run asks for ----

func (c *Crew) liveRun(run string) (live, bool) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	if l := c.live[run]; l != nil {
		return *l, true
	}
	return live{}, false
}

// Tools are the room tools a coding run has.
func (c *Crew) Tools(run string) []model.Tool {
	l, ok := c.liveRun(run)
	s, err := c.state(context.Background())
	if !ok || err != nil || s.members[l.who] == nil {
		return nil
	}
	return toolsFor(s.members[l.who], true)
}

// Use carries out a room tool for a coding run.
func (c *Crew) Use(ctx context.Context, run string, tc model.ToolCall) (string, error) {
	l, ok := c.liveRun(run)
	if !ok {
		return "", errors.New("this run is over")
	}
	return c.use(ctx, l.who, run, tc)
}

// ---- The goal's budget ----

// askForBudget raises the card that lets the person raise a goal's budget.
func (c *Crew) askForBudget(ctx context.Context, s *state, limit, spent int64) error {
	next := int64(math.Ceil(float64(limit)*1.5/500_000)) * 500_000
	id := fmt.Sprintf("budget:%s:%d:%s", s.goal.id, next, time.Now().Format(time.DateOnly))
	for _, a := range s.approvals {
		if a.id == id {
			return nil
		}
	}
	left := 0
	for _, t := range s.tasks {
		if t.goal == s.goal.id && t.state != pb.TaskState_TASK_STATE_DONE && t.state != pb.TaskState_TASK_STATE_DROPPED {
			left++
		}
	}
	_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
		ApprovalId: id, Gate: pb.Gate_GATE_SPEND_PAST_BUDGET, Cost: &pb.Money{Micros: next},
		Summary:  fmt.Sprintf("The goal has used its %s budget. Raise it to %s?", dollars(limit), dollars(next)),
		Evidence: []string{dollars(spent) + " spent", plural(left, "task") + " left", "work is on hold until you answer"},
		Options:  []string{"Raise it to " + dollars(next)}}}})
	return err
}

// budgetAnswers carries out the person's answers to those cards.
func (c *Crew) budgetAnswers(ctx context.Context, answers []*pb.ApprovalAnswered) error {
	for _, x := range answers {
		var goal string
		var micros int64
		if rest, ok := strings.CutPrefix(x.ApprovalId, "budget:"); ok {
			parts := strings.Split(rest, ":")
			if len(parts) == 3 {
				goal = parts[0]
				fmt.Sscan(parts[1], &micros)
			}
		}
		g := c.now.goals[goal]
		if g == nil || micros <= g.budget || x.Answer != pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE {
			continue
		}
		g.budget = micros // so that work can go on before the event comes back
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: person, Body: &pb.Event_GoalBudgetChanged{GoalBudgetChanged: &pb.GoalBudgetChanged{
			GoalId: goal, Budget: &pb.Money{Micros: micros}}}}); err != nil {
			return err
		}
	}
	return nil
}

// delivered says where a finished task's work is, if it won't come as a pull
// request.
func (c *Crew) delivered(ctx context.Context, t *task) {
	if c.hands == nil || c.hands.GitHub(ctx) != "" {
		return
	}
	if err := c.say(ctx, daemon, "", fmt.Sprintf("%s is done. Its commits are on `%s` in orchyd's copy of the repository. To get them into your clone, run this there: `git fetch '%s' %s:%s`",
		t.id, t.branch(), c.hands.Repo(), t.branch(), t.branch())); err != nil {
		c.oops(err)
	}
}
