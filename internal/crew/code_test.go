package crew

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// bench stands in for a VM: each coding run plays the next script.
type bench struct {
	files  map[string]string // the repository
	office Office
	mu     sync.Mutex
	jobs   []hands.Job
	steers []string
	resets int
	gone   []string // tasks whose machines were deleted
	warmed []string
	saved  int
	runs   []func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error)
	github string
	checks []string
	check  func(on func([]byte)) (string, int, error)
	opened []string
	open   func() (string, string, error)
	pull   hands.Pull // how every pull request stands
	why    map[string]hands.Failure
	reruns []int64
	same   bool // proposing again finds no new commit
	merged []string
	merge  error
}

// stands sets how the pull request looks on GitHub.
func (b *bench) stands(p hands.Pull) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pull = p
}
func (b *bench) View(_ context.Context, link string) (*hands.PullView, error) {
	return &hands.PullView{URL: link}, nil
}
func (b *bench) Follow(context.Context, string) (hands.Pull, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pull.State == "" {
		return b.pull, errors.New("out of reach")
	}
	return b.pull, nil
}
func (b *bench) Explain(_ context.Context, _ string, f *hands.Failure) error {
	why := b.why[f.Name]
	f.Log, f.Broke = why.Log, why.Broke
	return nil
}
func (b *bench) Rerun(_ context.Context, _ string, run int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reruns = append(b.reruns, run)
	return nil
}

func (b *bench) GitHub(context.Context) string { return b.github }
func (b *bench) Propose(_ context.Context, branch string, was *pb.PullRequest) (*pb.PullRequest, error) {
	if was != nil && b.same {
		return &pb.PullRequest{Repo: b.github, Base: "main", Head: branch, Commit: was.Commit, Url: was.Url, Replaces: was.Commit}, nil
	}
	if was != nil {
		return &pb.PullRequest{Repo: b.github, Base: "main", Head: branch, Commit: "def", Url: was.Url, Replaces: was.Commit}, nil
	}
	return &pb.PullRequest{Repo: b.github, Base: "main", Head: branch, Commit: "abc"}, nil
}
func (b *bench) Open(_ context.Context, pr *pb.PullRequest, merge bool) (string, string, error) {
	b.mu.Lock()
	b.opened = append(b.opened, fmt.Sprintf("%s %s %s merge=%v", pr.Head, pr.Commit, pr.Title, merge))
	b.mu.Unlock()
	return b.open()
}

func (b *bench) Merge(_ context.Context, pr *pb.PullRequest) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.merged = append(b.merged, pr.Url+" "+pr.Commit)
	return b.merge
}

func (b *bench) Code(ctx context.Context, j hands.Job, on func(hands.Event)) (hands.Event, error) {
	b.mu.Lock()
	n := len(b.jobs)
	b.jobs = append(b.jobs, j)
	b.mu.Unlock()
	if n >= len(b.runs) {
		<-ctx.Done()
		return hands.Event{Stopped: true}, nil
	}
	on(hands.Event{Type: "tool", ID: "1", Name: "Bash", About: "make test"})
	on(hands.Event{Type: "tool_done", ID: "1", Name: "Bash", Output: "ok", MS: 5})
	return b.runs[n](ctx, b, j)
}
func (b *bench) Steer(_ context.Context, _, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.steers = append(b.steers, text)
	return nil
}
func (b *bench) Collect(_ context.Context, _, _, _ string, rescue bool) (hands.Change, error) {
	if rescue {
		b.saved++
	}
	return hands.Change{Commits: 2, Added: 10, Removed: 1, Files: []string{"a.go"}, Each: []*pb.FileChange{{Path: "a.go", Added: 10, Removed: 1}}}, nil
}
func (b *bench) Check(_ context.Context, _, _, command string, _ time.Duration, on func([]byte)) (string, int, error) {
	b.checks = append(b.checks, command)
	if b.check != nil {
		return b.check(on)
	}
	if strings.Contains(command, "feat: ") {
		return "fine", 0, nil
	}
	return "FAIL: TestX", 1, nil
}
func (b *bench) Diff(_ context.Context, base, branch string, _ int) (string, error) {
	return "diff of " + branch + " from " + base, nil
}
func (b *bench) File(_ context.Context, _, path string) (string, error) { return b.files[path], nil }
func (b *bench) Tree(context.Context, string) (string, error) {
	return strings.Join(slices.Sorted(maps.Keys(b.files)), "\n"), nil
}
func (b *bench) Search(_ context.Context, branch, pattern, path string) (string, error) {
	return branch + ": " + pattern + " in " + path, nil
}
func (b *bench) Log(context.Context, string, string) (string, error) { return "", nil }
func (b *bench) ReadGitHub(_ context.Context, what string, n int) (string, error) {
	return "o/r is private.", nil
}
func (b *bench) Change(context.Context, string, string) (hands.Change, error) {
	return hands.Change{Commits: 2}, nil
}
func (b *bench) Refresh(context.Context) error { return nil }
func (b *bench) Reset(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resets++
	return nil
}
func (b *bench) Discard(_ context.Context, tasks ...string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gone = append(b.gone, tasks...)
	return nil
}

