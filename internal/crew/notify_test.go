package crew

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func TestThePersonIsToldOfADecisionOnceThenRemindedOnce(t *testing.T) {
	r, err := room.Open(filepath.Join(t.TempDir(), "r.sqlite"), "r")
	if err != nil {
		t.Fatal(err)
	}
	s := &scene{t: t, r: r, stop: func() {}}
	t.Cleanup(func() { s.stop(); r.Close() })
	s.add(person, &pb.Event{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "shed", Settings: &pb.RoomSettings{DailyCap: micros(1), NeedsYouReminderMinutes: 30}}}})
	ask := func(id string) {
		s.add(daemon, &pb.Event{Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: id, Summary: "Raise it?", Options: []string{"Yes"}}}})
	}
	ask("old") // from before orchyd started
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: "old", Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD}}})

	var mu sync.Mutex
	var got []string
	saw := func(want string) {
		t.Helper()
		for range 400 {
			mu.Lock()
			ok := slices.Contains(got, want)
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("never saw %q in %q", want, got)
	}
	var c *Crew
	s.begin = func(ctx context.Context) error {
		c = New(r, func(pb.Provider) (model.Provider, error) { return model.NewFake(), nil })
		c.every = 5 * time.Millisecond
		note := func(x string) { mu.Lock(); got = append(got, x); mu.Unlock() }
		c.Notify = func(id, title, body string) { note(id + ": " + title + ": " + body) }
		c.Settled = func(id string) { note(id + " settled") }
		return c.Run(ctx)
	}
	// orchyd answers once it is past the record: there is no Director here.
	listening := func(n int) { s.write("anyone?"); s.until("orchyd listening", n, said(daemon, "no Director")) }
	s.start()
	listening(1)
	ask("a")
	saw("a: shed needs you: Raise it?")
	time.Sleep(50 * time.Millisecond)
	s.stop()

	// Half an hour later.
	st := fold(s.events())
	c = New(r, nil)
	c.now = st
	st.approvals[1].at = st.approvals[1].at.Add(-31 * time.Minute)
	for range 2 {
		if err := c.remind(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, ev := range s.events() {
		if x := ev.GetApprovalReminded(); x != nil {
			if n++; x.ApprovalId != "a" {
				t.Errorf("reminded of %s", x.ApprovalId)
			}
		}
	}
	if n != 1 {
		t.Errorf("reminded %d times", n)
	}

	s.start()
	listening(2)
	s.add(daemon, &pb.Event{Body: &pb.Event_ApprovalReminded{ApprovalReminded: &pb.ApprovalReminded{ApprovalId: "a"}}})
	saw("a: shed is still waiting on you: Raise it?")
	s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: "a", Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
	saw("a settled")
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Errorf("told %q", got)
	}
}
