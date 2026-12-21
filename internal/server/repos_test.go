package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func TestTheRepositoriesARoomCanWorkOn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	git := func(dir string, args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", filepath.Join(home, dir), "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	repo := func(dir, branch string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		git(dir, "init", "-q", "-b", branch)
	}
	for dir, branch := range map[string]string{"dev/zebra": "trunk", "dev/team/App": "master", "Documents/private": "main", "dev/.hidden": "main", "a/b/c/deep": "main"} {
		repo(dir, branch)
		git(dir, "commit", "-q", "--allow-empty", "-m", "first")
	}
	git("dev/team/App", "branch", "fix")
	git("dev/team/App", "worktree", "add", "-q", filepath.Join(home, "dev/copy"))
	repo("dev", "main") // without a commit, so what is in it still counts

	got, err := reposHere(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if a := got[0]; a.Name != "App" || a.Path != "~/dev/team/App" || a.Branch != "master" || len(a.Branches) != 3 || a.Last == 0 {
		t.Errorf("%+v", a)
	}
	if z := got[1]; z.Name != "zebra" || z.Branch != "trunk" {
		t.Errorf("%+v", z)
	}

	// Without a branch, a room gets the one work lands on.
	if path, branch, err := checkRepo(t.Context(), &pb.RepoBinding{Url: "~/dev/zebra"}); err != nil || branch != "trunk" || path != filepath.Join(home, "dev/zebra") {
		t.Errorf("%s %s %v", path, branch, err)
	}
	if _, _, err := checkRepo(t.Context(), &pb.RepoBinding{Url: "~/dev/nowhere"}); err == nil {
		t.Error("a folder that isn't there passed")
	}
}

func TestARoomGetsAnotherRepositoryUntilItsFirstTask(t *testing.T) {
	s, _ := start(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"one", "two"} {
		if out, err := exec.Command("sh", "-c", `git init -q -b main "$1" && git -C "$1" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m first`, "sh", filepath.Join(home, name)).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	}
	var log []string
	s.OnRoom = func(*room.Room) { log = append(log, "start") }
	s.OnGone = func(string) { log = append(log, "stop") }
	s.OnRepo = func(string) error { log = append(log, "drop"); return nil }
	do := func(id string, c *pb.Command) *pb.CommandResult { c.RoomId = id; return s.command(t.Context(), c) }
	to := func(url string) *pb.Command {
		return &pb.Command{Action: &pb.Command_SetRepo{SetRepo: &pb.SetRepo{Repo: &pb.RepoBinding{Url: url}}}}
	}
	if r := do("", &pb.Command{Action: &pb.Command_CreateRoom{CreateRoom: &pb.CreateRoom{Name: "Shed"}}}); !r.Ok {
		t.Fatal(r.Message)
	}
	for _, url := range []string{"~/one", "~/two"} {
		if r := do("shed", to(url)); !r.Ok {
			t.Fatal(r.Message)
		}
	}
	if do("shed", to("")).Ok || do("shed", to("~/nowhere")).Ok {
		t.Error("it was given nothing")
	}
	r, _ := s.Room("shed")
	evs, _ := r.Since(t.Context(), 0, -1)
	repo, crew := "", ""
	for _, ev := range evs {
		if m := ev.GetRepoMoved(); m != nil {
			repo = m.Url + " " + m.BaseBranch
		}
		if m := ev.GetMemberJoined(); m != nil {
			crew += m.MemberId + " "
		}
	}
	if repo != filepath.Join(home, "two")+" main" || crew != "you morgan kai rowan " || strings.Join(log, " ") != "start stop drop start stop drop start" {
		t.Errorf("%q, crew %q, %v", repo, crew, log)
	}
	r.Append(t.Context(), &pb.Event{ActorId: "morgan", Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1"}}})
	if do("shed", to("~/one")).Ok {
		t.Error("changed under work")
	}
}
