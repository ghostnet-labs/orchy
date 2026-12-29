package crew

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func goalIs(id string, st pb.GoalState) func(*pb.Event) bool {
	return func(ev *pb.Event) bool {
		x := ev.GetGoalStateChanged()
		return x.GetState() == st && (id == "" || x.GoalId == id)
	}
}

func queued(id, text string) *pb.Event {
	return &pb.Event{Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: id, Text: text}}}
}

func TestTheNextOnTheQueueStartsWhenAGoalEnds(t *testing.T) {
	s := play(t, 20,
		model.Calls("1", "start_goal", map[string]any{"title": "first", "item": "Q-1", "budget_usd": 3}), model.Says("Started."),
		model.Calls("2", "finish_goal", map[string]any{"state": "finished", "reason": "done"}), model.Says("First is done."),
		model.Calls("3", "start_goal", map[string]any{"title": "second", "item": "Q-2", "budget_usd": 3}), model.Says("On to the second."))
	s.add(person, queued("Q-1", "the first thing"))
	s.until("the first", 1, said("morgan", "Started."))
	if got := s.fake.Calls()[0].Messages[0].Text; !strings.Contains(got, "Nothing is active, so start it") {
		t.Errorf("Morgan woke to:\n%s", got)
	}
	s.add("rowan", queued("Q-2", "the second thing"))
	s.write("close the first")
	s.until("the second", 1, said("morgan", "On to the second."))
	if st := fold(s.events()); st.goal.title != "second" || len(st.queue) != 0 {
		t.Errorf("goal %v, queue %v", st.goal, st.queue)
	}
}

func TestUrgentWorkSetsTheGoalAsideAndItIsTakenUpAgain(t *testing.T) {
	stopped := make(chan struct{})
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(ctx context.Context, _ *bench, _ hands.Job) (hands.Event, error) {
			<-ctx.Done()
			close(stopped)
			return hands.Event{Stopped: true}, nil
		}, handsIn}}
	s := workshop(t, b, model.NewFake(
		model.Calls("1", "start_goal", map[string]any{"title": "the fire", "item": "Q-1", "budget_usd": 1}), model.Says("On it."),
		model.Calls("2", "finish_goal", map[string]any{"state": "finished", "reason": "out"}), model.Says("Out."),
		model.Says("T-1 is in.")), nil, 5, "kai: parse")
	b.count(s.ctx, 1)
	s.add("rowan", queued("Q-1", "put out the fire"))
	s.add(person, &pb.Event{Body: &pb.Event_QueueItemMarkedUrgent{QueueItemMarkedUrgent: &pb.QueueItemMarkedUrgent{ItemId: "Q-1"}}})
	s.until("the goal set aside", 1, goalIs("g1", pb.GoalState_GOAL_STATE_PAUSED))
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Kai kept working")
	}
	ev := s.until("T-1 back on the board", 1, became("T-1", pb.TaskState_TASK_STATE_TODO))
	if !strings.Contains(ev.GetTaskStateChanged().Reason, "urgent") || b.saved != 1 {
		t.Errorf("%v, saved %d", ev, b.saved)
	}
	s.until("Morgan", 1, said("morgan", "On it."))
	if n := b.count(s.ctx, 1); n != 1 {
		for _, l := range fold(s.events()).talk {
			t.Log(l.text)
		}
		t.Errorf("Kai started %d runs while the goal was set aside", n)
	}
	s.write("is it out?")
	s.until("the goal taken up again", 1, goalIs("g1", pb.GoalState_GOAL_STATE_ACTIVE))
	s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
	if st := fold(s.events()); st.tasks[0].sent != 0 {
		t.Error("being set aside counted as sent back")
	}
}

