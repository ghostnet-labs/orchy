package crew

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// scene is a room with a Director and a Reviewer on a scripted provider.
type scene struct {
	t    *testing.T
	r    *room.Room
	fake *model.Fake
	ctx  context.Context
	stop func()
	// begin runs the crew; nil for one without a repository.
	begin func(context.Context) error
}

func play(t *testing.T, capUSD float64, steps ...model.Step) *scene {
	t.Helper()
	r, err := room.Open(filepath.Join(t.TempDir(), "r.sqlite"), "r")
	if err != nil {
		t.Fatal(err)
	}
	s := &scene{t: t, r: r, fake: model.NewFake(steps...)}
	t.Cleanup(func() { s.stop(); r.Close() })
	s.add(person, &pb.Event{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "test", Settings: &pb.RoomSettings{DailyCap: micros(capUSD), HopLimit: 4, PeerConsults: 2}}}})
	for id, role := range map[string]pb.Role{"morgan": pb.Role_ROLE_DIRECTOR, "rowan": pb.Role_ROLE_REVIEWER, "kai": pb.Role_ROLE_ENGINEER} {
		s.add(person, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
			Name: strings.ToUpper(id[:1]) + id[1:], Role: role, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5"}}}})
	}
	s.start()
	return s
}

// start runs the crew; stop ends it the way orchyd stopping does.
func (s *scene) start() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	over := make(chan struct{})
	s.ctx = ctx
	if s.begin == nil {
		s.begin = func(ctx context.Context) error {
			return New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil }).Run(ctx)
		}
	}
	go func() { s.begin(ctx); close(over) }()
	s.stop = func() { cancel(); <-over }
}

func (s *scene) add(who string, ev *pb.Event) {
	s.t.Helper()
	ev.ActorId = who
	if _, err := s.r.Append(context.Background(), ev); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scene) write(text string) {
	s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{MessageId: "m", Kind: pb.MessageKind_MESSAGE_KIND_ASK, Text: text}}})
}

func (s *scene) events() []*pb.Event {
	evs, err := s.r.Since(context.Background(), 0, -1)
	if err != nil {
		s.t.Fatal(err)
	}
	return evs
}

// last is the newest event's number, read once: another may come at any time.
func (s *scene) last() int64 {
	evs := s.events()
	return evs[len(evs)-1].Seq
}

