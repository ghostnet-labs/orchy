// Package crew runs a room's agents. An agent is a row in the room's record,
// not a process: an event wakes it, orchyd builds its context from the record,
// calls its model, carries out the room tools it asks for, and records it all.
// Between wakes it costs nothing (PLAN: Agent lifecycle, How they talk).
package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

const (
	maxSteps  = 12     // model calls in one wake; a wake that needs more is stuck
	maxOutput = 16_000 // tokens one call may write, thinking included
)

// Crew runs one room's agents.
type Crew struct {
	room      *room.Room
	providers func(pb.Provider) (model.Provider, error)

	toolMu sync.Mutex // one room tool at a time

	// Touched only by Run's goroutine.
	now        *state              // the room as of the last event seen
	pending    map[string][]string // why each agent should wake
	busy       map[string]context.CancelFunc
	runs       map[string]string // run id → its agent, for the person's Stop
	hops       map[string]int    // agent-to-agent turns per thread since the last progress
	told       map[string]bool   // things orchyd has already said
	unanswered bool              // the person wrote and there was no Director
	done       chan string       // agents whose wake has ended
}

// New makes a room's crew. providers returns the model provider for a member,
// or an error that tells the person what is missing.
func New(r *room.Room, providers func(pb.Provider) (model.Provider, error)) *Crew {
	return &Crew{room: r, providers: providers, now: fold(nil), pending: map[string][]string{}, busy: map[string]context.CancelFunc{},
		runs: map[string]string{}, hops: map[string]int{}, told: map[string]bool{}, done: make(chan string)}
}

func (c *Crew) state(ctx context.Context) (*state, error) {
	evs, err := c.room.Since(ctx, 0, -1)
	if err != nil {
		return nil, err
	}
	return fold(evs), nil
}

// canRun reports whether an agent can work in this version: the Engineer needs
// the VM runner, which isn't built yet.
func canRun(m *member) bool {
	switch m.cfg.GetRole() {
	case pb.Role_ROLE_DIRECTOR, pb.Role_ROLE_TECH_LEAD, pb.Role_ROLE_REVIEWER:
		return true
	}
	return false
}

// Run works the room until ctx ends, then waits for wakes to wind down. What
// was pending or cut off when orchyd last stopped is picked up again.
func (c *Crew) Run(ctx context.Context) error {
	defer func() {
		for len(c.busy) > 0 { // each ends by itself, at once if ctx did
			delete(c.busy, <-c.done)
		}
	}()
	var last int64
	for first := true; ctx.Err() == nil; first = false {
		past, sub, err := c.room.Subscribe(ctx, last, false)
		if err != nil {
			return err
		}
		if first {
			err = c.recover(ctx, past)
		} else {
			for _, ev := range past {
				c.note(ev)
			}
		}
		if n := len(past); n > 0 {
			last = past[n-1].Seq
		}
		if err == nil {
			err = c.follow(ctx, sub, &last)
		}
		c.room.Unsubscribe(sub)
		if err != nil {
			return err
		}
	}
	return nil
}

// follow handles events as they happen. It returns nil when the subscription
// was dropped for falling behind, to be taken up again from last.
func (c *Crew) follow(ctx context.Context, sub *room.Sub, last *int64) error {
	// The cap resets at midnight, with no event to say so.
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := c.dispatch(ctx); err != nil && ctx.Err() == nil {
			log.Printf("room %s: %v", c.room.ID, err)
		}
		select {
		case <-ctx.Done():
			return nil
		case f, ok := <-sub.C:
			if !ok {
				return nil
			}
			if ev := f.GetEvent(); ev != nil {
				*last = ev.Seq
				c.note(ev)
			}
		case id := <-c.done:
			delete(c.busy, id)
		case <-tick.C:
		}
	}
}