func TestThePersonsQueueIsInTheirOrder(t *testing.T) {
	var evs []*pb.Event
	add := func(ev *pb.Event) { ev.ActorId = person; evs = append(evs, ev) }
	add(queued("a", "A"))
	add(queued("b", "B"))
	c := queued("c", "C")
	c.GetQueueItemAdded().Position = 1
	add(c)
	add(&pb.Event{Body: &pb.Event_QueueReordered{QueueReordered: &pb.QueueReordered{ItemIds: []string{"b", "c", "a"}}}})
	add(&pb.Event{Body: &pb.Event_QueueItemEdited{QueueItemEdited: &pb.QueueItemEdited{ItemId: "c", Text: "C2"}}})
	add(&pb.Event{Body: &pb.Event_QueueItemCancelled{QueueItemCancelled: &pb.QueueItemCancelled{ItemId: "b"}}})
	add(&pb.Event{Body: &pb.Event_QueueItemMarkedUrgent{QueueItemMarkedUrgent: &pb.QueueItemMarkedUrgent{ItemId: "a"}}})
	q := fold(evs).queue
	if len(q) != 2 || q[0].ID != "a" || !q[0].Urgent || q[1].Text != "C2" {
		t.Errorf("%v %v", q[0], q[1])
	}
}

func TestATechLeadPlansWhatTheDirectorCreates(t *testing.T) {
	quinn := model.NewFake(
		model.Calls("1", "write_contract", map[string]any{"task": "T-1", "criteria": []string{"tests pass"}, "files": []string{"b.go"}, "minutes": 10, "tokens": 5000}), model.Calls("2", noReply, map[string]any{"why": "-"}),
		model.Calls("3", "approve_file", map[string]any{"task": "T-1", "path": "a.go", "reason": "the parser lives there"}), model.Calls("4", noReply, map[string]any{"why": "-"}))
	var refused error
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
			_, refused = b.office.Use(ctx, j.Run, toolCall("finish_task", `{"summary":"Done.","check":"ok"}`))
			if _, err := b.office.Use(ctx, j.Run, toolCall("request_file", `{"path":"a.go","why":"the parser"}`)); err != nil {
				return hands.Event{}, err
			}
			for told := 0; told == 0 && ctx.Err() == nil; time.Sleep(time.Millisecond) {
				b.mu.Lock()
				told = len(b.steers)
				b.mu.Unlock()
			}
			return handsIn(ctx, b, j)
		}}}
	s := workshop(t, b, model.NewFake(model.Says("It's in.")), quinn, 5)
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "rowan", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_OPENAI, Model: "x"}}}})
	s.add("morgan", &pb.Event{TaskId: "T-1", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", OwnerId: "kai", Title: "parse"}}})
	s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
	if refused == nil || !strings.Contains(refused.Error(), "a.go") {
		t.Errorf("a file outside the plan was handed in: %v", refused)
	}
	if !strings.Contains(b.jobs[0].Prompt, "Files you may change: b.go") {
		t.Errorf("Kai was told:\n%s", b.jobs[0].Prompt)
	}
	for _, x := range toolsFor(&member{cfg: &pb.MemberConfig{Role: pb.Role_ROLE_TECH_LEAD}}, false) {
		if x.Name == "start_goal" || x.Name == "verdict" || x.Name == "request_pr" {
			t.Errorf("the Tech Lead has %s", x.Name)
		}
	}
}

func TestTheDirectorChoosesWhatTheTechLeadPlans(t *testing.T) {
	task := func(title string, more map[string]any) map[string]any {
		more["title"], more["owner"] = title, "Morgan"
		return more
	}
	morgan := model.NewFake(
		model.Calls("1", "create_task", task("neither", map[string]any{})),
		model.Calls("2", "create_task", task("easy", map[string]any{"criteria": []string{"tests pass"}, "files": []string{"a.go"}, "minutes": 5, "tokens": 5000})),
		model.Calls("3", "create_task", task("hard", map[string]any{"lead_plans": "two formats have to agree"})),
		model.Says("Both are made."))
	quinn := model.NewFake(model.Says("Reading."))
	s := workshop(t, &bench{}, morgan, quinn, 5)
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "rowan", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_OPENAI, Model: "x"}}}})
	s.write("go")
	s.until("Morgan", 1, said("morgan", "Both are made."))
	s.until("Quinn", 1, said("rowan", "Reading."))
	st := fold(s.events())
	if len(st.tasks) != 2 || st.leadPlanned(st.tasks[0]) || !st.leadPlanned(st.tasks[1]) {
		t.Fatalf("%d tasks", len(st.tasks))
	}
	if st.plannerOf(st.tasks[0]).id != "morgan" || st.plannerOf(st.tasks[1]).id != "rowan" {
		t.Error("questions go to someone who didn't plan it")
	}
	if n := len(quinn.Calls()); n != 1 {
		t.Errorf("Quinn woke %d times", n)
	}
	if got := quinn.Calls()[0].Messages[0].Text; !strings.Contains(got, "two formats have to agree") {
		t.Errorf("Quinn wasn't told why:\n%s", got)
	}
}

