package crew

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// The limits on spending: all rooms together, the room, each agent, and the
// goal. Each says when it is close, and gives the person a card to raise it
// once it is reached. (A task that outgrows its plan is planned again instead.)

// nearly is the part of a limit at which the person is warned.
const nearly = 0.8

const (
	everyRoom = "all"
	thisRoom  = "room"
	ofGoal    = "goal/"
	ofAgent   = "agent/"
	capCard   = "cap:" // then the scope, the limit and the day
	ofPlan    = "plan" // the share of the Claude plan; it has no card
)

// spendCap is one limit and how much of it is used.
type spendCap struct {
	scope        string // everyRoom, thisRoom, or ofGoal or ofAgent with an id
	name         string // as it is said in a sentence
	who, its     string // "This room" has reached "its"
	limit, spent int64
	kept         string // the room that goes first, if part of the limit is kept for it
}

// key tells one limit at one amount from another: each day's own, or the
// goal's. It is also the id of the card that asks about it.
func (c *Crew) key(x *spendCap) string {
	when := time.Now().Format(time.DateOnly)
	if strings.HasPrefix(x.scope, ofGoal) {
		when = "ever"
	}
	return fmt.Sprintf("%s%s:%d:%s", capCard, x.scope, c.shown(x), when)
}

// cardOf reads a card's id.
func cardOf(id string) (scope string, limit int64, day string, ok bool) {
	rest, ok := strings.CutPrefix(id, capCard)
	p := strings.Split(rest, ":")
	if !ok || len(p) != 3 {
		return "", 0, "", false
	}
	fmt.Sscan(p[1], &limit)
	return p[0], limit, p[2], limit > 0
}

func (x *spendCap) reached() bool { return x.spent >= x.limit }

// lift is what a daily cap was raised to for one day.
type lift struct {
	day    time.Time
	micros int64
}

// daily is a daily cap as it is today, raised or not.
func (s *state) daily(scope string, usual int64) int64 {
	if l := s.lifted[scope]; l.day.Equal(today0(time.Now())) {
		return max(usual, l.micros)
	}
	return usual
}

func (s *state) roomCap() int64 { return s.daily(thisRoom, s.settings.GetDailyCap().GetMicros()) }

// capOf is one limit as it stands, with the runs under way, or nil if there is none.
func (c *Crew) capOf(s *state, scope string) *spendCap {
	day := today0(time.Now())
	running := func(of func(*live) bool) (n int64) {
		c.liveMu.Lock()
		defer c.liveMu.Unlock()
		for _, l := range c.live {
			if of(l) {
				n += l.micros
			}
		}
		return n
	}
	switch {
	case scope == everyRoom:
		limit, spent, kept := c.Governor.today(c.room.ID)
		if limit <= 0 {
			return nil
		}
		name := fmt.Sprintf("the %s daily cap across all rooms", dollars(c.Governor.limit()))
		if kept != "" {
			name += ", less what is kept for " + kept + ", which goes first"
		}
		return &spendCap{scope, name, "All rooms together", "their", limit, spent, kept}
	case scope == thisRoom:
		limit := s.roomCap()
		return &spendCap{scope, fmt.Sprintf("the room's %s daily cap", dollars(limit)), "This room", "its", limit,
			s.spentSince(day, "") + running(func(*live) bool { return true }), ""}
	case strings.HasPrefix(scope, ofGoal):
		if s.goal == nil || s.goal.budget <= 0 || scope != ofGoal+s.goal.id {
			return nil
		}
		return &spendCap{scope, fmt.Sprintf("the goal's %s budget", dollars(s.goal.budget)), "The goal", "its", s.goal.budget, c.goalCost(s, s.goal.id), ""}
	}
	m := s.members[strings.TrimPrefix(scope, ofAgent)]
	if m == nil || m.left || m.cfg.GetBudget().GetMicros() <= 0 {
		return nil
	}
	limit := s.daily(scope, m.cfg.Budget.Micros)
	return &spendCap{scope, fmt.Sprintf("%s's own %s daily budget", m.cfg.Name, dollars(limit)), m.cfg.Name, "their own", limit,
		s.spentSince(day, m.id) + running(func(l *live) bool { return s.root(l.who) == m.id }), ""}
}

