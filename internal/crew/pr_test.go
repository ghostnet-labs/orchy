package crew

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func propose(id, title string) model.Step {
	return model.Calls(id, "request_pr", map[string]any{"task": "T-1", "title": title, "body": "## Why\nIt's needed.", "check": "./check_pr.sh"})
}

// finishedTask plays T-1 to done and leaves Morgan's script to propose it.
func finishedTask(t *testing.T, b *bench, morgan ...model.Step) *scene {
	b.github, b.runs = "o/r", []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn}
	rowan := model.NewFake(model.Calls("1", "verdict", map[string]any{"task": "T-1", "result": "pass", "summary": "It works.", "check": "make test: ok"}),
		model.Calls("2", noReply, map[string]any{"why": "-"}))
	return workshop(t, b, model.NewFake(morgan...), rowan, 5, "kai: parse")
}

func card(ev *pb.Event) bool     { return ev.GetApprovalRequested().GetPullRequest() != nil }
func executed(ev *pb.Event) bool { return ev.GetGateExecuted() != nil }

func (s *scene) answer(card *pb.Event, a pb.ApprovalAnswer, option int32) {
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
		ApprovalId: card.GetApprovalRequested().ApprovalId, Answer: a, ChosenOption: option}}})
}

func TestAnApprovedPullRequestOpensAsItWasShown(t *testing.T) {
	b := &bench{open: func() (string, string, error) { return "https://x/pull/7", "", nil }}
	s := finishedTask(t, b, propose("1", "no type"), propose("2", "feat: parse"), propose("3", "feat: again"), model.Says("It's with you."), model.Says("Landed."), model.Says("Still here."))
	ev := s.until("the card", 1, card)
	s.until("Morgan", 1, said("morgan", "It's with you."))
	x := ev.GetApprovalRequested()
	if x.Gate != pb.Gate_GATE_OPEN_PR || x.PullRequest.Title != "feat: parse" || x.PullRequest.Body != "## Why\nIt's needed." || !strings.Contains(strings.Join(x.Evidence, "|"), "It works.") {
		t.Errorf("the card: %v", x)
	}
	if !strings.Contains(b.checks[1], `PR_BODY='## Why`+"\n"+`It'\''s needed.'`) || !strings.Contains(b.checks[1], "PR_BASE='origin/main'") {
		t.Errorf("checked with %s", b.checks[1])
	}
	results := s.fake.Calls()[3].Messages
	for i, want := range map[int]string{2: "FAIL: TestX", 6: "already has a card"} {
		if got := results[i].ToolResults[0].Content; !strings.Contains(got, want) {
			t.Errorf("Morgan was told %q, not %q", got, want)
		}
	}
	if len(b.opened) != 0 {
		t.Fatal("it opened without an answer")
	}
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	if g := s.until("the result", 1, executed).GetGateExecuted(); g.Failed || g.Url != "https://x/pull/7" {
		t.Errorf("the result: %v", g)
	}
	s.until("Morgan's word", 1, said("morgan", "Landed."))
	if want := []string{"orchy/t-1-parse abc feat: parse merge=true"}; !reflect.DeepEqual(b.opened, want) {
		t.Errorf("opened %q", b.opened)
	}
	if n := len(s.fake.Calls()); n != 5 {
		t.Errorf("Morgan was called %d times; once for the answer and its result is enough", n)
	}
	s.stop() // and starting again opens nothing twice
	s.start()
	s.write("there?")
	s.until("Morgan after the restart", 1, said("morgan", "Still here."))
	s.stop()
	if len(b.opened) != 1 {
		t.Errorf("opened %q", b.opened)
	}
}