func TestNoticedThingsAreListedOnceAndSettled(t *testing.T) {
	s := play(t, 20,
		model.Calls("1", "notice", map[string]any{"what": "a typo", "where": "a.go"}),
		model.Calls("2", "notice", map[string]any{"what": "A typo", "where": "a.go"}),
		model.Says("Noted."))
	s.write("look around")
	s.until("Morgan", 1, said("morgan", "Noted."))
	st := fold(s.events())
	if len(st.notices) != 1 {
		t.Fatalf("%d on the list", len(st.notices))
	}
	s.add(person, &pb.Event{Body: &pb.Event_NoticeDismissed{NoticeDismissed: &pb.NoticeDismissed{NoticeId: st.notices[0].id}}})
	if st := fold(s.events()); len(st.notices) != 0 {
		t.Error("it is still there")
	}
}

func TestAPromotedNoticeIsHandedOverInFull(t *testing.T) {
	s := play(t, 20,
		model.Calls("1", "create_task", map[string]any{"title": "fix the typo", "owner": "Morgan", "notice": "N-1", "criteria": []string{"it is spelled right"}, "minutes": 1, "tokens": 1000}),
		model.Says("On it."))
	s.add("morgan", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", Title: "tidy up", Budget: micros(5)}}})
	s.add("kai", &pb.Event{Body: &pb.Event_NoticeAdded{NoticeAdded: &pb.NoticeAdded{NoticeId: "N-1", What: "a typo", Where: "a.go"}}})
	s.add(person, &pb.Event{Body: &pb.Event_NoticePromoted{NoticePromoted: &pb.NoticePromoted{NoticeId: "N-1"}}})
	s.until("Morgan", 1, said("morgan", "On it."))
	if got := s.fake.Calls()[0].Messages[0].Text; !strings.Contains(got, "[N-1] a typo (a.go)") {
		t.Errorf("Morgan woke to:\n%s", got)
	}
	if st := fold(s.events()); len(st.notices) != 0 || len(st.tasks) != 1 {
		t.Errorf("%d still on the list, and %d tasks", len(st.notices), len(st.tasks))
	}
}

func TestASteerGoesToWhoeverPlansTheTask(t *testing.T) {
	quinn := model.NewFake(model.Says("Changed."))
	s := workshop(t, &bench{}, model.NewFake(model.Says("Green it is.")), quinn, 5)
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "rowan", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_OPENAI, Model: "x"}}}})
	s.add("morgan", &pb.Event{TaskId: "T-1", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", OwnerId: "morgan", Title: "paint", Contract: &pb.Contract{Criteria: []string{"red"}}}}})
	steer := func(text string) {
		s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_STEER, Text: text}}})
	}
	steer("make it green")
	s.until("Morgan", 1, said("morgan", "Green it is."))
	s.add("rowan", &pb.Event{TaskId: "T-1", Body: &pb.Event_TaskContractSet{TaskContractSet: &pb.TaskContractSet{TaskId: "T-1", Contract: &pb.Contract{Criteria: []string{"green"}}}}})
	steer("make it blue")
	s.until("Quinn", 1, said("rowan", "Changed."))
	if got := quinn.Calls()[0].Messages[0].Text; !strings.Contains(got, "write_contract") || !strings.Contains(got, "make it blue") {
		t.Errorf("Quinn woke to:\n%s", got)
	}
}