// reached is the limit that holds an agent back, or nil. A task's own counts
// tokens, and has only a name.
func (c *Crew) reached(s *state, id, taskID string) *spendCap {
	scopes := []string{everyRoom, thisRoom, ofAgent + s.root(id)}
	t := s.task(taskID)
	if c.usesPlan(s, id, t) {
		if _, full := c.Governor.planFull(); full {
			return &spendCap{scope: ofPlan, name: "the crews' share of your Claude plan"}
		}
	}
	if t != nil && t.goal != "" && t.goal == s.goalNow() { // once it is over, a fix to its pull request is on the daily cap
		scopes = append(scopes, ofGoal+t.goal)
	}
	for _, scope := range scopes {
		if x := c.capOf(s, scope); x != nil && x.reached() {
			return x
		}
	}
	if t != nil && !t.pr.open {
		var now int64
		c.liveMu.Lock()
		for _, l := range c.live {
			if l.task == t.id {
				now += l.usage.Input + l.usage.Output + l.usage.CacheWrite
			}
		}
		c.liveMu.Unlock()
		if most, used := s.taskBudget(t); most > 0 && used+now >= most {
			return &spendCap{name: taskBudget + t.id, limit: most, spent: used + now}
		}
	}
	return nil
}

// overCap reports whether a cap holds an agent back, and asks the person about
// each once.
func (c *Crew) overCap(ctx context.Context, s *state, id, taskID string) (bool, error) {
	x := c.reached(s, id, taskID)
	if x == nil {
		return false, nil
	}
	if x.scope == ofPlan {
		return true, c.waitForPlan(ctx)
	}
	key := ""
	if x.scope != "" {
		if key = c.key(x); c.told[key] {
			return true, nil
		}
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_BudgetExceeded{BudgetExceeded: &pb.BudgetExceeded{
		Scope: x.name, Budget: &pb.Money{Micros: x.limit}, Spent: &pb.Money{Micros: x.spent}}}}); err != nil {
		return true, err
	}
	if x.scope == "" {
		return true, c.replan(ctx, s.task(taskID), x.limit, x.spent)
	}
	c.told[key] = true
	return true, c.askToRaise(ctx, s, x)
}

// usesPlan reports whether what an agent does next is on the person's Claude
// plan. Code is written through the API for now.
func (c *Crew) usesPlan(s *state, id string, t *task) bool {
	m := s.members[s.root(id)]
	if m != nil && (m.cfg.GetProvider() != pb.Provider_PROVIDER_ANTHROPIC || (t != nil && m.cfg.GetRole() == pb.Role_ROLE_ENGINEER)) {
		return false
	}
	return c.Governor.OnPlan()
}

// waitForPlan says once in each room, and tells the person once for them all,
// that work waits for the plan.
func (c *Crew) waitForPlan(ctx context.Context) error {
	until, full := c.Governor.planFull()
	if !full {
		return nil // there is room again since it was found full
	}
	key := ofPlan + ":" + until.Format(time.RFC3339)
	if c.told[key] {
		return nil
	}
	c.told[key] = true
	when := until.Local().Format("15:04")
	if today0(until).After(today0(time.Now())) {
		when = until.Local().Format("Monday 15:04")
	}
	text := "Crews have used their share of your Claude plan, so work here waits until " + when + ". To go on sooner, raise the share or switch to the API key in orchy settings, under Money."
	if c.Notify != nil && c.Governor.first(key) {
		go c.Notify("near:"+key, "Crews are waiting for your Claude plan", text)
	}
	return c.say(ctx, daemon, "", text)
}

// raises are what a limit can be raised to: half as much again, or double, to
// the next half dollar.
func raises(limit int64) (some, more int64) {
	up := func(by float64) int64 { return int64(math.Ceil(float64(limit)*by/500_000)) * 500_000 }
	some = up(1.5)
	return some, max(up(2), some+500_000)
}

// askToRaise raises the card for a limit that is reached. Only one room asks
// about the cap they share.
func (c *Crew) askToRaise(ctx context.Context, s *state, x *spendCap) error {
	id := c.key(x)
	if slices.ContainsFunc(s.approvals, func(a *approval) bool { return a.id == id }) {
		return nil // asked before orchyd last stopped
	}
	if x.scope == everyRoom && !c.Governor.first(id) {
		return c.say(ctx, daemon, "", fmt.Sprintf("Today's spend reached %s, so what's waiting here is on hold too. Another room has the card to raise it.", x.name))
	}
	some, more := raises(c.shown(x))
	options := []string{"Raise it to " + dollars(some) + " for today", "Raise it to " + dollars(more) + " for today", "Raise it to " + dollars(some) + " from now on"}
	waits, what := "work is on hold until you answer, or midnight", "daily cap"
	goal := strings.HasPrefix(x.scope, ofGoal)
	if goal {
		options = []string{"Raise it to " + dollars(some), "Raise it to " + dollars(more)}
		waits, what = "work is on hold until you answer", "budget"
	} else if strings.HasPrefix(x.scope, ofAgent) {
		waits, what = "only their work is on hold, until you answer or midnight", "daily budget"
	}
	facts, summary := []string{dollars(x.spent) + " spent"}, fmt.Sprintf("%s used up %s %s %s. Raise it?", has(x), x.its, dollars(c.shown(x)), what)
	if x.kept != "" {
		facts = append(facts, fmt.Sprintf("%s is kept for %s, which goes first", dollars(c.shown(x)-x.limit), x.kept))
		summary = fmt.Sprintf("What %s leaves of the %s daily cap across all rooms is used up. Raise it?", x.kept, dollars(c.shown(x)))
	}
	if goal {
		left := 0
		for _, t := range s.tasks {
			if t.goal == s.goal.id && t.state != pb.TaskState_TASK_STATE_DONE && t.state != pb.TaskState_TASK_STATE_DROPPED {
				left++
			}
		}
		facts = append(facts, plural(left, "task")+" left")
	}
	_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
		ApprovalId: id, Gate: pb.Gate_GATE_SPEND_PAST_BUDGET, Cost: &pb.Money{Micros: some}, Options: options, Evidence: append(facts, waits),
		Summary: summary}}})
	return err
}