// Saying yes in advance takes the place of the card only for work a Reviewer
// passed with checks that all ran clean, and only while it stands.
func TestAPullRequestApprovedInAdvanceOpensByItselfOnlyIfReviewAndChecksPass(t *testing.T) {
	yes := &pb.Event{Body: &pb.Event_PullRequestsApproved{PullRequestsApproved: &pb.PullRequestsApproved{GoalId: "g1"}}}
	no := &pb.Event{Body: &pb.Event_PullRequestsApproved{PullRequestsApproved: &pb.PullRequestsApproved{GoalId: "g1", Off: true}}}
	for _, c := range []struct {
		name, who string
		said      []*pb.Event
		checks    []string // the bench passes what has "feat: " in it
		opens     bool
	}{
		{"approved", person, []*pb.Event{yes}, []string{"test feat: "}, true},
		{"not approved", person, nil, []string{"test feat: "}, false},
		{"taken back", person, []*pb.Event{yes, no}, []string{"test feat: "}, false},
		{"by an agent", "morgan", []*pb.Event{yes}, []string{"test feat: "}, false},
		{"a check failed", person, []*pb.Event{yes}, []string{"test", "lint feat: "}, false},
		{"nothing was checked", person, []*pb.Event{yes}, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := &bench{github: "o/r", runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn},
				open: func() (string, string, error) { return "https://x/pull/7", "", nil }}
			var steps []model.Step
			for i, x := range c.checks {
				steps = append(steps, model.Calls(fmt.Sprint("c", i), "run_check", map[string]any{"task": "T-1", "command": x}))
			}
			steps = append(steps, model.Calls("v", "verdict", map[string]any{"task": "T-1", "result": "pass", "summary": "It works.", "check": "ok"}), model.Calls("n", noReply, map[string]any{"why": "-"}))
			s := workshop(t, b, model.NewFake(propose("1", "feat: parse"), model.Says("Asked."), model.Says("More."), model.Says("More.")), model.NewFake(steps...), 5)
			for _, ev := range c.said {
				s.add(c.who, ev)
			}
			s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "parse", OwnerId: "kai",
				Contract: &pb.Contract{Criteria: []string{"tests pass"}, Estimate: &pb.Estimate{Minutes: 20}}}}})
			ev := s.until("the proposal", 1, card)
			if got := ev.GetApprovalRequested().InAdvance; got != c.opens {
				t.Fatalf("in advance: %v", got)
			}
			if !c.opens {
				s.until("Morgan", 1, said("morgan", "Asked."))
				s.stop()
				if len(b.opened) != 0 {
					t.Errorf("opened %q", b.opened)
				}
				return
			}
			s.until("the result", 1, executed)
			if want := []string{"orchy/t-1-parse abc feat: parse merge=false"}; !reflect.DeepEqual(b.opened, want) {
				t.Errorf("opened %q", b.opened)
			}
		})
	}
}

func TestHoldingOrAskingWhyOpensNothingAndWithoutMergingIsRespected(t *testing.T) {
	b := &bench{open: func() (string, string, error) { return "https://x/pull/7", "", nil }}
	s := finishedTask(t, b, propose("1", "feat: parse"), model.Says("Asked."), model.Says("Because."), model.Says("Held."), propose("2", "feat: parse"), model.Says("Again."), model.Says("Open."))
	ev := s.until("the card", 1, card)
	s.until("Morgan", 1, said("morgan", "Asked."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY, 0)
	s.until("why", 1, said("morgan", "Because."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD, 0)
	s.until("the hold", 1, said("morgan", "Held."))
	if len(b.opened) != 0 {
		t.Fatalf("opened %q", b.opened)
	}
	s.write("go on then")
	ev = s.until("the second card", 2, card)
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION, 1)
	s.until("the result", 1, executed)
	if len(b.opened) != 1 || !strings.HasSuffix(b.opened[0], "merge=false") {
		t.Errorf("opened %q", b.opened)
	}
}

func TestAPullRequestThatFailsGoesBackAndOneCutOffIsTakenUpAgain(t *testing.T) {
	stuck, tries := make(chan struct{}), 0
	var s *scene
	b := &bench{}
	b.open = func() (string, string, error) {
		if tries++; tries == 1 { // orchyd stops in the middle
			close(stuck)
			<-s.ctx.Done()
			return "", "", s.ctx.Err()
		}
		return "", "", errors.New("the push was refused: private term")
	}
	s = finishedTask(t, b, propose("1", "feat: parse"), model.Says("Asked."), model.Says("I'll have it fixed."))
	ev := s.until("the card", 1, card)
	s.until("Morgan", 1, said("morgan", "Asked."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	<-stuck
	s.stop()
	s.start()
	if g := s.until("the failure", 1, executed).GetGateExecuted(); !g.Failed || !strings.Contains(g.Result, "private term") {
		t.Errorf("the result: %v", g)
	}
	s.until("Morgan", 1, said("morgan", "I'll have it fixed."))
	if tries != 2 {
		t.Errorf("tried %d times", tries)
	}
}
