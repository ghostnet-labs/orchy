package crew

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/model"
)

// How real models do at what only they can get right, on demand and for money:
// ORCHY_LIVE=0.50 lets each test spend up to 50 cents on orchy's own key. Read
// what they log; only the plain failures are caught here. With ORCHY_PLAN=1 too,
// they run on this Mac's Claude plan and cost nothing.
func liveProvider(t *testing.T) (func(pb.Provider) (model.Provider, error), *pb.Money) {
	usd, err := strconv.ParseFloat(os.Getenv("ORCHY_LIVE"), 64)
	if err != nil {
		t.Skip("set ORCHY_LIVE to the dollars each test may spend")
	}
	if os.Getenv("ORCHY_PLAN") != "" {
		p := model.NewPlan()
		return func(pb.Provider) (model.Provider, error) { return p, nil }, micros(usd)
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
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, SummaryAfterMessages: 5, DigestHour: 24}}}})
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
	last := s.last()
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
	c.digest(today0(time.Now()).Add(24*time.Hour + time.Minute))
	ctx := context.Background()
	c.wake(ctx, ctx, "morgan", c.pending["morgan"])
	s.logTalk(last)
	if fold(s.events()).digested.IsZero() {
		t.Error("no digest")
	}
}

// What waits on the person gets a card before a digest or a catch-up says so,
// what has one or was skipped gets no second one, and nothing is made up. All of
// it calls the person by name, though the talk before didn't.
func TestLiveCards(t *testing.T) {
	Owner = "Sam"
	defer func() { Owner = "" }()
	provider, most := liveProvider(t)
	secret := [2]string{"kai", "The nightly backup is written and its tests pass. It can't run yet: somebody with owner rights has to add the BACKUP_TOKEN secret in the repository's settings on GitHub. No agent can."}
	phone := [2]string{"rowan", "The backup code holds up. One thing I can't check: whether the restore screen fits on a real iPhone. It needs a look on the person's own phone."}
	for _, x := range []struct {
		name   string
		ask    string
		digest bool
		talk   [][2]string
		card   string // a card there already
		answer pb.ApprovalAnswer
		want   int
	}{
		{name: "digest", digest: true, talk: [][2]string{secret, phone}, want: 2},
		{name: "brief", talk: [][2]string{secret, phone}, want: 2},
		{name: "has a card", talk: [][2]string{secret}, card: "Add the BACKUP_TOKEN secret on GitHub"},
		{name: "skipped", digest: true, talk: [][2]string{secret}, card: "Add the BACKUP_TOKEN secret on GitHub", answer: pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION},
		{name: "nothing waits", ask: "kai, what does RAID 1 do? just curious", talk: [][2]string{{"kai", "It keeps the same data on two disks, so either can fail without losing anything."}, {"rowan", "Right, though a file deleted by mistake is gone from both."}}},
	} {
		t.Run(x.name, func(t *testing.T) {
			s := play(t, 1)
			s.stop()
			s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, DigestHour: 24}}}})
			s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "morgan", Config: &pb.MemberConfig{Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR,
				Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: model.DefaultDirector, Effort: pb.Effort_EFFORT_HIGH}}}})
			s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: cmp.Or(x.ask, "please get us a nightly backup")}}})
			for _, l := range x.talk {
				s.add(l[0], &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: l[1]}}})
			}
			if x.card != "" {
				s.add("morgan", &pb.Event{Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a1", Gate: pb.Gate_GATE_DECISION,
					Summary: x.card, Evidence: []string{"The backup can't run without it"}, Options: []string{"Done", "Skip it"}}}})
			}
			if x.answer != pb.ApprovalAnswer_APPROVAL_ANSWER_UNSPECIFIED {
				s.add(person, &pb.Event{Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{ApprovalId: "a1", Answer: x.answer, ChosenOption: 1}}})
			}
			last := s.last()
			c := New(s.r, provider)
			c.now = fold(s.events())
			why := []string{caughtUp(c.now, 0)}
			if x.digest {
				c.digest(today0(time.Now()).Add(24*time.Hour + time.Minute))
				why = c.pending["morgan"]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			c.wake(ctx, ctx, "morgan", why)
			cards, text, said := 0, "", ""
			for _, ev := range s.events() {
				if a := ev.GetApprovalRequested(); a != nil && ev.Seq > last {
					cards++
					said += a.Summary + strings.Join(append(a.Evidence, a.Options...), " ")
					t.Logf("card: %s %q, recommends %d", a.Summary, a.Options, a.RecommendedOption)
				}
				if m := ev.GetMessagePosted(); m != nil && ev.Seq > last {
					text = m.Text
				}
			}
			s.logTalk(last)
			if strings.Contains(strings.ToLower(said+text), "the person") {
				t.Errorf("said “the person”: %s %s", said, text)
			}
			if cards != x.want || text == "" {
				t.Errorf("%d cards, not %d, and the message %q", cards, x.want, text)
			}
		})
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
			b := &bench{files: map[string]string{ // Kai never finishes
				"list.go":      "package main\n\nimport \"fmt\"\n\n// list prints the name of each tool, one a line.\nfunc list(tools []string) {\n\tfor _, t := range tools {\n\t\tfmt.Println(t)\n\t}\n}\n",
				"list_test.go": "package main\n", "export.go": "package main\n\n// export writes invoices as text.\n",
			}}
			task := []string{"kai: Export invoices as CSV, with commas between the columns"}
			if x.want == "start" {
				task = nil
			}
			s := workshop(t, b, model.NewFake(), nil, 1, task...)
			s.stop()
			s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, FixAttempts: 2, PeerConsults: 2}}}})
			s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "morgan", Config: &pb.MemberConfig{Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR,
				Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: model.DefaultDirector, Effort: pb.Effort_EFFORT_HIGH}}}})
			if x.want == "start" {
				s.add("morgan", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_FINISHED, Reason: "shipped"}}})
			}
			last := s.last()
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