func has(x *spendCap) string {
	if x.scope == everyRoom {
		return x.who + " have"
	}
	return x.who + " has"
}

// shown is a limit as the person set it, without what is kept for another room.
func (c *Crew) shown(x *spendCap) int64 {
	if x.scope == everyRoom {
		return c.Governor.limit()
	}
	return x.limit
}

// warn tells the person, once, about each limit that is close.
func (c *Crew) warn(ctx context.Context, s *state) error {
	scopes := []string{everyRoom, thisRoom}
	if s.goalNow() != "" {
		scopes = append(scopes, ofGoal+s.goal.id)
	}
	for _, id := range s.order {
		scopes = append(scopes, ofAgent+id)
	}
	for _, scope := range scopes {
		x := c.capOf(s, scope)
		if x == nil || x.reached() || float64(x.spent) < nearly*float64(x.limit) {
			continue
		}
		key := c.key(x)
		if s.warned[key] || (scope == everyRoom && !c.Governor.first("near "+key)) {
			continue
		}
		s.warned[key] = true // before the event comes back
		what := map[bool]string{true: "budget", false: "daily cap"}[strings.HasPrefix(scope, ofGoal)]
		if strings.HasPrefix(scope, ofAgent) {
			what = "daily budget"
		}
		text := fmt.Sprintf("%s spent %s of %s %s %s.", has(x), dollars(x.spent), x.its, dollars(c.shown(x)), what)
		if x.kept != "" {
			text += fmt.Sprintf(" The last %s is kept for %s, which goes first.", dollars(c.shown(x)-x.limit), x.kept)
		}
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_CapNear{CapNear: &pb.CapNear{
			Key: key, Limit: &pb.Money{Micros: x.limit}, Spent: &pb.Money{Micros: x.spent},
			Text: text}}}); err != nil {
			return err
		}
	}
	return nil
}

// raise carries out the person's answers to the cards.
func (c *Crew) raise(ctx context.Context, answers []*pb.ApprovalAnswered) error {
	for _, x := range answers {
		i := slices.IndexFunc(c.now.approvals, func(a *approval) bool { return a.id == x.ApprovalId })
		scope, limit, day, ok := cardOf(x.ApprovalId)
		if i < 0 || !ok || c.now.approvals[i].by != daemon || c.now.approvals[i].done {
			continue
		}
		if x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY && !c.late[x.ApprovalId] {
			if err := c.say(ctx, daemon, "", c.whoSpent(scope)); err != nil {
				return err
			}
		}
		if !opens(c.now.approvals[i], x) {
			continue
		}
		choice := int32(0)
		if x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION {
			choice = x.ChosenOption
		}
		to, more := raises(limit)
		if choice == 1 {
			to = more
		}
		what, err := "", error(nil)
		if goal, ok := strings.CutPrefix(scope, ofGoal); ok {
			err = c.raiseGoal(ctx, goal, to) // the event says it
		} else {
			what, err = c.raiseDaily(ctx, scope, to, choice == 2, day == time.Now().Format(time.DateOnly))
		}
		if err != nil {
			return err
		}
		c.now.approvals[i].done = true
		if what == "" {
			continue
		}
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_GateExecuted{GateExecuted: &pb.GateExecuted{
			ApprovalId: x.ApprovalId, Gate: pb.Gate_GATE_SPEND_PAST_BUDGET, Result: what}}}); err != nil {
			return err
		}
	}
	return nil
}

