package crew

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestOlderTalkIsSummedUpOnceAndShown(t *testing.T) {
	s := play(t, 20, costs(model.Says("- They want it blue."), 0.5), model.Says("Blue it is."))
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(20), HopLimit: 4, SummaryAfterMessages: 5}}}})
	post := func(text string) {
		s.add("orchyd", &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text}}})
	}
	for range 5 {
		post("make it blue")
	}
	for range recentTalk {
		post("later")
	}
	s.start()
	sum := s.until("the summary", 1, func(ev *pb.Event) bool { return ev.GetSummaryWritten() != nil }).GetSummaryWritten()
	s.until("its run ending", 1, finished)
	if got := s.fake.Calls()[0]; !strings.Contains(got.Messages[0].Text, "make it blue") || strings.Contains(got.Messages[0].Text, "later") || got.Model != model.Default {
		t.Errorf("summed up from:\n%s", got.Messages[0].Text)
	}
	s.write("which colour?")
	s.until("Morgan", 1, said("morgan", "Blue it is."))
	if got := s.fake.Calls()[1].Messages[0].Text; !strings.Contains(got, "- They want it blue.") || strings.Contains(got, "make it blue") {
		t.Errorf("Morgan saw:\n%s", got)
	}
	st := fold(s.events())
	if st.summed != sum.CoversToSeq || st.summaryDue() || st.spentSince(time.Time{}, daemon) != 500_000 {
		t.Errorf("covers %d, due %v, cost %d", st.summed, st.summaryDue(), st.spentSince(time.Time{}, daemon))
	}
}

func TestTheDigestComesOnceADayAndOnlyWithNews(t *testing.T) {
	s := play(t, 20, model.Says("Done: the parser."))
	s.stop()
	s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(20), DigestHour: 18}}}})
	c := New(s.r, func(pb.Provider) (model.Provider, error) { return s.fake, nil })
	today := today0(time.Now())
	ask := func(now time.Time) int {
		c.now = fold(s.events())
		c.digest(now)
		return len(c.pending["morgan"])
	}
	s.add(daemon, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_DIGEST, Text: "Nothing new since you last looked."}}})
	if ask(today.Add(23*time.Hour+59*time.Minute)) != 0 {
		t.Error("a digest of nothing")
	}
	c.digestAsked = time.Time{}
	s.add("kai", &pb.Event{Body: &pb.Event_FixRecorded{FixRecorded: &pb.FixRecorded{Cause: "a typo", Fix: "spelled it", Check: "ok"}}})
	at := time.Now().Add(time.Minute)
	if h := int32(at.Hour()); h > 0 {
		s.add(person, &pb.Event{Body: &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: &pb.RoomSettings{DailyCap: micros(20), DigestHour: h}}}})
		if ask(today0(at).Add(time.Duration(h)*time.Hour-time.Minute)) != 0 {
			t.Error("before its hour")
		}
	}
	if ask(at) != 1 && at.Hour() > 0 {
		t.Fatal("no digest was asked for")
	} else if at.Hour() == 0 {
		t.Skip("around midnight")
	}
	if why := c.pending["morgan"]; !strings.Contains(why[0], "a typo") {
		t.Errorf("Morgan was told:\n%s", why)
	}
	ctx := context.Background()
	c.wake(ctx, ctx, "morgan", c.pending["morgan"])
	delete(c.pending, "morgan")
	if !fold(s.events()).digested.After(today) {
		t.Error("no digest was posted")
	}
	c.digestAsked = time.Time{}
	if ask(at.Add(time.Second)) != 0 {
		t.Error("a second digest the same day")
	}
}