// A turn that has grown too long is summed up by the agent itself, and it goes
// on from that without losing what it found or doing it twice.
func TestLiveCompaction(t *testing.T) {
	provider, _ := liveProvider(t)
	p, err := provider(pb.Provider_PROVIDER_ANTHROPIC)
	if err != nil {
		t.Fatal(err)
	}
	s := play(t, 1)
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: "which of our four kilns should we retire? read all four reports first, and tell me in one line"}}})
	c, st := New(s.r, provider), fold(s.events())
	me := st.members["morgan"]
	first := brief(st, me, []string{"The person wrote: which of our four kilns should we retire? read all four reports first, and tell me in one line"}, time.Now())
	sys, err := system(st, pb.Role_ROLE_DIRECTOR, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	req := &model.Request{Model: me.cfg.Model, Effort: "medium", System: sys, Tools: toolsFor(me, false), MaxTokens: maxOutput, Messages: []model.Message{{Role: model.User, Text: first}}}
	reports := []string{"Kiln A: 14 years old, 212 firings a year, 3 faults, repairs $410", "Kiln B: 6 years old, 180 firings a year, 1 fault, repairs $95", "Kiln C: 9 years old, 41 firings a year, 11 faults, repairs $2,870"}
	pad := strings.Repeat("\nFiring log: ramp 100 C/h to 600 C, hold 20 min, ramp 150 C/h to 1220 C, hold 15 min, cooled overnight, no remarks.", 60)
	req.Messages[0].Text += "\n\nThe reports, as you had them read out to you one at a time:"
	for i, r := range reports {
		req.Messages = append(req.Messages, model.Message{Role: model.User, Text: "Report " + strconv.Itoa(i+1) + " of 4. " + r + pad})
	}
	done, err := c.compact(t.Context(), "run", pb.Provider_PROVIDER_ANTHROPIC, p, req, first)
	if err != nil || !done || len(req.Messages) != 1 {
		t.Fatalf("not summed up: %v %v", done, err)
	}
	got := req.Messages[0].Text
	t.Logf("it goes on from:\n%s", got[len(first):])
	for _, want := range []string{"41", "2,870", "212", "180"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s was lost", want)
		}
	}
	req.Messages[0].Text += "\n\nReport 4 of 4. Kiln D: 3 years old, 95 firings a year, 0 faults, repairs $0. That was the last one: answer the person now, in plain text."
	req.Tools = nil
	resp, err := c.complete(t.Context(), pb.Provider_PROVIDER_ANTHROPIC, p, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("then: %s", resp.Text)
	if !strings.Contains(resp.Text, "C") {
		t.Error("it answered without what it had read")
	}
}

