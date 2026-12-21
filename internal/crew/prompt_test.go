package crew

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