func TestAMembersOwnInstructionsAndTools(t *testing.T) {
	s := play(t, 20, model.Calls("1", "notice", map[string]any{"what": "a", "where": "b"}), model.Says("Yes."))
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "morgan", Config: &pb.MemberConfig{Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR,
		Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5", Instructions: "Answer in French.", Tools: []string{"note"}}}}})
	s.write("hello?")
	s.until("Morgan", 1, said("morgan", "Yes."))
	req := s.fake.Calls()[0]
	if !strings.Contains(req.System, "Answer in French.") || len(req.Tools) != 2 {
		t.Errorf("%d tools, and told: …%s", len(req.Tools), req.System[max(0, len(req.System)-200):])
	}
	if st := fold(s.events()); len(st.notices) != 0 {
		t.Error("it used a tool it doesn't have")
	}
}

func TestAGoalSetAsideKeepsItsMachine(t *testing.T) {
	a, b, c := &goal{id: "a", state: pb.GoalState_GOAL_STATE_PAUSED}, &goal{id: "b"}, &goal{id: "c"}
	s := &state{goals: map[string]*goal{"a": a, "b": b, "c": c}}
	if !s.cleanFor(&task{goal: "a"}) {
		t.Error("the first goal didn't start clean")
	}
	s.vmGoal = "a"
	if s.cleanFor(&task{goal: "b"}) || s.cleanFor(&task{goal: "a"}) {
		t.Error("urgent work, or going back, threw the first goal's machine away")
	}
	a.state = pb.GoalState_GOAL_STATE_FINISHED
	if !s.cleanFor(&task{goal: "c"}) {
		t.Error("the next goal didn't start clean")
	}
}

func TestAQueueItemWaitsForAnotherRoomsGoal(t *testing.T) {
	state := make(chan pb.GoalState, 1)
	state <- pb.GoalState_GOAL_STATE_ACTIVE
	s := play(t, 20,
		model.Calls("1", "wait_for_room", map[string]any{"item": "Q-1", "where": "api"}), model.Calls("2", "start_goal", map[string]any{"title": "early", "item": "Q-1", "budget_usd": 1}), model.Says("It waits."),
		model.Calls("3", "start_goal", map[string]any{"title": "the client", "item": "Q-1", "budget_usd": 1}), model.Says("Started."))
	s.stop()
	s.begin = func(ctx context.Context) error {
		c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
		c.every = 5 * time.Millisecond
		c.Elsewhere = func(_ context.Context, room, goal string) (*pb.QueueItemHeld, pb.GoalState, error) {
			st := <-state
			state <- st
			return &pb.QueueItemHeld{RoomId: "api", RoomName: "api", GoalId: "g9", GoalTitle: "the API"}, st, nil
		}
		return c.Run(ctx)
	}
	s.start()
	s.add(person, queued("Q-1", "the client, once the API room is done"))
	s.until("Morgan", 1, said("morgan", "It waits."))
	time.Sleep(50 * time.Millisecond)
	if st := fold(s.events()); st.goal != nil || st.queue.Next() != nil {
		t.Fatal("it started without waiting")
	}
	<-state
	state <- pb.GoalState_GOAL_STATE_FINISHED
	s.until("the client starting", 1, said("morgan", "Started."))
	if st := fold(s.events()); st.goal.title != "the client" || len(st.queue) != 0 {
		t.Errorf("goal %v, queue %v", st.goal, st.queue)
	}
}

func TestAPersonHandsATaskOverAndGivesItTime(t *testing.T) {
	stopped := make(chan struct{})
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(ctx context.Context, _ *bench, _ hands.Job) (hands.Event, error) {
			<-ctx.Done()
			close(stopped)
			return hands.Event{Stopped: true}, nil
		}, handsIn}}
	s := workshop(t, b, model.NewFake(model.Says("T-1 is in.")), nil, 5, "kai: parse")
	s.add(person, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "zed", Config: &pb.MemberConfig{
		Name: "Zed", Role: pb.Role_ROLE_ENGINEER, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5"}}}})
	b.count(s.ctx, 1)
	if _, err := HandOver(s.events(), "T-1", "morgan"); err == nil {
		t.Error("a Director took an Engineer's task")
	}
	do := func(evs []*pb.Event, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			s.add(ev.ActorId, ev)
		}
	}
	do(GiveTime(s.events(), "T-1", 45))
	if st := fold(s.events()); st.tasks[0].contract.Estimate.Minutes != 45 || len(st.tasks[0].contract.Criteria) != 1 {
		t.Errorf("after more time: %v", st.tasks[0].contract)
	}
	do(HandOver(s.events(), "T-1", "zed"))
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Kai kept working")
	}
	if ev := s.until("T-1 back on the board", 1, became("T-1", pb.TaskState_TASK_STATE_TODO)); !strings.Contains(ev.GetTaskStateChanged().Reason, "Zed") {
		t.Errorf("%v", ev)
	}
	if ev := s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW)); ev.ActorId != "zed" {
		t.Errorf("%s handed it in", ev.ActorId)
	}
	if _, err := GiveTime(s.events(), "T-1", 60); err == nil {
		t.Error("time for work that is over")
	}
}

