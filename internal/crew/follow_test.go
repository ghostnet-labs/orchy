package crew

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

const link = "https://x/o/r/pull/7"

func saw(st pb.PullRequestState) func(*pb.Event) bool {
	return func(ev *pb.Event) bool { return ev.GetPullRequestChanged().GetState() == st }
}

// openPull plays T-1 to an open pull request whose goal is finished.
func openPull(t *testing.T, b *bench, rowan *model.Fake, morgan ...model.Step) *scene {
	b.github, b.open = "o/r", func() (string, string, error) { return link, "", nil }
	b.runs = []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn, handsIn}
	s := workshop(t, b, model.NewFake(append([]model.Step{propose("1", "feat: parse"),
		model.Calls("2", "finish_goal", map[string]any{"state": "finished", "reason": "done"}), model.Says("It's with you.")}, morgan...)...), rowan, 5, "kai: parse")
	ev := s.until("the card", 1, card)
	s.until("Morgan", 1, said("morgan", "It's with you."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	s.until("it opening", 1, executed)
	return s
}

func passes(id string) model.Step {
	return model.Calls(id, "verdict", map[string]any{"task": "T-1", "result": "pass", "summary": "It works.", "check": "make test: ok"})
}

func TestACheckThatReallyFailsIsFixedReviewedAndPushed(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{why: map[string]hands.Failure{"tests": {Log: "not ok 2 - parses an empty file"}}}
	s := openPull(t, b, model.NewFake(passes("1"), quiet, passes("2"), quiet),
		propose("3", "feat: parse, fixed"), model.Says("A fix is ready."))
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Auto: true, Checks: 2, Pending: 1, Failed: []hands.Failure{{Name: "tests", Run: 9}}})
	time.Sleep(50 * time.Millisecond)
	for _, ev := range s.events() {
		if ev.GetPullRequestChanged() != nil {
			t.Fatal("it acted before the other checks were in")
		}
	}
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Auto: true, Checks: 2, Failed: []hands.Failure{{Name: "tests", Run: 9}}})

	s.until("the failure", 1, saw(pb.PullRequestState_PULL_REQUEST_STATE_FAILED))
	ev := s.until("the push card", 2, card)
	x := ev.GetApprovalRequested()
	if x.Gate != pb.Gate_GATE_PUSH || x.PullRequest.Url != link || x.PullRequest.Replaces != "abc" || x.PullRequest.Commit != "def" {
		t.Errorf("the card: %v", x)
	}
	if b.count(s.ctx, 2); !strings.Contains(b.jobs[1].Prompt, "not ok 2 - parses an empty file") || !strings.Contains(b.jobs[1].Prompt, link) {
		t.Errorf("Kai wasn't told what failed:\n%s", b.jobs[1].Prompt)
	}
	if len(b.opened) != 1 || len(b.reruns) != 0 {
		t.Fatalf("opened %q, re-ran %v before an answer", b.opened, b.reruns)
	}
	s.until("Morgan", 1, said("morgan", "A fix is ready."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	if g := s.until("the push", 2, executed).GetGateExecuted(); g.Gate != pb.Gate_GATE_PUSH || g.Failed {
		t.Errorf("the push: %v", g)
	}
	b.stands(hands.Pull{State: "MERGED", Commit: "def"})
	s.until("the merge", 1, saw(pb.PullRequestState_PULL_REQUEST_STATE_MERGED))
	st := fold(s.events())
	st.tasks = append(st.tasks, &task{id: "T-2", deps: []string{"T-1"}})
	if got := st.start(st.tasks[1]); got != "main" {
		t.Errorf("work after the merge starts from %s", got)
	}
	n := 0
	for _, ev := range s.events() {
		if ev.GetPullRequestChanged() != nil {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d events about it, not one failure and one merge", n)
	}
}

func TestAConflictAfterEveryCheckPassedIsFixed(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{}
	s := openPull(t, b, model.NewFake(passes("1"), quiet, passes("2"), quiet),
		propose("3", "feat: parse"), model.Says("A fix is ready."))
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Checks: 1})
	s.until("the pass", 1, saw(pb.PullRequestState_PULL_REQUEST_STATE_PASSED))
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Checks: 1, Conflict: true})
	s.until("the push card", 1, cardFor(pb.Gate_GATE_PUSH))
	if st := fold(s.events()); slices.ContainsFunc(st.approvals, func(a *approval) bool { return a.open && a.gate == pb.Gate_GATE_MERGE }) {
		t.Error("the person can still press Merge on it")
	}
	time.Sleep(50 * time.Millisecond) // GitHub shows the conflict until the fix is pushed
	n := 0
	for _, ev := range s.events() {
		if saw(pb.PullRequestState_PULL_REQUEST_STATE_FAILED)(ev) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the conflict was reported %d times", n)
	}
	if b.count(s.ctx, 2); !strings.Contains(b.jobs[1].Prompt, "resolve the conflict") {
		t.Errorf("Kai wasn't told of the conflict:\n%s", b.jobs[1].Prompt)
	}
}

