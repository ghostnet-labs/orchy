package main

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/server"
)

func TestTheQueueAndPausingFromTheCommandLine(t *testing.T) {
	srv, err := server.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, id := range []string{"shed", "barn"} {
		r, err := srv.CreateRoom(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Append(t.Context(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: strings.ToUpper(id)}}}); err != nil {
			t.Fatal(err)
		}
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	var out bytes.Buffer
	s := &setup{addr: strings.TrimPrefix(ts.URL, "http://"), out: &out}
	do := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := s.work(args); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return out.String()
	}
	do("queue", "Shed", "add", "paint")
	do("queue", "shed", "add", "sweep")
	do("queue", "shed", "add", "fix the roof")
	do("queue", "shed", "move", "3", "1")
	do("queue", "shed", "edit", "2", "paint it blue")
	do("queue", "shed", "cancel", "3")
	if got := do("queue", "shed", "urgent", "2"); got != "1. paint it blue  (urgent)\n2. fix the roof\n" {
		t.Errorf("the Queue:\n%s", got)
	}
	for _, bad := range [][]string{{"queue"}, {"queue", "nowhere"}, {"queue", "shed", "cancel", "9"}, {"queue", "shed", "dance"}, {"dance"}} {
		if s.work(bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}

	paused := func() (n int) {
		rooms, err := s.rooms()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rooms {
			if r.Paused {
				n++
			}
		}
		return n
	}
	do("pause", "barn")
	do("pause")
	if paused() != 2 {
		t.Error("not every room was paused")
	}
	if do("resume"); paused() != 1 {
		t.Error("resuming them all took up the one paused on its own, or neither")
	}
	if do("resume", "barn"); paused() != 0 {
		t.Error("barn is still paused")
	}

	file := filepath.Join(t.TempDir(), "crew.json")
	if err := os.WriteFile(file, []byte(`{"members":{"quinn":{"name":"Quinn","role":"ROLE_TECH_LEAD","provider":"PROVIDER_ANTHROPIC","model":"claude-opus-5-5"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	do("crew", "shed", "set", file)
	copied := do("crew", "shed")
	if err := os.WriteFile(file, []byte(copied), 0o600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(copied, "ROLE_TECH_LEAD") {
		t.Errorf("the crew:\n%s", copied)
	}
}
