package crew

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Morgan was asked what a room's repository was, and knew only its path.
func TestEveryoneIsShownWhatTheRepositoryIs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write("README.md", "# Kiln\n\nFires pots on a schedule.\n")
	write("src/kiln.go", "package kiln")
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-q", "-m", "first")
	write("README.md", "not committed yet")

	about, rules := (&Crew{}).firstLook(t.Context(), dir, "main")
	if rules != "" || !strings.Contains(about, "README.md, src/") || !strings.Contains(about, "Fires pots on a schedule.") {
		t.Errorf("%q, rules %q", about, rules)
	}
	sys, err := system(&state{repo: dir}, pb.Role_ROLE_DIRECTOR, true, about, rules)
	if err != nil || !strings.Contains(sys, "Fires pots") || strings.Contains(sys, "From its AGENTS.md") {
		t.Errorf("%v: the Director isn't told", err)
	}

	write("AGENTS.md", "Run make test.")
	git("add", "-A")
	git("commit", "-q", "-m", "rules")
	if _, rules = (&Crew{}).firstLook(t.Context(), dir, "main"); rules != "Run make test." {
		t.Errorf("rules %q", rules)
	}
	if about, rules = (&Crew{}).firstLook(t.Context(), dir, "gone"); about+rules != "" {
		t.Errorf("a branch that isn't there: %q", about+rules)
	}
}

// Every task was planned at an hour and took a quarter of one.
func TestPlannersAreToldHowLongTasksTook(t *testing.T) {
	at := time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local)
	var evs []*pb.Event
	add := func(after time.Duration, ev *pb.Event) {
		at = at.Add(after)
		ev.At, ev.Seq = timestamppb.New(at), int64(len(evs)+1)
		evs = append(evs, ev)
	}
	join := func(id string, role pb.Role) {
		add(0, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{Name: id, Role: role}}}})
	}
	join("morgan", pb.Role_ROLE_DIRECTOR)
	join("kai", pb.Role_ROLE_ENGINEER)
	for _, id := range []string{"T-1", "T-2"} {
		add(0, &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: id, Title: "parse", OwnerId: "kai", Contract: &pb.Contract{Criteria: []string{"x"}, Estimate: &pb.Estimate{Minutes: 60, Tokens: 90_000}}}}})
	}
	run := func(id string, took time.Duration, how func() *pb.Event) {
		add(time.Hour, &pb.Event{TaskId: "T-1", RunId: id, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{MemberId: "kai", Kind: pb.RunKind_RUN_KIND_CODING}}})
		ev := how()
		ev.TaskId, ev.RunId = "T-1", id
		add(took, ev)
	}
	run("a", 10*time.Minute, func() *pb.Event {
		return &pb.Event{ActorId: "kai", Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Tokens: &pb.TokenUsage{Input: 30_000, CacheRead: 1e6}}}}
	})
	run("b", 5*time.Minute, func() *pb.Event {
		return &pb.Event{Body: &pb.Event_RunCostRecorded{RunCostRecorded: &pb.RunCostRecorded{Tokens: &pb.TokenUsage{Output: 5_000}}}}
	})
	add(8*time.Hour, &pb.Event{ActorId: daemon, RunId: "b", Body: &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{}}}) // orchyd was off all night
	add(0, &pb.Event{Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: "T-1", State: pb.TaskState_TASK_STATE_DONE}}})

	s, want := fold(evs), "T-1, parse: planned 60 min and 90000 tokens, took 15 min and 35000 tokens"
	if got := brief(s, s.members["morgan"], nil, at); !strings.Contains(got, want) || strings.Contains(got, "T-2, parse: planned") {
		t.Errorf("Morgan was told:\n%s", got)
	}
	if got := brief(s, s.members["kai"], nil, at); strings.Contains(got, want) {
		t.Error("Kai plans nothing, and was told")
	}
}
