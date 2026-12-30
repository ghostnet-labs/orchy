package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/backup"
	"github.com/ghostnet-labs/orchy/internal/release"
)

// aMac is an orchyd with the rooms named, and how often it stopped its crews
// and started afresh.
type aMac struct {
	*Server
	url            string
	stopped, again chan bool
}

func newMac(t *testing.T, rooms ...string) *aMac {
	t.Helper()
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(s.Handler())
	t.Cleanup(func() { web.Close(); s.Close() })
	m := &aMac{s, web.URL, make(chan bool, 9), make(chan bool, 9)}
	s.OnStop, s.Restart = func() { m.stopped <- true }, func() { m.again <- true }
	for _, id := range rooms {
		r, err := s.CreateRoom(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Append(t.Context(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: id}}}); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func happens(t *testing.T, what string, ch chan bool) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("it never %s", what)
	}
}

func TestRoomsMoveToAnotherMacAndTheOldOneStops(t *testing.T) {
	old, now := newMac(t, "nova"), newMac(t)
	if err := now.bring(t.Context(), old.url); err != nil {
		t.Fatal(err)
	}
	happens(t, "stopped the old crews", old.stopped)
	happens(t, "started the old one afresh", old.again)
	if h, err := now.host(t.Context()); err != nil || strings.Join(h.Rooms, " ") != "nova" {
		t.Errorf("here: %+v %v", h, err)
	}
	if m := ReadMoved(old.dataDir); m == nil || m.Mac == "" {
		t.Errorf("the old one doesn't know: %+v", m)
	}
	if res := old.command(t.Context(), &pb.Command{RoomId: "nova", Action: &pb.Command_ResumeRoom{ResumeRoom: &pb.ResumeRoom{}}}); res.Ok {
		t.Error("the old one still takes commands")
	}
	a, _ := old.hostID()
	if b, _ := now.hostID(); a == b {
		t.Error("they can't be told apart")
	}
	if err := now.bring(t.Context(), newMac(t, "other").url); err == nil {
		t.Error("rooms were put over others")
	}
}

func TestAMacThatWasGoneStopsWhenItIsBack(t *testing.T) {
	old, now := newMac(t, "nova"), newMac(t)
	// Its address, as it was in the backup, for a Mac that isn't on yet.
	p := "old.tail.ts.net"
	if err := old.changePhone(func(x *phone) error { x.Host, x.Login = p, owner; return nil }); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := old.writeBackup(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(now.url+"/api/restore", "application/gzip", &b)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp, err)
	}
	happens(t, "started afresh with the rooms", now.again)
	now.macClient = &http.Client{Transport: to(old.url)}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go now.TellOld(ctx)
	happens(t, "stopped the old crews", old.stopped)
	if m := ReadMoved(old.dataDir); m == nil || m.Address != "" {
		t.Errorf("%+v", m)
	}
	if _, err := os.Stat(old.file("home")); err == nil {
		t.Error("it follows an address there isn't")
	}
}

// to sends every request to one server, whatever address it is for.
type to string

func (u to) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(string(u), "http://")
	r.Host = r.URL.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestOnlyTheRoomsOwnMacIsStopped(t *testing.T) {
	m := newMac(t, "nova")
	resp, err := http.Post(m.url+"/api/moved", "application/json", strings.NewReader(`{"host":"another","mac":"x","address":"https://x.ts.net"}`))
	if err != nil || resp.StatusCode == 200 || ReadMoved(m.dataDir) != nil {
		t.Errorf("%v %v", resp.Status, err)
	}
	if err := m.leave(Moved{Address: "http://evil.example"}); err == nil {
		t.Error("it would follow a plain http address")
	}
}

func TestABackupIsSentOnlyWhenSomethingChanged(t *testing.T) {
	m := newMac(t, "nova")
	runs := ""
	get := func(tag string) *http.Response {
		req, _ := http.NewRequest("GET", m.url+"/api/backup", nil)
		req.Header.Set("If-None-Match", tag)
		req.Header.Set(MacHeader, "Air")
		req.Header.Set(VersionHeader, runs)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	tag := get("").Header.Get("ETag")
	if c := get(tag).StatusCode; c != http.StatusNotModified {
		t.Errorf("nothing changed: %d", c)
	}
	r, _ := m.Room("nova")
	r.Append(t.Context(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{}}})
	if c := get(tag).StatusCode; c != 200 {
		t.Errorf("something changed: %d", c)
	}
	if all := m.copies(); len(all) != 1 || time.Since(all["Air"]) > time.Minute {
		t.Errorf("copies: %v", all)
	}

	// Which of them run this Mac's orchy; an old one doesn't say which it has.
	if m.current() != nil {
		t.Error("nothing is installed here to compare with")
	}
	m.Programs = t.TempDir()
	os.WriteFile(filepath.Join(m.Programs, "orchyd"), []byte("new"), 0o755)
	for _, x := range []struct {
		runs string
		want int
	}{{"", 0}, {m.version(), 1}, {"another", 0}} {
		runs = x.runs
		get(tag)
		if got := m.current(); got == nil || len(got) != x.want {
			t.Errorf("runs %q: up to date are %v", x.runs, got)
		}
	}
}

func TestAVersionThatIsStillTriedIsNotGivenAway(t *testing.T) {
	m := newMac(t, "nova")
	m.Programs = t.TempDir()
	if err := os.WriteFile(filepath.Join(m.Programs, "orchyd"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := release.Trying
	m.Release = func() release.Status { return release.Status{State: state} }
	if st, err := m.state(t.Context()); err != nil || st.Version != "" || m.current() != nil {
		t.Errorf("%+v %v", st, err)
	}
	state = "newest"
	if st, err := m.state(t.Context()); err != nil || st.Version == "" || m.current() == nil {
		t.Errorf("%+v %v", st, err)
	}
	if !m.Quiet(t.Context()) {
		t.Error("nothing is going on")
	}
	path := filepath.Join(t.TempDir(), "rooms.tar.gz")
	if err := m.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if k, err := backup.Read(path); err != nil || len(k.Rooms) != 1 {
		t.Errorf("%+v %v", k, err)
	}
}