func (c *Crew) raiseGoal(ctx context.Context, goal string, to int64) error {
	g := c.now.goals[goal]
	if g == nil || to <= g.budget {
		return nil
	}
	g.budget = to // so that work can go on before the event comes back
	_, err := c.room.Append(ctx, &pb.Event{ActorId: person, Body: &pb.Event_GoalBudgetChanged{GoalBudgetChanged: &pb.GoalBudgetChanged{
		GoalId: goal, Budget: &pb.Money{Micros: to}}}})
	return err
}

func (c *Crew) raiseDaily(ctx context.Context, scope string, to int64, always, today bool) (string, error) {
	s := c.now
	x := c.capOf(s, scope)
	if x == nil || (!always && !today) {
		return "", nil
	}
	whose := map[string]string{everyRoom: "the daily cap across all rooms", thisRoom: "the room's daily cap"}[scope]
	if whose == "" {
		whose = x.who + "'s daily budget"
	}
	if !always {
		ev := &pb.DailyCapLifted{Scope: scope, Limit: &pb.Money{Micros: to}}
		got, err := c.room.Append(ctx, &pb.Event{ActorId: person, Body: &pb.Event_DailyCapLifted{DailyCapLifted: ev}})
		if err == nil {
			c.now.apply(got) // before it comes back; twice is harmless
			c.liftAll(got)
		}
		return fmt.Sprintf("raised %s to %s for today", whose, dollars(to)), err
	}
	done := fmt.Sprintf("raised %s to %s from now on", whose, dollars(to))
	var ev *pb.Event
	switch scope {
	case everyRoom:
		if c.Governor.SetCap == nil {
			return "", nil
		}
		if err := c.Governor.SetCap(to); err != nil {
			return "", err
		}
		return done, nil
	case thisRoom:
		set := proto.CloneOf(s.settings)
		set.DailyCap = &pb.Money{Micros: to}
		ev = &pb.Event{ActorId: person, Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: set}}}
	default:
		id := strings.TrimPrefix(scope, ofAgent)
		cfg := proto.CloneOf(s.members[id].cfg)
		cfg.Budget = &pb.Money{Micros: to}
		ev = &pb.Event{ActorId: person, Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: id, Config: cfg}}}
	}
	got, err := c.room.Append(ctx, ev)
	if err == nil {
		c.now.apply(got)
	}
	return done, err
}

// liftAll passes on a raise of the cap that the rooms share.
func (c *Crew) liftAll(ev *pb.Event) {
	if x := ev.GetDailyCapLifted(); x.GetScope() == everyRoom {
		c.Governor.lift(today0(ev.At.AsTime().Local()), x.Limit.GetMicros())
	}
}

// settle closes the cards whose limit doesn't hold anything back any more: it
// was raised elsewhere, or the day is over.
func (c *Crew) settle(ctx context.Context) error {
	for _, a := range c.now.approvals {
		scope, _, day, ok := cardOf(a.id)
		if !a.open || a.by != daemon || !ok {
			continue
		}
		over := day != time.Now().Format(time.DateOnly)
		if goal, ok := strings.CutPrefix(scope, ofGoal); ok {
			over = c.now.goalNow() != goal
		}
		if x := c.capOf(c.now, scope); !over && x != nil && x.reached() {
			continue
		}
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
			ApprovalId: a.id, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD, Note: "It isn't needed any more."}}}); err != nil {
			return err
		}
	}
	return nil
}

// whoSpent says where the money that a limit counts went.
func (c *Crew) whoSpent(scope string) string {
	s, day := c.now, today0(time.Now())
	if scope == everyRoom {
		return "Spent today, by room: " + c.Governor.byRoom() + "."
	}
	var parts []string
	if id, ok := strings.CutPrefix(scope, ofAgent); ok {
		for _, t := range s.tasks {
			var n int64
			for _, x := range s.spend {
				if x.task == t.id && s.root(x.who) == id && !x.at.Before(day) {
					n += x.micros
				}
			}
			if n > 0 {
				parts = append(parts, t.id+" "+dollars(n))
			}
		}
		parts = append(parts, dollars(s.spentSince(day, id))+" in all")
		return fmt.Sprintf("%s's spending today: %s.", s.nameOf(id), strings.Join(parts, ", "))
	}
	goal, isGoal := strings.CutPrefix(scope, ofGoal)
	for _, id := range s.order {
		var n int64
		for _, x := range s.spend {
			if s.root(x.who) == id && (isGoal && x.goal == goal || !isGoal && !x.at.Before(day)) {
				n += x.micros
			}
		}
		if n > 0 {
			parts = append(parts, s.nameOf(id)+" "+dollars(n))
		}
	}
	return map[bool]string{true: "Spent on this goal: ", false: "Spent today: "}[isGoal] + strings.Join(parts, ", ") + "."
}