// discarded reports whether these tasks' machines were deleted, or with none
// named, whether any was.
func (b *bench) discarded(tasks ...string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.gone) > 0 && !slices.ContainsFunc(tasks, func(t string) bool { return !slices.Contains(b.gone, t) })
}
func (b *bench) Warm(_ context.Context, task string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.warmed = append(b.warmed, fmt.Sprintf("%s after %d runs, %d resets", cmp.Or(task, "checks"), len(b.jobs), b.resets))
	return nil
}
func (b *bench) StopIdle(time.Duration) {}
func (b *bench) Stop()                  {}
func (b *bench) Repo() string           { return "/copy.git" }

// count waits until n coding runs have begun, and returns how many have.
func (b *bench) count(ctx context.Context, n int) int {
	for {
		b.mu.Lock()
		got := len(b.jobs)
		b.mu.Unlock()
		if got >= n || ctx.Err() != nil {
			return got
		}
		time.Sleep(time.Millisecond)
	}
}

func toolCall(tool string, in string) model.ToolCall {
	return model.ToolCall{Name: tool, Input: []byte(in)}
}

func handsIn(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
	b.office.Spent(j.Run, model.Usage{Output: 5}, 100_000)
	if _, err := b.office.Use(ctx, j.Run, toolCall("finish_task", `{"summary":"Did it.","check":"make test: ok"}`)); err != nil {
		return hands.Event{}, err
	}
	return hands.Event{OK: true, Text: "done"}, nil
}

