package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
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