// recover works out, from the record, what each agent still has to wake for.
func (c *Crew) recover(ctx context.Context, past []*pb.Event) error {
	taken := map[string][]string{} // run → the reasons it was dealing with
	for _, ev := range past {
		switch b := ev.Body.(type) {
		case *pb.Event_RunStarted:
			taken[ev.RunId] = c.pending[b.RunStarted.MemberId]
			delete(c.pending, b.RunStarted.MemberId)
		case *pb.Event_RunFinished, *pb.Event_RunInterrupted:
			delete(taken, ev.RunId)
		}
		c.note(ev)
	}
	for run, why := range taken {
		id := c.runs[run]
		c.pending[id] = append(why, c.pending[id]...)
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, RunId: run, Body: &pb.Event_RunInterrupted{
			RunInterrupted: &pb.RunInterrupted{Reason: "orchyd stopped; starting again"}}}); err != nil {
			return err
		}
		if err := c.setState(ctx, id, pb.MemberState_MEMBER_STATE_IDLE); err != nil {
			return err
		}
	}
	return nil
}

var mention = regexp.MustCompile(`@([A-Za-z][\w-]*)`)

// note folds an event in, and works out who it should wake and why.
func (c *Crew) note(ev *pb.Event) {
	c.now.apply(ev)
	s := c.now
	from := s.nameOf(ev.ActorId)
	wake := func(id, format string, args ...any) {
		if id != "" && id != person && id != ev.ActorId {
			c.pending[id] = append(c.pending[id], "- "+fmt.Sprintf(format, args...))
		}
	}
	fromPerson := ev.ActorId == person
	if fromPerson {
		clear(c.hops)
		delete(c.told, "hops")
	}
	switch b := ev.Body.(type) {
	case *pb.Event_MessagePosted:
		if ev.ActorId == daemon {
			return
		}
		text, woken := b.MessagePosted.Text, map[string]bool{}
		for _, m := range mention.FindAllStringSubmatch(text, -1) {
			if to := s.find(m[1]); to != nil && !woken[to.id] {
				woken[to.id] = true
				if fromPerson {
					wake(to.id, "The person wrote to you%s: %s", sentAs(b.MessagePosted.Kind), text)
				} else {
					c.hops[ev.ThreadId]++
					wake(to.id, "%s mentioned you: %s", from, text)
				}
			}
		}
		if fromPerson && len(woken) == 0 {
			d := s.director()
			if d == nil {
				c.unanswered = true
				return
			}
			wake(d.id, "The person wrote%s: %s", sentAs(b.MessagePosted.Kind), text)
		}
	case *pb.Event_ApprovalAnswered:
		for _, a := range s.approvals {
			if a.id == b.ApprovalAnswered.ApprovalId {
				wake(a.by, "The person %s: %s", answerText(a, b.ApprovalAnswered), a.summary)
			}
		}
	case *pb.Event_ConsultOpened:
		x := b.ConsultOpened
		c.hops[ev.ThreadId]++
		theory := x.Theory
		if theory == "" {
			theory = "(none given)"
		}
		wake(x.PeerId, "%s opened consult %s with you; answer it with answer_consult. Question: %s\n  Evidence: %s\n  Their own theory, to weigh last: %s", from, x.ConsultId, x.Question, x.Evidence, theory)
	case *pb.Event_ConsultReplied:
		x := b.ConsultReplied
		c.hops[ev.ThreadId]++
		if q := s.consults[x.ConsultId]; q != nil {
			wake(q.from, "%s answered consult %s (confidence %s): %s", from, x.ConsultId, x.Confidence, x.Diagnosis)
		}
	case *pb.Event_TaskCreated:
		wake(b.TaskCreated.OwnerId, "%s gave you %s: %s", from, b.TaskCreated.TaskId, b.TaskCreated.Title)
	case *pb.Event_TaskAssigned:
		wake(b.TaskAssigned.OwnerId, "%s gave you %s", from, b.TaskAssigned.TaskId)
	case *pb.Event_TaskStateChanged:
		clear(c.hops) // progress
	case *pb.Event_RunStarted:
		c.runs[ev.RunId] = b.RunStarted.MemberId
	case *pb.Event_RunInterrupted:
		if cancel := c.busy[c.runs[ev.RunId]]; cancel != nil && fromPerson {
			cancel()
		}
	case *pb.Event_RunFinished:
		delete(c.runs, ev.RunId)
	}
}

