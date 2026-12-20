package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=x", "-c", "user.email=x@x"}, args...)...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// oldMac is a data folder with one room, whose crew committed to a branch.
func oldMac(t *testing.T) (data, home, commit string, r *room.Room) {
	t.Helper()
	home, data = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	clone := filepath.Join(home, "dev", "nova")
	os.MkdirAll(clone, 0o755)
	run(t, clone, "init", "-q", "-b", "main")
	run(t, clone, "remote", "add", "origin", "https://github.com/someone/nova.git")
	run(t, clone, "commit", "-q", "--allow-empty", "-m", "one")
	os.MkdirAll(filepath.Join(data, "rooms"), 0o700)
	repo := filepath.Join(data, "work", "nova", "repo.git")
	os.MkdirAll(repo, 0o700)
	run(t, repo, "init", "-q", "--bare")
	run(t, repo, "fetch", "-q", clone, "main:main", "main:orchy/t-1")
	commit = run(t, repo, "rev-parse", "orchy/t-1")
	os.WriteFile(filepath.Join(data, "limits.json"), []byte(`{"daily":1}`), 0o600)
	os.WriteFile(filepath.Join(data, "phone.json"), []byte(`{"push_private":"secret"}`), 0o600)
	r, err := room.Open(filepath.Join(data, "rooms", "nova.sqlite"), "nova")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if _, err := r.Append(t.Context(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "Nova", Repo: &pb.RepoBinding{Url: clone, BaseBranch: "main"}}}}); err != nil {
		t.Fatal(err)
	}
	return data, home, commit, r
}

func TestRoomsGoToAnotherMac(t *testing.T) {
	old, _, commit, r := oldMac(t)
	var b bytes.Buffer
	if err := Write(t.Context(), &b, old, []*room.Room{r}, Manifest{Host: "h1", Mac: "Studio"}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b.Bytes(), []byte("secret")) {
		t.Error("what lets devices in is in it")
	}
	home, data := t.TempDir(), t.TempDir() // another Mac, and another name there
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(data, "rooms"), 0o700)
	if _, err := Restore(t.Context(), bytes.NewReader(b.Bytes()[:b.Len()/2]), data); err == nil {
		t.Fatal("half a backup was put back")
	}
	if left, _ := filepath.Glob(filepath.Join(data, "*", "*")); len(left) > 0 {
		t.Fatalf("half a backup left %v", left)
	}
	m, err := Restore(t.Context(), bytes.NewReader(b.Bytes()), data)
	if err != nil {
		t.Fatal(err)
	}
	here := filepath.Join(home, "dev", "nova")
	if m.Mac != "Studio" || m.Repos[here] != "https://github.com/someone/nova.git" {
		t.Errorf("%+v", m)
	}
	got, err := room.Open(filepath.Join(data, "rooms", "nova.sqlite"), "nova")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	evs, _ := got.Since(t.Context(), 0, -1)
	if name, repo := about(evs); name != "Nova" || repo != here {
		t.Errorf("%s works on %s", name, repo)
	}
	if c := run(t, filepath.Join(data, "work", "nova", "repo.git"), "rev-parse", "orchy/t-1"); c != commit {
		t.Error("the crew's commit is lost")
	}
	if x, _ := os.ReadFile(filepath.Join(data, "limits.json")); string(x) != `{"daily":1}` {
		t.Errorf("limits: %s", x)
	}
	if _, err := Restore(t.Context(), bytes.NewReader(b.Bytes()), data); err == nil {
		t.Error("it went over rooms that were there")
	}
}

func TestOnlyWhatBelongsIsPutBack(t *testing.T) {
	for _, name := range []string{"../x", "/etc/x", "rooms/../../x.sqlite", "phone.json", "home", "work/nova/repo.git/hooks/pre-push", "rooms/a/b.sqlite"} {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		head := []byte(`{"format":1,"rooms":[]}`)
		w.WriteHeader(&tar.Header{Name: manifest, Mode: 0o600, Size: int64(len(head))})
		w.Write(head)
		w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: 1})
		w.Write([]byte("x"))
		w.Close()
		z.Close()
		if _, err := Restore(t.Context(), &b, t.TempDir()); err == nil || !strings.Contains(err.Error(), "isn't part") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOldBackupsGo(t *testing.T) {
	old, _, _, r := oldMac(t)
	dir := t.TempDir()
	var b bytes.Buffer
	if err := Write(t.Context(), &b, old, []*room.Room{r}, Manifest{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := range 20 { // every eight hours
		os.WriteFile(filepath.Join(dir, now.Add(-time.Duration(i+1)*8*time.Hour).Format("2006-01-02T150405Z")+".tar.gz"), b.Bytes(), 0o600)
	}
	k, err := Keep(dir, bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	all, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(all) < 7 || len(all) > 10 {
		t.Errorf("kept %d", len(all))
	}
	if n := Newest(dir); n == nil || n.Path != k.Path || fmt.Sprint(n.Rooms) != "[Nova]" {
		t.Errorf("the newest is %+v", n)
	}
	if _, err := Keep(dir, bytes.NewReader(b.Bytes()[:b.Len()-200])); err == nil {
		t.Error("one that was cut off was kept")
	}
}