// workshop is a room with a repository, an active goal and the given tasks,
// each "owner: title" or "owner: title < T-1".
func workshop(t *testing.T, b *bench, director, reviewer *model.Fake, budgetUSD float64, tasks ...string) *scene {
	t.Helper()
	r, err := room.Open(filepath.Join(t.TempDir(), "r.sqlite"), "r")
	if err != nil {
		t.Fatal(err)
	}
	s := &scene{t: t, r: r, fake: director}
	t.Cleanup(func() { s.stop(); r.Close() })
	s.add(person, &pb.Event{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "test", Repo: &pb.RepoBinding{Url: "/src", BaseBranch: "main"},
		Settings: &pb.RoomSettings{DailyCap: micros(20), HopLimit: 8, FixAttempts: 2, PeerConsults: 2}}}})
	join := func(id string, role pb.Role, p pb.Provider) {
		s.add(person, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
			Name: strings.ToUpper(id[:1]) + id[1:], Role: role, Provider: p, Model: "claude-opus-5-5"}}}})
	}
	join("morgan", pb.Role_ROLE_DIRECTOR, pb.Provider_PROVIDER_ANTHROPIC)
	join("kai", pb.Role_ROLE_ENGINEER, pb.Provider_PROVIDER_ANTHROPIC)
	if reviewer != nil {
		join("rowan", pb.Role_ROLE_REVIEWER, pb.Provider_PROVIDER_OPENAI)
	}
	s.add("morgan", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", Title: "ship", Budget: micros(budgetUSD)}}})
	for i, x := range tasks {
		owner, title, _ := strings.Cut(x, ": ")
		title, dep, _ := strings.Cut(title, " < ")
		ev := &pb.TaskCreated{TaskId: fmt.Sprintf("T-%d", i+1), GoalId: "g1", Title: title, OwnerId: owner,
			Contract: &pb.Contract{Criteria: []string{"tests pass"}, Estimate: &pb.Estimate{Minutes: 20}}}
		if dep != "" {
			ev.DependsOn = []string{dep}
		}
		s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: ev}})
	}
	s.begin = func(ctx context.Context) error {
		c := New(r, func(p pb.Provider) (model.Provider, error) {
			if p == pb.Provider_PROVIDER_OPENAI {
				return reviewer, nil
			}
			return director, nil
		})
		c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
		c.every = 5 * time.Millisecond
		return c.Run(ctx)
	}
	s.start()
	return s
}

func became(task string, st pb.TaskState) func(*pb.Event) bool {
	return func(ev *pb.Event) bool {
		x := ev.GetTaskStateChanged()
		return x.GetTaskId() == task && x.GetState() == st
	}
}

func TestATaskIsDoneReviewedAndDelivered(t *testing.T) {
	rowan := model.NewFake(
		model.Calls("1", "read_diff", map[string]any{"task": "T-1"}),
		model.Calls("2", "verdict", map[string]any{"task": "T-1", "result": "pass", "summary": "It works.", "check": "make test: ok"}),
		model.Calls("3", noReply, map[string]any{"why": "-"}),
		model.Calls("4", "verdict", map[string]any{"task": "T-2", "result": "pass", "summary": "It works.", "check": "ok"}),
		model.Calls("5", noReply, map[string]any{"why": "-"}))
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn, handsIn}}
	s := workshop(t, b, model.NewFake(model.Says("T-1 is in."), model.Says("All in.")), rowan, 5, "kai: Write the parser", "kai: use it < T-1")
	s.until("T-2 done", 1, became("T-2", pb.TaskState_TASK_STATE_DONE))
	s.until("where T-1 is", 1, said(daemon, "git fetch '/copy.git' orchy/t-1-write-the-parser:orchy/t-1-write-the-parser"))
	s.until("Morgan told", 1, said("morgan", "All in."))

	for s.ctx.Err() == nil && !b.discarded("T-1", "T-2") {
		time.Sleep(time.Millisecond)
	}
	if !b.discarded("T-1", "T-2") {
		t.Errorf("the machines deleted after review: %q", b.gone)
	}
	if got := rowan.Calls()[1].Messages[2].ToolResults[0].Content; !strings.Contains(got, "diff of orchy/t-1-write-the-parser from main") {
		t.Errorf("Rowan saw %q", got)
	}
	if len(b.jobs) != 2 || b.jobs[0].Start != "main" || b.jobs[1].Start != "orchy/t-1-write-the-parser" || b.resets != 1 {
		t.Errorf("%d resets, jobs %+v", b.resets, b.jobs)
	}
	for _, want := range []string{"tests pass", "orchy/t-1-write-the-parser", "finish_task"} {
		if !strings.Contains(b.jobs[0].Prompt+b.jobs[0].Role, want) {
			t.Errorf("Kai wasn't told %q", want)
		}
	}
	var coding *pb.RunFinished
	for _, ev := range s.events() {
		if f := ev.GetRunFinished(); f != nil && ev.TaskId == "T-1" {
			coding = f
		}
	}
	if coding.GetCost().GetMicros() != 100_000 || coding.GetLinesAdded() != 10 || coding.GetCheck() == "" {
		t.Errorf("the coding run: %v", coding)
	}

	// Any left from before orchyd last stopped go when it starts.
	s.stop()
	b.gone = nil
	s.start()
	for s.ctx.Err() == nil && !b.discarded("T-1", "T-2") {
		time.Sleep(time.Millisecond)
	}
	if !b.discarded("T-1", "T-2") {
		t.Errorf("deleted after a restart: %q", b.gone)
	}
}