// sentAs says which kind the person picked in the composer, if any.
func sentAs(k pb.MessageKind) string {
	switch k {
	case pb.MessageKind_MESSAGE_KIND_ASK:
		return " (as an Ask: a question or chat)"
	case pb.MessageKind_MESSAGE_KIND_QUEUE:
		return " (as Queue: new work for their Queue)"
	case pb.MessageKind_MESSAGE_KIND_STEER:
		return " (as a Steer: about the active task)"
	}
	return ""
}

// dispatch starts a wake for every agent that has a reason and may run now.
func (c *Crew) dispatch(ctx context.Context) error {
	s := c.now
	if c.unanswered {
		c.unanswered = false
		if s.director() == nil {
			return c.say(ctx, daemon, "", "Nobody can answer that: this room has no Director. Add one in Crew.")
		}
	}
	if s.paused {
		return nil // kept until the person resumes
	}
	for id, why := range c.pending {
		m := s.members[id]
		var err error
		switch {
		case ctx.Err() != nil:
			return nil
		case c.busy[id] != nil || (m != nil && m.stat == pb.MemberState_MEMBER_STATE_PAUSED):
			continue // its turn comes when it is free
		case m == nil || m.left:
		case !canRun(m):
			err = c.tell(ctx, "hands:"+id, fmt.Sprintf("%s can't work yet: coding needs a VM to run in, and that part of orchy isn't built. Their tasks stay on the board.", m.cfg.Name))
		case c.overHops():
			err = c.tell(ctx, "hops", fmt.Sprintf("The crew passed the limit of %d replies to each other without progress, so I stopped them. Write to say how to go on.", s.settings.GetHopLimit()))
		default:
			if over, err := c.overCap(ctx, s, id); err != nil {
				return err
			} else if over {
				continue // held until the cap is raised or the day ends
			}
			wctx, cancel := context.WithCancel(ctx)
			c.busy[id] = cancel
			go func() {
				defer cancel()
				c.wake(wctx, ctx, id, why)
				c.done <- id
			}()
		}
		delete(c.pending, id)
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Crew) overHops() bool {
	limit := int(c.now.settings.GetHopLimit())
	for _, n := range c.hops {
		if limit > 0 && n > limit {
			return true
		}
	}
	return false
}

func today0(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// limits are the caps on an agent's spending today: the room's and its own.
// extra is what its current wake has cost so far. It returns the cap reached
// as a person would say it, or "".
func limits(s *state, id string, extra int64) (name string, limit, spent int64) {
	day := today0(time.Now())
	if limit, spent = s.settings.GetDailyCap().GetMicros(), s.spentSince(day, "")+extra; spent >= limit {
		return fmt.Sprintf("the room's %s daily cap", dollars(limit)), limit, spent
	}
	if m := s.members[id]; m != nil {
		if limit, spent = m.cfg.GetBudget().GetMicros(), s.spentSince(day, id)+extra; limit > 0 && spent >= limit {
			return fmt.Sprintf("%s's own %s daily budget", m.cfg.Name, dollars(limit)), limit, spent
		}
	}
	return "", 0, 0
}

// overCap reports whether a cap holds an agent back today, and says so once
// for each cap and day.
func (c *Crew) overCap(ctx context.Context, s *state, id string) (bool, error) {
	name, limit, spent := limits(s, id, 0)
	if name == "" {
		return false, nil
	}
	key := "cap:" + today0(time.Now()).Format(time.DateOnly) + ":" + name
	if c.told[key] {
		return true, nil
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_BudgetExceeded{BudgetExceeded: &pb.BudgetExceeded{
		Scope: name, Budget: &pb.Money{Micros: limit}, Spent: &pb.Money{Micros: spent}}}}); err != nil {
		return true, err
	}
	return true, c.tell(ctx, key, fmt.Sprintf("Today's spend reached %s (%s), so what's waiting is on hold. Raise it to go on now; otherwise it carries on after midnight.", name, dollars(spent)))
}

// tell posts a message from orchyd, once per key.
func (c *Crew) tell(ctx context.Context, key, text string) error {
	if c.told[key] {
		return nil
	}
	c.told[key] = true
	return c.say(ctx, daemon, "", text)
}

func (c *Crew) say(ctx context.Context, who, run, text string) error {
	_, err := c.room.Append(ctx, &pb.Event{ActorId: who, RunId: run, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
		MessageId: ulid.Make().String(), Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text}}})
	return err
}