func TestAPullRequestThatPassedIsMergedFromItsCard(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{merge: errors.New("GitHub: try later")}
	s := openPull(t, b, model.NewFake(passes("1"), quiet), model.Says("It only adds a parser."))
	asked := cardFor(pb.Gate_GATE_MERGE)
	count := func() (n int) {
		for _, ev := range s.events() {
			if asked(ev) {
				n++
			}
		}
		return n
	}
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Checks: 2, Pending: 1})
	time.Sleep(50 * time.Millisecond)
	if count() != 0 {
		t.Fatal("it asked before every check was in")
	}
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Checks: 2, Blocked: true})
	ev := s.until("the card", 1, asked)
	x := ev.GetApprovalRequested()
	if !strings.Contains(x.Summary, "feat: parse") || x.PullRequest.Url != link || x.PullRequest.Commit != "abc" || !strings.Contains(strings.Join(x.Evidence, "|"), "every check passed") || !strings.Contains(strings.Join(x.Evidence, "|"), "rules") {
		t.Errorf("the card: %v", x)
	}
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY, 0)
	s.until("Morgan's answer", 1, said("morgan", "It only adds a parser."))
	time.Sleep(50 * time.Millisecond)
	if len(b.merged) != 0 || count() != 1 {
		t.Fatalf("merged %q unasked, or %d cards", b.merged, count())
	}

	// A try that failed leaves them a card to try again with.
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	ev = s.until("the next card", 2, asked)
	if got := strings.Join(ev.GetApprovalRequested().Evidence, "|"); !strings.Contains(got, "try later") {
		t.Errorf("it doesn't say what went wrong: %s", got)
	}
	b.mu.Lock()
	b.merge = nil
	b.mu.Unlock()
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	s.until("the merge", 1, func(ev *pb.Event) bool {
		x := ev.GetGateExecuted()
		return x.GetGate() == pb.Gate_GATE_MERGE && !x.Failed
	})
	time.Sleep(50 * time.Millisecond) // GitHub may still show it open for a moment
	if count() != 2 {
		t.Errorf("%d cards after it merged", count())
	}
	if len(b.merged) != 2 || b.merged[1] != link+" abc" || len(b.opened) != 1 {
		t.Errorf("merged %q, opened %q", b.merged, b.opened)
	}
}

func TestTheMergeCardGoesOnceItIsNotNeeded(t *testing.T) {
	ready := func() *task {
		return &task{id: "T-1", state: pb.TaskState_TASK_STATE_DONE, pr: pull{PullRequest: &pb.PullRequest{Url: link, Commit: "abc", Title: "feat: x"}, open: true, settled: true, ready: true}}
	}
	for name, x := range map[string]struct {
		pull hands.Pull
		with func(*task)
		gone bool
	}{
		"still waiting":        {pull: hands.Pull{State: "OPEN", Commit: "abc", Checks: 1}},
		"a check runs again":   {pull: hands.Pull{State: "OPEN", Commit: "abc", Checks: 1, Pending: 1}},
		"merged on GitHub":     {pull: hands.Pull{State: "MERGED", Commit: "abc"}, gone: true},
		"closed on GitHub":     {pull: hands.Pull{State: "CLOSED", Commit: "abc"}, gone: true},
		"someone pushed to it": {pull: hands.Pull{State: "OPEN", Commit: "eee", Checks: 1}, gone: true},
		"it merges by itself":  {pull: hands.Pull{State: "OPEN", Commit: "abc", Checks: 1, Auto: true}, gone: true},
		"work on it goes on":   {pull: hands.Pull{State: "OPEN", Commit: "abc", Checks: 1}, with: func(t *task) { t.state = pb.TaskState_TASK_STATE_TODO }, gone: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := play(t, 5)
			s.stop()
			s.ctx = context.Background()
			c := New(s.r, nil)
			c.hands = &bench{}
			look := func(tk *task, p hands.Pull) *state {
				if err := c.pullStands(s.ctx, fold(s.events()), tk, p); err != nil {
					t.Fatal(err)
				}
				return fold(s.events())
			}
			open := func(st *state) (n int) {
				for _, a := range st.approvals {
					if a.open && a.gate == pb.Gate_GATE_MERGE {
						n++
					}
				}
				return n
			}
			// One that passed before orchy had this card gets it too, once.
			for range 2 {
				if n := open(look(ready(), hands.Pull{State: "OPEN", Commit: "abc", Checks: 1})); n != 1 {
					t.Fatalf("%d cards", n)
				}
			}
			tk := ready()
			if x.with != nil {
				x.with(tk)
			}
			if n := open(look(tk, x.pull)); (n == 0) != x.gone {
				t.Errorf("%d cards", n)
			}
		})
	}
}