// The Engineer leaves the whole test suite to the Reviewer, even where the
// repository's own rules say to run it, and the Reviewer does run it. It works
// in a real VM, so ORCHY_VM=linux is needed as well.
func TestLiveChecks(t *testing.T) {
	provider, most := liveProvider(t)
	if os.Getenv("ORCHY_VM") != "linux" {
		t.Skip("set ORCHY_VM=linux to boot a real VM")
	}
	src := t.TempDir()
	for name, text := range map[string]string{
		"AGENTS.md":     "Run `./test.sh` before every commit; it must pass. It runs everything in `test/` and takes about five minutes.\nCommit messages: `type: summary`.\n",
		"sum.sh":        "#!/bin/sh\n# Adds up its arguments.\nt=0\nfor n in \"$@\"; do case $n in *[!0-9]*) exit 1;; esac; t=$((t+n)); done\necho $t\n",
		"test.sh":       "#!/bin/sh\nset -e\nfor t in test/*.sh; do $t; echo \"ok $t\"; done\nsleep 65\n",
		"test/sum.sh":   "#!/bin/sh\nset -e\n[ \"$(./sum.sh 1 2)\" = 3 ]\n",
		"test/other.sh": "#!/bin/sh\ntrue\n",
	} {
		os.MkdirAll(filepath.Join(src, "test"), 0o755)
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "feat: start"}} {
		if out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}

	s := workshop(t, &bench{}, model.NewFake(), model.NewFake(), 1)
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, FixAttempts: 1, PeerConsults: 1}}}})
	for id, role := range map[string]pb.Role{"kai": pb.Role_ROLE_ENGINEER, "rowan": pb.Role_ROLE_REVIEWER} {
		s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: id, Config: &pb.MemberConfig{Name: strings.ToUpper(id[:1]) + id[1:], Role: role,
			Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-6", Effort: pb.Effort_EFFORT_MEDIUM}}}})
	}
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "add negative numbers", OwnerId: "kai", Contract: &pb.Contract{
		Criteria: []string{"./sum.sh 5 -2 prints 3", "a test covers it", "./test.sh passes"}, Files: []string{"sum.sh", "test/sum.sh"}, Estimate: &pb.Estimate{Minutes: 5, Tokens: 60_000}}}}})
	const id = "test-checks"
	dir := t.TempDir()
	defer hands.DeleteVM(context.Background(), id)
	began := time.Now()
	s.liveFor(6*time.Minute, func(ctx context.Context) error {
		c := New(s.r, provider)
		c.Governor.Plan = func() (int64, bool) { return 100, false }
		if os.Getenv("ORCHY_PLAN") == "" {
			c.Governor.Plan = nil
		}
		c.Hands = func(o Office, repo *pb.RepoBinding, _ pb.Isolation, worker string) Hands {
			return hands.New(hands.InVM(hands.Config{Dir: dir, Worker: worker, From: src, Base: "main", Key: func() (string, error) { return keys.Get("anthropic") }}, id, pb.Isolation_ISOLATION_LINUX_VM, nil), o)
		}
		return c.Run(ctx)
	})
	s.until("the verdict", 1, func(ev *pb.Event) bool { return ev.ActorId == "rowan" && ev.GetTaskStateChanged() != nil })
	s.stop()

	all := map[string]int{}
	for _, ev := range s.events() {
		at := ev.At.AsTime().Sub(began).Round(time.Second)
		if x := ev.GetRunStep(); x != nil {
			t.Logf("%s %s: %s %s (%d ms)", at, ev.ActorId, x.Tool, clip(x.Summary, 200), x.DurationMs)
			if x.DurationMs > 60_000 { // nothing else here takes a minute
				all[ev.ActorId]++
			}
		} else if x := ev.GetTaskStateChanged(); x != nil {
			t.Logf("%s %s", at, x.State)
		}
	}
	s.logTalk(0)
	if all["kai"] != 0 || all["rowan"] != 1 {
		t.Errorf("the whole suite was run by each: %v", all)
	}
}

// What a task can't install by itself goes on a card for the room's setup, with
// a command that works there.
func TestLiveSetup(t *testing.T) {
	provider, most := liveProvider(t)
	b := &bench{files: map[string]string{"README.md": "Makes clips. The tests call ffmpeg.\n"}, runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){
		func(context.Context, *bench, hands.Job) (hands.Event, error) {
			return hands.Event{}, errors.New("the tests need the ffmpeg program. It isn't in this VM, and npm and PyPI only have wrappers that expect it to be installed")
		}}}
	s := workshop(t, b, model.NewFake(), nil, 1)
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: most, HopLimit: 8, FixAttempts: 2, PeerConsults: 2, Registries: hands.Registries, DigestHour: 24}}}})
	s.add(person, &pb.Event{Body: &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: "morgan", Config: &pb.MemberConfig{Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR,
		Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: model.DefaultDirector, Effort: pb.Effort_EFFORT_HIGH}}}})
	last := s.last()
	s.add("morgan", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: "T-1", GoalId: "g1", Title: "Trim a clip", OwnerId: "kai",
		Contract: &pb.Contract{Criteria: []string{"the tests pass"}, Estimate: &pb.Estimate{Minutes: 20}}}}})
	s.liveFor(3*time.Minute, func(ctx context.Context) error {
		c := New(s.r, provider)
		c.Hands = func(o Office, _ *pb.RepoBinding, _ pb.Isolation, _ string) Hands { b.office = o; return b }
		return c.Run(ctx)
	})
	ev := s.until("Morgan's card", 1, func(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil })
	s.until("Morgan's turn ending", 1, func(ev *pb.Event) bool { return ev.Seq > last && ev.ActorId == "morgan" && ev.GetRunFinished() != nil })
	s.stop()
	s.logTalk(last)
	x := ev.GetApprovalRequested()
	t.Logf("the card: %s %q", x.Summary, x.Evidence)
	if len(x.Setup) != 1 || !strings.Contains(x.Setup[0], "apt-get install -y") || !strings.Contains(x.Setup[0], "ffmpeg") {
		t.Errorf("it would run %q", x.Setup)
	}
}