func (c *Crew) setState(ctx context.Context, id string, st pb.MemberState) error {
	_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{MemberId: id, State: st}}})
	return err
}

// wake is one turn of an agent: ctx ends when the person stops the run, life
// when orchyd is stopping. A wake cut off by orchyd stopping leaves its run
// open in the record, and recover starts it again.
func (c *Crew) wake(ctx, life context.Context, id string, why []string) {
	run := ulid.Make().String()
	fin := &pb.RunFinished{Result: pb.RunResult_RUN_RESULT_OK, Tokens: &pb.TokenUsage{}, Cost: &pb.Money{}}
	err := c.turn(ctx, id, run, why, fin)
	if life.Err() != nil {
		return
	}
	var said string
	switch {
	case ctx.Err() != nil:
		fin.Result = pb.RunResult_RUN_RESULT_INTERRUPTED // the person stopped it
	case err != nil:
		if fin.Result == pb.RunResult_RUN_RESULT_OK {
			fin.Result = pb.RunResult_RUN_RESULT_FAILED
		}
		said = err.Error()
	}
	ctx = life
	s, serr := c.state(ctx)
	if serr != nil {
		log.Printf("room %s: %v", c.room.ID, serr)
		return
	}
	if said != "" {
		fin.Summary = said
		if err := c.say(ctx, daemon, run, fmt.Sprintf("%s's turn ended early: %s.", s.nameOf(id), strings.TrimSuffix(said, "."))); err != nil {
			log.Printf("room %s: %v", c.room.ID, err)
		}
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: id, RunId: run, Body: &pb.Event_RunFinished{RunFinished: fin}}); err != nil {
		log.Printf("room %s: %v", c.room.ID, err)
	}
	st := pb.MemberState_MEMBER_STATE_IDLE
	for _, a := range s.approvals {
		if a.open && a.by == id {
			st = pb.MemberState_MEMBER_STATE_WAITING_ON_YOU
		}
	}
	if m := s.members[id]; m != nil && m.stat != pb.MemberState_MEMBER_STATE_PAUSED {
		if err := c.setState(ctx, id, st); err != nil {
			log.Printf("room %s: %v", c.room.ID, err)
		}
	}
}