// until waits for the n-th event that fits, and returns it.
func (s *scene) until(what string, n int, ok func(*pb.Event) bool) *pb.Event {
	s.t.Helper()
	for s.ctx.Err() == nil {
		seen := 0
		for _, ev := range s.events() {
			if ok(ev) {
				if seen++; seen == n {
					return ev
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, l := range fold(s.events()).talk {
		s.t.Log(l.text)
	}
	s.t.Fatalf("never saw %s", what)
	return nil
}

func said(who, text string) func(*pb.Event) bool {
	return func(ev *pb.Event) bool {
		return ev.ActorId == who && strings.Contains(ev.GetMessagePosted().GetText(), text) && ev.GetMessagePosted() != nil
	}
}

func finished(ev *pb.Event) bool { return ev.GetRunFinished() != nil }

func costs(step model.Step, usd float64) model.Step {
	step.Reply.Micros = micros(usd).Micros
	return step
}

func TestTheDirectorAnswersAndItsSpendIsRecorded(t *testing.T) {
	s := play(t, 20, costs(model.Says("On it."), 0.25))
	s.write("hello?")
	s.until("Morgan's reply", 1, said("morgan", "On it."))
	if fin := s.until("the run ending", 1, finished).GetRunFinished(); fin.Cost.Micros != 250_000 || fin.Result != pb.RunResult_RUN_RESULT_OK {
		t.Fatalf("run: %v", fin)
	}
	req := s.fake.Calls()[0]
	for _, want := range []string{"You are the Director", "never suggest it is under way"} {
		if !strings.Contains(req.System, want) {
			t.Errorf("the system prompt lacks %q", want)
		}
	}
	if !strings.Contains(req.Messages[0].Text, "hello?") || req.Effort != "medium" {
		t.Errorf("effort %q, context:\n%s", req.Effort, req.Messages[0].Text)
	}
}

func TestAGoalBecomesTasksAndAQuestionForThePerson(t *testing.T) {
	s := play(t, 20,
		model.Calls("1", "create_task", map[string]any{"title": "too soon", "owner": "kai", "criteria": []string{"x"}, "minutes": 5, "tokens": 100}),
		model.Calls("2", "start_goal", map[string]any{"title": "ship it", "budget_usd": 3}),
		model.Calls("3", "create_task", map[string]any{"title": "write it", "owner": "kai", "criteria": []string{"tests pass"}, "minutes": 20, "tokens": 50_000}),
		model.Calls("4", "request_approval", map[string]any{"question": "A or B?", "facts": []string{"A is simpler"}, "options": []string{"B", "A", "C"}, "recommended": 1}),
		model.Says("Planned; nothing can run yet."),
		model.Says("A it is."),
		model.Calls("5", "request_approval", map[string]any{"question": "Now?", "facts": []string{"-"}, "options": []string{"yes", "later"}, "recommended": 0}),
		model.Says("Asked."), model.Says("Later then."))
	s.write("ship it")
	card := s.until("the card", 1, func(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil }).GetApprovalRequested()
	s.until("the plan", 1, said("morgan", "Planned"))
	s.until("what Kai can't do", 1, said(daemon, "Kai can't start T-1: this room has no repository"))
	if r := s.fake.Calls()[1].Messages[2].ToolResults[0]; !r.IsError || !strings.Contains(r.Content, "no goal is active") {
		t.Errorf("a task before its goal gave %+v", r)
	}
	s.until("Morgan waiting", 1, func(ev *pb.Event) bool {
		return ev.GetMemberStateChanged().GetState() == pb.MemberState_MEMBER_STATE_WAITING_ON_YOU
	})
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
	s.until("Morgan acting on it", 1, said("morgan", "A it is."))
	calls := s.fake.Calls()
	if got := calls[len(calls)-1].Messages[0].Text; !strings.Contains(got, `approved "A" for: A or B?`) {
		t.Errorf("Morgan wasn't told the answer:\n%s", got)
	}
	s.write("and when?")
	card = s.until("the second card", 2, func(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil }).GetApprovalRequested()
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION, ChosenOption: 1}}})
	s.until("the other choice", 1, said("morgan", "Later then."))
	calls = s.fake.Calls()
	if got := calls[len(calls)-1].Messages[0].Text; !strings.Contains(got, `chose "later" for: Now?`) {
		t.Errorf("Morgan wasn't told the other choice:\n%s", got)
	}
}

func TestTheDailyCapStopsTheCrewUntilItIsRaised(t *testing.T) {
	s := play(t, 1, costs(model.Says("first"), 1), model.Says("second"))
	s.write("one")
	s.until("the first run", 1, finished)
	s.write("two")
	s.until("the cap card", 1, asks)
	if n := len(s.fake.Calls()); n != 1 {
		t.Fatalf("%d model calls; the cap allows 1", n)
	}
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(5)}}}})
	s.until("the held message answered", 1, said("morgan", "second"))
}

func TestTheCapHoldsInsideOneWake(t *testing.T) {
	steps := model.Repeat(costs(model.Calls("1", "search_history", map[string]any{"query": "x"}), 0.4), 12)
	s := play(t, 1, steps...)
	s.write("loop")
	if fin := s.until("the run ending", 1, finished).GetRunFinished(); fin.Result != pb.RunResult_RUN_RESULT_BUDGET_EXCEEDED || len(s.fake.Calls()) != 3 {
		t.Fatalf("%v after %d calls", fin, len(s.fake.Calls()))
	}
}

func TestAStuckWakeEnds(t *testing.T) {
	s := play(t, 20, model.Repeat(model.Calls("1", "search_history", map[string]any{"query": "x"}), 50)...)
	s.write("loop")
	s.until("the run failing", 1, func(ev *pb.Event) bool { return ev.GetRunFinished().GetResult() == pb.RunResult_RUN_RESULT_FAILED })
	if n := len(s.fake.Calls()); n != 12 {
		t.Fatalf("%d calls", n)
	}
}

func TestAgentsTalkingInCirclesAreStopped(t *testing.T) {
	var steps []model.Step
	for range 20 { // each mentions both, so whoever wakes wakes the other
		steps = append(steps, model.Says("@morgan @rowan what do you think?"))
	}
	s := play(t, 20, steps...)
	s.write("discuss")
	s.until("the stop", 1, said(daemon, "passed the limit of 4"))
	if n := len(s.fake.Calls()); n > 6 {
		t.Fatalf("%d calls before the limit of 4 took hold", n)
	}
}