func TestASendBackReturnsWithItsEvidenceThenStopsForHelp(t *testing.T) {
	back := func(id string) model.Step {
		return model.Calls(id, "verdict", map[string]any{"task": "T-1", "result": "send_back", "summary": "It breaks on empty input.", "check": "make test: FAIL", "notes": "TestX fails on empty input"})
	}
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn, handsIn}}
	s := workshop(t, b, model.NewFake(model.Says("I'll split it.")), model.NewFake(back("1"), quiet, back("2"), quiet), 5, "kai: parse")
	s.until("the second send-back", 1, func(ev *pb.Event) bool {
		return became("T-1", pb.TaskState_TASK_STATE_BLOCKED)(ev) && strings.Contains(ev.GetTaskStateChanged().Reason, "sent it back 2 times")
	})
	s.until("Morgan stepping in", 1, said("morgan", "I'll split it."))
	if b.discarded() {
		t.Errorf("the machine of a task that needs more work was deleted: %q", b.gone)
	}
	if !strings.Contains(b.jobs[1].Prompt, "TestX fails on empty input") {
		t.Errorf("Kai wasn't told why:\n%s", b.jobs[1].Prompt)
	}
}

func TestARunThatFailsKeepsItsWorkAndBlocksTheTask(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(context.Context, *bench, hands.Job) (hands.Event, error) {
			return hands.Event{}, errors.New("the VM went away")
		}}}
	s := workshop(t, b, model.NewFake(model.Says("Looking.")), nil, 5, "kai: parse")
	s.until("the block", 1, func(ev *pb.Event) bool {
		return became("T-1", pb.TaskState_TASK_STATE_BLOCKED)(ev) && strings.Contains(ev.GetTaskStateChanged().Reason, "the VM went away (2 commits so far on orchy/t-1-parse)")
	})
	s.until("Morgan", 1, said("morgan", "Looking."))
	if b.saved != 1 || len(b.jobs) != 1 {
		t.Errorf("rescued %d times over %d runs", b.saved, len(b.jobs))
	}
}

func TestWordsToAWorkingEngineerAreSteersAndStopStops(t *testing.T) {
	b := &bench{}
	s := workshop(t, b, model.NewFake(model.Says("Stopped, then."), model.Says("Still here.")), nil, 5, "kai: parse")
	run := s.until("the run", 1, func(ev *pb.Event) bool {
		return ev.GetRunStep() != nil || (ev.GetRunStarted() != nil && ev.TaskId == "T-1")
	})
	b.count(s.ctx, 1)
	s.write("@kai use tabs")
	for s.ctx.Err() == nil {
		b.mu.Lock()
		n := len(b.steers)
		b.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(b.steers) != 1 || !strings.Contains(b.steers[0], "use tabs") {
		t.Fatalf("steers: %q", b.steers)
	}
	s.add(person, &pb.Event{RunId: run.RunId, Body: &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{Reason: "stopped by you"}}})
	s.until("the block", 1, became("T-1", pb.TaskState_TASK_STATE_BLOCKED))
	s.until("Morgan", 1, said("morgan", "Stopped, then."))
	s.stop() // a steer already passed on doesn't wake Kai again
	s.start()
	s.write("there?")
	s.until("Morgan after the restart", 1, said("morgan", "Still here."))
	for _, ev := range s.events() {
		if x := ev.GetRunStarted(); x.GetMemberId() == "kai" && x.Kind != pb.RunKind_RUN_KIND_CODING {
			t.Error("Kai woke for a message already passed on")
		}
	}
}

