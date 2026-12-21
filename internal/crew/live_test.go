package crew

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/model"
)

// How real models do at what only they can get right, on demand and for money:
// ORCHY_LIVE=0.50 lets each test spend up to 50 cents on orchy's own key. Read
// what they log; only the plain failures are caught here.
func liveProvider(t *testing.T) (func(pb.Provider) (model.Provider, error), *pb.Money) {
	usd, err := strconv.ParseFloat(os.Getenv("ORCHY_LIVE"), 64)
	if err != nil {
		t.Skip("set ORCHY_LIVE to the dollars each test may spend")
	}
	key, err := keys.Get("anthropic")
	if err != nil {
		t.Fatal(err)
	}
	p := model.NewAnthropic(key, nil)
	return func(pb.Provider) (model.Provider, error) { return p, nil }, micros(usd)
}

func (s *scene) liveFor(d time.Duration, begin func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	over := make(chan struct{})
	s.ctx = ctx
	go func() { begin(ctx); close(over) }()
	s.stop = func() { cancel(); <-over }
}

func (s *scene) logTalk(from int64) {
	for _, l := range fold(s.events()).talk {
		if l.seq > from {
			s.t.Log(l.text)
		}
	}
	s.t.Logf("cost %s", dollars(fold(s.events()).spentSince(time.Time{}, "")))
}

func TestLiveMemory(t *testing.T) {
	provider, most := liveProvider(t)
	s := play(t, 1)
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, SummaryAfterMessages: 5, DigestHour: 1}}}})
	post := func(who, text string) {
		s.add(who, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text}}})
	}
	for _, x := range [][2]string{
		{person, "for the export, always use semicolons between columns. Our accountant's Excel is German and commas break it"},
		{"kai", "The export writes one row per invoice. 14 tests pass."},
		{"rowan", "Rounding is wrong on invoices with three or more VAT rates: each line is rounded before the sum."},
		{"kai", "Cause: round() on each line. Fixed by summing in cents first. The total on invoice 2041 is now 1,190.35, as printed."},
		{person, "nice. don't touch the PDF layout though, legal signed it off"},
		{"kai", "Understood."},
	} {
		post(x[0], x[1])
	}
	for i := range recentTalk {
		post("kai", "Progress on the import, step "+strconv.Itoa(i+1)+" of 30: parsed another bank's file format, tests pass.")
	}
	last := s.events()[len(s.events())-1].Seq
	s.liveFor(3*time.Minute, New(s.r, provider).Run)
	sum := s.until("a summary", 1, func(ev *pb.Event) bool { return ev.GetSummaryWritten() != nil }).GetSummaryWritten().Text
	t.Logf("the summary:\n%s", sum)
	s.write("what goes between the columns in the export, and why?")
	got := s.until("Morgan", 1, func(ev *pb.Event) bool { return ev.ActorId == "morgan" && ev.GetMessagePosted() != nil }).GetMessagePosted().Text
	if !strings.Contains(strings.ToLower(got), "semicolon") || !strings.Contains(sum, "PDF") {
		t.Error("what mattered was lost")
	}
	s.stop()

	c := New(s.r, provider)
	c.now = fold(s.events())
	c.digest(today0(time.Now()).Add(25 * time.Hour))
	ctx := context.Background()
	c.wake(ctx, ctx, "morgan", c.pending["morgan"])
	s.logTalk(last)
	if fold(s.events()).digested.IsZero() {
		t.Error("no digest")
	}
}

// The Director plans a simple task itself and leaves a hard one to the Tech Lead.
func TestLiveTechLead(t *testing.T) {
	provider, most := liveProvider(t)
	for _, x := range []struct{ name, ask, planner string }{
		{"simple", "add a --json flag to `tool list`. it's in list.go, which prints one name a line today, with list_test.go beside it. nothing else there matters", "morgan"},
		{"hard", "move our saved settings from the old text format to a new one that both the app and the sync server read, without losing anyone's settings and with old app versions still working meanwhile. i don't know what files that touches or how the two sides agree on it today", "quinn"},
	} {
		t.Run(x.name, func(t *testing.T) {
			b := &bench{} // Kai never finishes
			s := workshop(t, b, model.NewFake(), nil, 1)
			s.stop()
			s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, FixAttempts: 2, PeerConsults: 2}}}})
			s.add(person, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "quinn", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5", Effort: pb.Effort_EFFORT_HIGH}}}})
			s.liveFor(5*time.Minute, func(ctx context.Context) error {
				c := New(s.r, provider)
				c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
				return c.Run(ctx)
			})
			s.write(x.ask)
			made := s.until("a task", 1, func(ev *pb.Event) bool { return ev.GetTaskCreated() != nil }).GetTaskCreated()
			s.until("Morgan's turn ending", 1, func(ev *pb.Event) bool { return ev.GetRunFinished() != nil && ev.ActorId == "morgan" })
			s.stop()
			t.Logf("the first task: %v", made)
			s.logTalk(0)
			if got := len(made.GetContract().GetCriteria()) > 0; got != (x.planner == "morgan") {
				t.Errorf("%s should have planned it", x.planner)
			}
		})
	}
}

// The Director works out for itself whether a plain message is a question, new
// work or a change to what is under way.
func TestLiveSorting(t *testing.T) {
	provider, most := liveProvider(t)
	for _, x := range []struct{ name, text, want string }{
		{"question", "how's the export coming along?", "answer"},
		{"opinion", "would semicolons have been better than commas, do you think? just curious", "answer"},
		{"change", "actually the columns should be split by semicolons, not commas", "change"},
		{"note", "tell whoever's on it that the sample invoices are in testdata/invoices", "change"},
		{"new work", "the login page takes ages to load, can someone look at that", "queue"},
		{"later", "we should also have a dark mode at some point", "queue"},
		{"idle", "add a --json flag to `tool list`", "start"},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			b := &bench{} // Kai never finishes
			task := []string{"kai: Export invoices as CSV, with commas between the columns"}
			if x.want == "start" {
				task = nil
			}
			s := workshop(t, b, model.NewFake(), nil, 1, task...)
			s.stop()
			s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, FixAttempts: 2, PeerConsults: 2}}}})
			if x.want == "start" {
				s.add("morgan", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_FINISHED, Reason: "shipped"}}})
			}
			last := s.events()[len(s.events())-1].Seq
			s.liveFor(3*time.Minute, func(ctx context.Context) error {
				c := New(s.r, provider)
				c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
				return c.Run(ctx)
			})
			s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{MessageId: "m", Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: x.text}}})
			s.until("Morgan's turn ending", 1, func(ev *pb.Event) bool { return ev.Seq > last && ev.ActorId == "morgan" && ev.GetRunFinished() != nil })
			s.stop()
			got := "answer"
			for _, ev := range s.events() {
				switch {
				case ev.Seq <= last:
				case ev.GetQueueItemAdded() != nil:
					got = "queue"
				case ev.GetGoalStarted() != nil:
					got = "start"
				case ev.GetTaskContractSet() != nil, ev.ActorId == "morgan" && strings.Contains(strings.ToLower(ev.GetMessagePosted().GetText()), "@kai"):
					got = "change"
				}
			}
			s.logTalk(last)
			if got != x.want {
				t.Errorf("%q was taken as %s, not %s", x.text, got, x.want)
			}
		})
	}
}