func TestAConsultGoesThereAndBack(t *testing.T) {
	rowan := model.NewFake(
		model.Calls("1", "answer_consult", map[string]any{"consult": "C-1", "diagnosis": "yes", "confidence": "high"}),
		model.Calls("2", noReply, map[string]any{"why": "answered"}))
	s := workshop(t, &bench{}, model.NewFake(
		model.Calls("1", "ask_peer", map[string]any{"peer": "Rowan", "question": "is it safe?", "evidence": "it prints OK"}),
		model.Says("Asking Rowan."),
		model.Says("Rowan agrees.")), rowan, 5)
	s.write("is it safe?")
	s.until("the outcome", 1, said("morgan", "Rowan agrees."))
	if got := rowan.Calls()[0].Messages[0].Text; !strings.Contains(got, "it prints OK") {
		t.Errorf("Rowan didn't get the evidence:\n%s", got)
	}
}

func TestPauseHoldsAndStopEndsAWake(t *testing.T) {
	s := play(t, 20, model.Says("after the pause"), model.Hangs(time.Minute))
	s.add(person, &pb.Event{Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{}}})
	s.write("anyone?")
	time.Sleep(50 * time.Millisecond)
	if len(s.fake.Calls()) != 0 {
		t.Fatal("a paused room called a model")
	}
	s.add(person, &pb.Event{Body: &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}})
	s.until("the held reply", 1, said("morgan", "after the pause"))

	s.write("again")
	run := s.until("the second run", 2, func(ev *pb.Event) bool { return ev.GetRunStarted() != nil })
	s.add(person, &pb.Event{RunId: run.RunId, Body: &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{Reason: "stopped by you"}}})
	s.until("the stop", 1, func(ev *pb.Event) bool { return ev.GetRunFinished().GetResult() == pb.RunResult_RUN_RESULT_INTERRUPTED })
}