func TestAGoalsBudgetHoldsWorkUntilThePersonRaisesIt(t *testing.T) {
	spend := func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
		b.office.Spent(j.Run, model.Usage{}, 1_000_000)
		if err := b.office.Allow(ctx, j.Run); err == nil {
			return hands.Event{}, errors.New("a call past the budget was allowed")
		}
		return hands.Event{Text: "refused"}, nil
	}
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){spend, handsIn}}
	s := workshop(t, b, model.NewFake(model.Says("Done.")), nil, 1, "kai: parse")
	card := s.until("the budget card", 1, func(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil }).GetApprovalRequested()
	if !strings.Contains(card.Summary, "The goal has used up its $1.00 budget. Raise it?") || !strings.Contains(strings.Join(card.Options, ", "), "Raise it to $1.50, Raise it to $2.00") {
		t.Errorf("card: %s", card.Summary)
	}
	if n := b.count(s.ctx, 1); n != 1 {
		t.Fatalf("%d runs before the answer", n)
	}
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
	s.until("the task handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
}

func TestACodingRunCutOffByARestartStartsAgain(t *testing.T) {
	b := &bench{}
	s := workshop(t, b, model.NewFake(), nil, 5, "kai: parse")
	b.count(s.ctx, 1)
	s.stop()
	s.start()
	if n := b.count(s.ctx, 2); n != 2 || b.resets != 1 {
		t.Fatalf("%d runs, %d resets", n, b.resets)
	}
}

func TestANewGoalCanBuildOnAnEarlierOnesBranch(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn, handsIn}}
	s := workshop(t, b, model.NewFake(
		model.Calls("1", "set_task_state", map[string]any{"task": "T-1", "state": "done", "reason": "checked"}),
		model.Calls("2", "finish_goal", map[string]any{"state": "finished", "reason": "shipped"}),
		model.Calls("3", "start_goal", map[string]any{"title": "more", "budget_usd": 1}),
		model.Calls("4", "create_task", map[string]any{"title": "extend it", "owner": "kai", "criteria": []string{"x"}, "minutes": 5, "tokens": 10, "depends_on": []string{"T-1"}}),
		model.Says("Next."), model.Says("In.")), nil, 5, "kai: first")
	if n := b.count(s.ctx, 2); n != 2 || b.jobs[1].Start != "orchy/t-1-first" {
		t.Fatalf("%d runs; the second starts from %q", n, b.jobs[n-1].Start)
	}
	s.until("T-2 handed in", 1, became("T-2", pb.TaskState_TASK_STATE_REVIEW))
	if b.resets != 2 {
		t.Errorf("%d resets for two goals", b.resets)
	}
}

// Booting a VM took most of a minute after everything else was ready.
func TestMachinesStartWhileWorkIsStillBeingPlanned(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn}} // and the second never finishes
	rowan := model.NewFake(passes("1"), model.Calls("2", noReply, map[string]any{"why": "-"}))
	s := workshop(t, b, model.NewFake(
		model.Calls("1", "finish_goal", map[string]any{"state": "finished", "reason": "shipped"}), model.Says("Done."),
		model.Says("Blue."),
		model.Calls("2", "start_goal", map[string]any{"title": "more", "item": "Q-1", "budget_usd": 1}),
		model.Calls("3", "create_task", map[string]any{"title": "extend it", "owner": "kai", "criteria": []string{"x"}, "minutes": 5, "tokens": 10}),
		model.Says("Next.")), rowan, 5, "kai: first")
	s.until("the first goal's end", 1, said("morgan", "Done."))
	s.write("what colour is it?")
	s.until("an answer", 1, said("morgan", "Blue."))
	s.add(person, queued("Q-1", "more of it"))
	b.count(s.ctx, 2)
	s.stop()
	// A question starts none, and what the next goal is given clean isn't wiped again.
	if want := []string{"checks after 1 runs, 1 resets", "T-2 after 1 runs, 2 resets"}; !slices.Equal(slices.Compact(b.warmed), want) || b.resets != 2 {
		t.Errorf("started early: %q, %d resets", b.warmed, b.resets)
	}
}