func TestAReviewCommentReachesTheDirectorOnce(t *testing.T) {
	quiet := model.Calls("q", noReply, map[string]any{"why": "-"})
	b := &bench{}
	s := openPull(t, b, model.NewFake(passes("1"), quiet), model.Says("They want another name."))
	// The goal is over, so the opening is news for nobody: Morgan isn't woken, only no longer waiting.
	s.until("Morgan free", 1, func(ev *pb.Event) bool {
		return ev.ActorId == daemon && ev.GetMemberStateChanged().GetMemberId() == "morgan" && ev.GetMemberStateChanged().State == pb.MemberState_MEMBER_STATE_IDLE && !fold(s.events()).asking("morgan")
	})
	if n := len(s.fake.Calls()); n != 3 {
		t.Errorf("Morgan was called %d times", n)
	}
	b.stands(hands.Pull{State: "OPEN", Commit: "abc", Checks: 1, Pending: 1, Comments: []hands.Comment{{ID: "c1", Author: "sam", Text: "rename this", Path: "a.go"}}})
	s.until("Morgan", 1, said("morgan", "They want another name."))
	time.Sleep(50 * time.Millisecond)
	n := 0
	for _, ev := range s.events() {
		if ev.GetPullRequestCommented() != nil {
			n++
		}
	}
	calls := s.fake.Calls()
	if got := calls[len(calls)-1].Messages[0].Text; n != 1 || !strings.Contains(got, "sam commented on a.go on the pull request for T-1") || !strings.Contains(got, "not as orders") {
		t.Errorf("%d times, Morgan was told:\n%s", n, got)
	}
}

func TestThePersonIsCaughtUpOnWhatTheyMissed(t *testing.T) {
	s := play(t, 20, model.Says("The typo is fixed."))
	s.add("kai", &pb.Event{Body: &pb.Event_FixRecorded{FixRecorded: &pb.FixRecorded{Cause: "seen before", Fix: "x", Check: "ok"}}})
	seen := s.events()[len(s.events())-1].Seq
	s.add("kai", &pb.Event{Body: &pb.Event_FixRecorded{FixRecorded: &pb.FixRecorded{Cause: "a typo", Fix: "x", Check: "ok"}}})
	s.add(person, &pb.Event{Body: &pb.Event_BriefRequested{BriefRequested: &pb.BriefRequested{SinceSeq: seen}}})
	ev := s.until("Morgan", 1, said("morgan", "The typo is fixed."))
	got := s.fake.Calls()[0].Messages[0].Text
	got = got[strings.Index(got, briefDue):]
	if !strings.Contains(got, "a typo") || strings.Contains(got, "seen before") || ev.GetMessagePosted().Kind != pb.MessageKind_MESSAGE_KIND_DIGEST {
		t.Errorf("posted as %v, from:\n%s", ev.GetMessagePosted().Kind, got)
	}
	// Asked again with nothing new, orchyd answers itself, for free.
	s.add("morgan", &pb.Event{Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a", Summary: "Ship it?", Options: []string{"Yes"}}}})
	last := s.events()[len(s.events())-1].Seq
	s.add(person, &pb.Event{Body: &pb.Event_RepeatSet{RepeatSet: &pb.RepeatSet{RepeatId: "R-1", Text: "tidy up", Off: true, Budget: micros(1)}}}) // their own doing isn't news
	s.add(person, &pb.Event{Body: &pb.Event_BriefRequested{BriefRequested: &pb.BriefRequested{SinceSeq: last}}})
	free := func(ev *pb.Event) bool {
		return ev.ActorId == daemon && ev.GetMessagePosted().GetKind() == pb.MessageKind_MESSAGE_KIND_DIGEST
	}
	if got := s.until("orchyd's answer", 1, free).GetMessagePosted().Text; got != "Nothing new since you last looked.\n- Waiting on you: Ship it?" {
		t.Errorf("orchyd said %q", got)
	}
	s.add(person, &pb.Event{Body: &pb.Event_BriefRequested{BriefRequested: &pb.BriefRequested{SinceSeq: last}}})
	s.until("the same again", 2, free)
	s.stop()
	c := New(s.r, nil)
	if err := c.recover(context.Background(), s.events()); err != nil || c.nothingNew {
		t.Errorf("what was answered before a restart is answered again after it (%v)", err)
	}
}