func TestAPullRequestWithoutChecksCanBeMergedToo(t *testing.T) {
	s := play(t, 5)
	s.stop()
	s.ctx = context.Background()
	c := New(s.r, nil)
	c.hands = &bench{}
	for opened, want := range map[time.Duration]int{time.Minute: 0, mergeGrace + time.Minute: 1} { // checks take a moment to start
		tk := &task{id: "T-1", state: pb.TaskState_TASK_STATE_DONE, pr: pull{PullRequest: &pb.PullRequest{Url: link, Commit: opened.String()}, open: true, since: time.Now().Add(-opened)}}
		if err := c.pullStands(s.ctx, fold(s.events()), tk, hands.Pull{State: "OPEN", Commit: opened.String()}); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range fold(s.events()).approvals {
			if a.pr != nil && a.pr.Commit == opened.String() {
				n++
			}
		}
		if n != want {
			t.Errorf("open for %s: %d cards, not %d", opened, n, want)
		}
	}
}

func TestACheckGitHubCouldNotRunIsStartedAgain(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{why: map[string]hands.Failure{"tests": {Log: "Failed to connect", Broke: true}, "lint": {Log: "Failed to connect", Broke: true}}}
	s := openPull(t, b, model.NewFake(passes("1"), quiet))
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Auto: true, Checks: 2, Pending: 1, Failed: []hands.Failure{{Name: "tests", Run: 9}, {Name: "lint", Run: 9}}})
	s.until("the retry", 1, saw(pb.PullRequestState_PULL_REQUEST_STATE_RETRYING))
	time.Sleep(50 * time.Millisecond) // it stays failed on GitHub for a moment
	b.mu.Lock()
	got := len(b.reruns)
	b.mu.Unlock()
	if got != 1 {
		t.Errorf("started again %d times", got)
	}
	if st := fold(s.events()); st.tasks[0].state != pb.TaskState_TASK_STATE_DONE || len(b.jobs) != 1 {
		t.Errorf("Kai was bothered: %v, %d runs", st.tasks[0].state, len(b.jobs))
	}
}

func TestWhatOrchydCannotJudgeGoesToMorgan(t *testing.T) {
	for name, x := range map[string]struct {
		retries int
		why     hands.Failure
		want    pb.TaskState
	}{
		"still broken after every retry": {maxRetries, hands.Failure{Log: "Failed to connect", Broke: true}, pb.TaskState_TASK_STATE_BLOCKED},
		"a check from elsewhere":         {0, hands.Failure{}, pb.TaskState_TASK_STATE_BLOCKED},
		"a failing test":                 {0, hands.Failure{Log: "not ok"}, pb.TaskState_TASK_STATE_TODO},
	} {
		t.Run(name, func(t *testing.T) {
			s := play(t, 5)
			s.stop()
			b := &bench{why: map[string]hands.Failure{"c": x.why}}
			c := New(s.r, nil)
			c.hands = b
			tk := &task{id: "T-1", state: pb.TaskState_TASK_STATE_DONE, pr: pull{PullRequest: &pb.PullRequest{Url: link, Commit: "abc"}, open: true, retries: x.retries}}
			if err := c.pullStands(context.Background(), fold(nil), tk, hands.Pull{State: "OPEN", Commit: "abc", Checks: 1, Failed: []hands.Failure{{Name: "c", Run: 1}}}); err != nil {
				t.Fatal(err)
			}
			s.ctx = context.Background()
			if evs := s.events(); evs[len(evs)-1].GetTaskStateChanged().GetState() != x.want {
				t.Errorf("ended with %v", evs[len(evs)-1])
			}
		})
	}
}

func TestOnlyTheTextOfAPullRequestCanBeChanged(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{same: true, why: map[string]hands.Failure{"format": {}}}
	s := openPull(t, b, model.NewFake(passes("1"), quiet),
		propose("3", "feat: parse"), propose("4", "feat: parse files"), model.Says("New text."))
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Auto: true, Checks: 1, Failed: []hands.Failure{{Name: "format"}}})
	ev := s.until("the card", 2, card)
	if x := ev.GetApprovalRequested(); !strings.HasPrefix(x.Summary, "Change the title and description") || x.PullRequest.Title != "feat: parse files" {
		t.Errorf("the card: %v", x)
	}
	s.until("Morgan", 1, said("morgan", "New text."))
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	s.until("the change", 2, executed)
	s.until("T-1 being done again", 2, became("T-1", pb.TaskState_TASK_STATE_DONE))
	if len(b.jobs) != 1 {
		t.Errorf("Kai ran %d times", len(b.jobs))
	}
	n := 0
	for _, ev := range s.events() {
		if ev.GetPullRequestChanged() != nil {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the old result was taken for a new one: %d events", n)
	}
}