func TestWhatThePersonAddsToTheSetupIsInTheNextVMs(t *testing.T) {
	want := "sudo apt-get install -y ffmpeg"
	ask := model.Calls("1", "request_setup", map[string]any{"setup": []string{want, " "}, "why": "The tests make a video."})
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(context.Context, *bench, hands.Job) (hands.Event, error) {
			return hands.Event{}, errors.New("there is no ffmpeg")
		}, handsIn}}
	s := workshop(t, b, model.NewFake(ask, quiet,
		model.Calls("2", "set_task_state", map[string]any{"task": "T-1", "state": "todo", "reason": "It is there now."}), quiet, quiet, quiet), nil, 5, "kai: film it")
	ev := s.until("the card", 1, func(ev *pb.Event) bool { return len(ev.GetApprovalRequested().GetSetup()) > 0 })
	if x := ev.GetApprovalRequested(); !slices.Equal(x.Setup, []string{want}) || x.Evidence[0] != want {
		t.Errorf("the card: %v", x)
	}
	s.answer(ev, pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, 0)
	s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
	st := fold(s.events())
	if !slices.Equal(st.settings.GetSetup(), []string{want}) || st.settings.GetDailyCap().GetMicros() == 0 || b.resets != 2 {
		t.Errorf("settings %v, %d resets", st.settings, b.resets)
	}

	// Taken off again, it stays off, though its card was approved.
	set := proto.CloneOf(st.settings)
	set.Setup = nil
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: set}}})
	s.stop()
	s.start()
	time.Sleep(50 * time.Millisecond)
	if got := fold(s.events()).settings.GetSetup(); len(got) != 0 {
		t.Errorf("after a restart the setup has %q again", got)
	}
}

func TestACheckIsShownWhileItRuns(t *testing.T) {
	var s *scene
	shown := func() (text string) {
		run := s.until("the review", 1, func(ev *pb.Event) bool { return ev.ActorId == "rowan" && ev.GetRunStarted() != nil }).RunId
		out, err := s.r.Output(s.ctx, run, 100)
		if err != nil {
			t.Error(err)
		}
		for _, x := range out {
			text += string(x.Data)
		}
		return text
	}
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){handsIn}}
	b.check = func(on func([]byte)) (string, int, error) {
		on([]byte("one\nPassword:"))
		for !strings.Contains(shown(), "one\nPassword:") && s.ctx.Err() == nil {
			time.Sleep(20 * time.Millisecond)
		}
		on([]byte(strings.Repeat("a long line\n", 1000)))
		return "one\nPassword: and the rest", 0, nil
	}
	s = workshop(t, b, model.NewFake(model.Says("Fine.")), model.NewFake(
		model.Calls("1", "run_check", map[string]any{"task": "T-1", "command": "make test"}),
		model.Calls("2", "verdict", map[string]any{"task": "T-1", "result": "pass", "summary": "It works.", "check": "ok"}),
		model.Calls("3", noReply, map[string]any{"why": "-"})), 5)
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "parse", OwnerId: "kai",
		Contract: &pb.Contract{Criteria: []string{"tests pass"}, Estimate: &pb.Estimate{Minutes: 20}}}}})
	s.until("Morgan", 1, said("morgan", "Fine."))
	got := shown()
	if !strings.HasPrefix(got, "$ make test\n(for at most 5 min)\none\nPassword:…\n") || !strings.Contains(got, "a long line\nrun_check: exit code 0\n") || len(got) > 5000 {
		t.Errorf("it showed %d characters:\n%s", len(got), clip(got, 400))
	}
}