func TestAWakeCutOffByARestartStartsAgain(t *testing.T) {
	s := play(t, 20, model.Hangs(time.Minute), model.Says("here now"))
	s.write("@morgan are you there?")
	for len(s.fake.Calls()) == 0 {
		time.Sleep(time.Millisecond)
	}
	s.stop()
	s.start()
	s.until("the reply", 1, said("morgan", "here now"))
	if got := s.fake.Calls()[1].Messages[0].Text; !strings.Contains(got, "are you there?") {
		t.Errorf("the reason was lost:\n%s", got)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(s.fake.Calls()); n != 2 {
		t.Errorf("%d calls; want 2", n)
	}
}

func TestFailuresAreSaidOutLoud(t *testing.T) {
	s := play(t, 20, model.Fails(errors.New("Anthropic answered 529: overloaded")), model.Refuses())
	s.write("one")
	s.until("the failure", 1, said(daemon, "Morgan's turn ended early: Anthropic answered 529"))
	s.write("two")
	s.until("the refusal", 1, said(daemon, "declined"))
}

func TestToolsKeepToTheCallersRights(t *testing.T) {
	s := play(t, 20, model.Calls("1", "start_goal", map[string]any{"title": "mine", "budget_usd": 1}), model.Says("ok"),
		model.Calls("2", "start_goal", map[string]any{"title": "huge", "budget_usd": 500}), model.Says("ok"))
	s.write("@rowan start something")
	s.until("Rowan's refusal", 1, func(ev *pb.Event) bool { return ev.ActorId == "rowan" && ev.GetRunStep().GetFailed() })
	s.until("Rowan's run ending", 1, finished)
	for _, tool := range s.fake.Calls()[0].Tools {
		if tool.Name == "start_goal" {
			t.Error("a Reviewer was offered start_goal")
		}
	}
	s.write("@morgan start something huge")
	s.until("the cap refusal", 1, func(ev *pb.Event) bool { return strings.Contains(ev.GetRunStep().GetSummary(), "daily cap") })
}

func TestAnAgentsOwnBudgetHoldsOnlyThatAgent(t *testing.T) {
	s := play(t, 20, costs(model.Says("first"), 1), model.Says("rowan here"), model.Says("morgan again"))
	budget := func(usd float64) {
		s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "morgan", Config: &pb.MemberConfig{
			Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5", Budget: micros(usd)}}}})
	}
	budget(1)
	s.write("one")
	s.until("the first run", 1, finished)
	s.write("two")
	if card := s.until("the budget card", 1, asks).GetApprovalRequested(); !strings.HasPrefix(card.Summary, "Morgan has used up their own $1.00") {
		t.Errorf("card: %s", card.Summary)
	}
	s.write("@rowan and you?")
	s.until("Rowan, unaffected", 1, said("rowan", "rowan here"))
	budget(5)
	s.until("the held message answered", 1, said("morgan", "morgan again"))
}

func TestAGoalCostsWhatTheWholeCrewSpentOnIt(t *testing.T) {
	var evs []*pb.Event
	add := func(who, run, task string, ev *pb.Event) {
		ev.Seq, ev.ActorId, ev.RunId, ev.TaskId = int64(len(evs)+1), who, run, task
		evs = append(evs, ev)
	}
	begin := func(who, run, task string) {
		add(who, run, task, &pb.Event{Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{MemberId: who}}})
	}
	end := func(who, run, task string, usd float64) {
		add(who, run, task, &pb.Event{Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: micros(usd)}}})
	}
	begin("morgan", "chat", "")
	end("morgan", "chat", "", 10) // before the goal
	begin("morgan", "plan", "")
	add("morgan", "plan", "", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", Title: "ship", Budget: micros(9)}}})
	add("morgan", "plan", "T-1", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", OwnerId: "kai"}}})
	end("morgan", "plan", "", 1)
	begin("kai", "code", "T-1")
	end("kai", "code", "T-1", 2)
	begin("rowan", "review", "")
	end("rowan", "review", "", 3)
	c := &Crew{live: map[string]*live{"again": {who: "rowan", micros: 250_000}}} // a second review under way
	if got := c.goalCost(fold(evs), "g1"); got != 6_250_000 {
		t.Errorf("with the run under way the goal cost %s, not $6.25", dollars(got))
	}
	begin("morgan", "close", "")
	add("morgan", "close", "", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_FINISHED}}})
	end("morgan", "close", "", 0.5)
	begin("morgan", "later", "")
	end("morgan", "later", "", 10) // after it
	// A comment on its pull request, after it.
	about := fold(evs).goalFor([]string{"- pat commented on the pull request for T-1, on GitHub: rename it"})
	add("morgan", "comment", "", &pb.Event{Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{MemberId: "morgan", GoalId: about}}})
	end("morgan", "comment", "", 0.25)
	if got := fold(evs).goalSpent("g1"); got != 6_750_000 {
		t.Errorf("the goal cost %s, not $6.75", dollars(got))
	}
	add("morgan", "next", "", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g2"}}})
	for why, want := range map[string]string{"- Rowan passed T-1, a fix to its open pull request": "g1", "- The person wrote: hi": "g2"} {
		if got := fold(evs).goalFor([]string{why}); got != want {
			t.Errorf("%q is work for %s, not %s", why, got, want)
		}
	}
	if got := fold(evs).goalFor([]string{"- Rowan passed T-1", "- The person wrote: hi"}); got != "g2" {
		t.Errorf("mixed reasons are work for %s, not the active goal", got)
	}
}

func TestAnAgentOrchydKeepsStoppingUnderIsPaused(t *testing.T) {
	hang := model.Hangs(time.Minute)
	s := play(t, 20, hang, hang, hang, model.Says("back"))
	s.write("@morgan are you there?")
	for n := 1; n <= maxCuts; n++ {
		for len(s.fake.Calls()) < n {
			if s.ctx.Err() != nil {
				t.Fatalf("it wasn't woken for time %d", n)
			}
			time.Sleep(time.Millisecond)
		}
		s.stop()
		s.start()
	}
	s.until("orchyd saying so", 1, said(daemon, "cut off 3 times in a row"))
	time.Sleep(50 * time.Millisecond)
	if n := len(s.fake.Calls()); n != maxCuts {
		t.Fatalf("%d calls; want %d", n, maxCuts)
	}
	s.add(person, &pb.Event{Body: &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{MemberId: "morgan", State: pb.MemberState_MEMBER_STATE_IDLE}}})
	s.until("the reply once resumed", 1, said("morgan", "back"))
}

// A model that writes "no_reply" rather than calling it has nothing to say either.
func TestNoReplyIsNeverPosted(t *testing.T) {
	s := play(t, 5, model.Step{Reply: &model.Response{Stop: model.EndTurn, Text: "`no_reply`"}})
	s.write("thanks")
	s.until("the end", 1, finished)
	for _, ev := range s.events() {
		if ev.ActorId == "morgan" && ev.GetMessagePosted() != nil {
			t.Errorf("it posted %q", ev.GetMessagePosted().Text)
		}
	}
}