// turn calls the agent's model until it is done, carrying out the tools it
// asks for. fin collects what it cost, whether or not it ends well.
func (c *Crew) turn(ctx context.Context, id, run string, why []string, fin *pb.RunFinished) error {
	s, err := c.state(ctx)
	if err != nil {
		return err
	}
	me := s.members[id]
	cfg := me.cfg
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: id, RunId: run, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{
		Kind: pb.RunKind_RUN_KIND_MODEL_CALL, MemberId: id, Provider: cfg.Provider, Model: cfg.Model, Effort: cfg.Effort}}}); err != nil {
		return err
	}
	if err := c.setState(ctx, id, pb.MemberState_MEMBER_STATE_THINKING); err != nil {
		return err
	}
	provider, err := c.providers(cfg.Provider)
	if err != nil {
		return err
	}
	sys, err := system(cfg.Role)
	if err != nil {
		return err
	}
	effort := short(cfg.Effort.String())
	if cfg.Effort == pb.Effort_EFFORT_UNSPECIFIED {
		effort = "medium"
	}
	req := &model.Request{Model: cfg.Model, Effort: effort, System: sys, Tools: toolsFor(me), MaxTokens: maxOutput,
		Messages: []model.Message{{Role: model.User, Text: brief(s, me, why, rules(ctx, s.repo, s.branch), time.Now())}}}

	var took time.Duration
	var step int32
	for n := 1; ; n++ {
		if n > maxSteps {
			return fmt.Errorf("it took %d steps without finishing", maxSteps)
		}
		if err := c.clear(ctx, id, fin); err != nil {
			return err
		}
		began := time.Now()
		resp, err := provider.Complete(ctx, req)
		took += time.Since(began)
		fin.LatencyMs = took.Milliseconds() / int64(n)
		if err != nil {
			return err
		}
		fin.Tokens.Input += resp.Usage.Input
		fin.Tokens.Output += resp.Usage.Output
		fin.Tokens.CacheRead += resp.Usage.CacheRead
		fin.Tokens.CacheWrite += resp.Usage.CacheWrite
		fin.Cost.Micros += resp.Micros
		if resp.Text != "" {
			c.room.AppendOutput(ctx, run, pb.OutputStream_OUTPUT_STREAM_NARRATION, []byte(resp.Text+"\n"))
		}
		switch resp.Stop {
		case model.Refusal:
			fin.Result = pb.RunResult_RUN_RESULT_REFUSED
			return errors.New("the model declined this request")
		case model.MaxTokens:
			return errors.New("the reply was too long and was cut off")
		}
		if len(resp.ToolCalls) == 0 {
			if text := strings.TrimSpace(resp.Text); text != "" {
				return c.say(ctx, id, run, text)
			}
			return nil
		}

		req.Messages = append(req.Messages, model.Message{Role: model.Assistant, Text: resp.Text, ToolCalls: resp.ToolCalls, Raw: resp.Raw})
		var results []model.ToolResult
		quiet := false
		for _, tc := range resp.ToolCalls {
			step++
			began := time.Now()
			out, err := "", error(nil)
			if tc.Name == noReply {
				quiet = true
			} else {
				out, err = c.use(ctx, id, run, tc)
			}
			if err != nil {
				out = err.Error()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			results = append(results, model.ToolResult{CallID: tc.ID, Content: out, IsError: err != nil})
			if _, err := c.room.Append(ctx, stepEvent(id, run, step, tc, out, began, err != nil)); err != nil {
				return err
			}
			c.room.AppendOutput(ctx, run, pb.OutputStream_OUTPUT_STREAM_STDOUT, []byte(fmt.Sprintf("%s: %s\n", tc.Name, clip(out, 2000))))
		}
		if quiet {
			return nil
		}
		req.Messages = append(req.Messages, model.Message{Role: model.User, ToolResults: results})
	}
}

// clear waits while the room or the agent is paused, and stops the wake when
// a cap is reached, counting what this wake has already spent.
func (c *Crew) clear(ctx context.Context, id string, fin *pb.RunFinished) error {
	for {
		s, err := c.state(ctx)
		if err != nil {
			return err
		}
		if !s.paused {
			if name, _, _ := limits(s, id, fin.Cost.Micros); name != "" {
				fin.Result = pb.RunResult_RUN_RESULT_BUDGET_EXCEEDED
				return fmt.Errorf("%s is reached; raise it, then ask again", name)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func stepEvent(id, run string, n int32, tc model.ToolCall, out string, began time.Time, failed bool) *pb.Event {
	what := inWords(tc.Input)
	if failed {
		what = out
	}
	return &pb.Event{ActorId: id, RunId: run, Body: &pb.Event_RunStep{RunStep: &pb.RunStep{
		Index: n, Tool: tc.Name, Summary: clip(what, 200), Started: timestamppb.New(began), DurationMs: time.Since(began).Milliseconds(), Failed: failed}}}
}

// inWords is the part of a tool's input a person would recognise the call by.
func inWords(input json.RawMessage) string {
	var in args
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	var parts []string
	for _, x := range []string{in.Consult, in.Peer, in.Task, in.Agent, in.State, in.Title, in.Question, in.Diagnosis, in.Query, in.Text, in.What, in.Owner, in.Reason, in.Why} {
		if x != "" {
			parts = append(parts, x)
		}
	}
	return strings.Join(parts[:min(len(parts), 3)], " · ")
}
