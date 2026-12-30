package follow

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/server"
)

func studio(t *testing.T) (*server.Server, *url.URL) {
	t.Helper()
	s, err := server.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(s.Handler())
	t.Cleanup(func() { web.CloseClientConnections(); web.Close(); s.Close() })
	of, err := Address(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	return s, of
}

func TestAnotherMacShowsWhatWaits(t *testing.T) {
	s, of := studio(t)
	r, err := s.CreateRoom("nova")
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []*pb.Event{
		{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "nova"}}},
		{ActorId: "morgan", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a1", Summary: "Open the PR?"}}},
	} {
		if _, err := r.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var got []string
	did := func(x string) { mu.Lock(); got = append(got, x); mu.Unlock() }
	m := &Mac{Of: of, Version: "mine", Menu: func(on bool) { did(map[bool]string{true: "menu on", false: "menu off"}[on]) },
		Post: func(n server.Notice) error { did("post " + n.ID + ": " + n.Body); return nil }, Remove: func(id string) error { did("remove " + id); return nil },
		Update: func(context.Context, string) error { did("update"); return nil }}
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { m.Run(ctx); close(over) }()
	until := func(want string) {
		t.Helper()
		for range 500 {
			mu.Lock()
			ok := slices.Contains(got, want)
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("never %q, only %q", want, got)
	}
	until("menu off")
	until("post a1: Open the PR?") // it was waiting before this Mac came
	s.Show(server.Notice{ID: "a2", Body: "Merge?", Card: true})
	until("post a2: Merge?")
	s.Show(server.Notice{ID: "a1", Gone: true})
	until("remove a1")
	stop()
	<-over
	if slices.Contains(got, "update") {
		t.Error("it updated from a build that isn't installed")
	}
}

func TestOnlyThisMacsProgramsArePassedOn(t *testing.T) {
	_, of := studio(t)
	relay := httptest.NewServer(Relay(of))
	defer relay.Close()
	here := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, c := range []struct {
		path, host, origin string
		want               int
	}{
		{"/api/rooms", "", "", 200},
		{"/api/rooms", "evil.example", "", 403},         // DNS rebinding
		{"/api/rooms", "", "https://evil.example", 403}, // a page elsewhere
		{"/ws", "", "http://127.0.0.1:7477", 403},       // or one that claims to be ours
		{"/?room=nova", "", "", http.StatusFound},       // a person's browser
		{"/mac.tar.gz", "", "", http.StatusFound},
	} {
		req, _ := http.NewRequest("GET", relay.URL+c.path, nil)
		if c.host != "" {
			req.Host = c.host
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		resp, err := here.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s as %q from %q: %d, want %d", c.path, c.host, c.origin, resp.StatusCode, c.want)
		}
		if to := resp.Header.Get("Location"); c.path == "/?room=nova" && to != of.String()+"/?app=1&room=nova" {
			t.Errorf("sent to %s", to)
		}
	}
}

func TestItBecomesTheVersionItFollows(t *testing.T) {
	s, of := studio(t)
	there, bin := t.TempDir(), t.TempDir()
	os.WriteFile(there+"/orchyd", []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(bin+"/orchyd", []byte("old"), 0o755)
	s.Programs = there
	want, _ := programs.Version(there + "/orchyd")
	if err := Update(t.Context(), of, "another", bin, bin+"/Orchy.app"); err == nil {
		t.Error("it took a version it wasn't told of")
	}
	if b, _ := os.ReadFile(bin + "/orchyd"); string(b) != "old" {
		t.Error("and put it in place")
	}
	if err := Update(t.Context(), of, want, bin, bin+"/Orchy.app"); err != nil {
		t.Fatal(err)
	}
	if got, _ := programs.Version(bin + "/orchyd"); got != want {
		t.Error("it is still the old one")
	}
	if left, _ := filepath.Glob(bin + "/.orchy-*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestAddress(t *testing.T) {
	for text, ok := range map[string]bool{"https://studio.x.ts.net": true, "https://studio.x.ts.net/": true, "http://127.0.0.1:1": true, "http://studio.x.ts.net": false, "studio": false, "https://a/b": false, "": false} {
		if _, err := Address(text); (err == nil) != ok {
			t.Errorf("%q: %v", text, err)
		}
	}
	if u, _ := Address("https://a.ts.net/"); !strings.HasSuffix(Page(u, ""), "ts.net/?app=1") {
		t.Error(Page(u, ""))
	}
}