func TestAPlainMessageIsTheDirectorsToSort(t *testing.T) {
	s := workshop(t, &bench{}, model.NewFake(model.Says("Hello."), model.Says("Quinn has it."), model.Says("Queued.")), model.NewFake(), 5)
	say := func(kind pb.MessageKind, text string) {
		s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: kind, Text: text}}})
	}
	wakes := func(n int) string { return s.fake.Calls()[n].Messages[0].Text }
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "rowan", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_OPENAI, Model: "x"}}}})
	s.add("morgan", &pb.Event{TaskId: "T-1", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", OwnerId: "morgan", Title: "paint", Contract: &pb.Contract{Criteria: []string{"red"}}}}})
	say(pb.MessageKind_MESSAGE_KIND_CHAT, "make it green")
	s.until("Morgan", 1, said("morgan", "Hello."))
	if got := wakes(0); !strings.Contains(got, "Sort it yourself") || !strings.Contains(got, "write_contract") || !strings.Contains(got, "add_to_queue") {
		t.Errorf("Morgan woke to:\n%s", got)
	}
	s.add("rowan", &pb.Event{TaskId: "T-1", Body: &pb.Event_TaskContractSet{TaskContractSet: &pb.TaskContractSet{TaskId: "T-1", Contract: &pb.Contract{Criteria: []string{"green"}}}}})
	say(pb.MessageKind_MESSAGE_KIND_CHAT, "make it blue")
	s.until("Morgan", 1, said("morgan", "Quinn has it."))
	if got := wakes(1); !strings.Contains(got, "pass it on to Quinn") || !strings.Contains(got, "@quinn") {
		t.Errorf("Morgan woke to:\n%s", got)
	}
	say(pb.MessageKind_MESSAGE_KIND_QUEUE, "a shed")
	s.until("Morgan", 1, said("morgan", "Queued."))
	if got := wakes(2); strings.Contains(got[strings.LastIndex(got, "a shed"):], "Sort it yourself") {
		t.Errorf("told to sort what the person already had:\n%s", got)
	}
}
