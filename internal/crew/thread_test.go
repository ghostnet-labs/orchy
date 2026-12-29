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

// reply is the person answering an event, as orchyd's server records it.
func (s *scene) reply(to *pb.Event, text string) {
	in := to.ThreadId
	if in == "" {
		in = to.Id
	}
	s.add(person, &pb.Event{ThreadId: in, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{MessageId: "m", Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text, ReplyTo: to.Id}}})
}

func TestAReplyWakesWhoeverSaidItAndIsAnsweredInTheThread(t *testing.T) {
	s := play(t, 5, model.Says("The tests cover the empty list."), model.Says("Yes, twice."), model.Says("It was only that one."))
	s.write("@rowan what do the tests cover?")
	first := s.until("Rowan's answer", 1, said("rowan", "The tests cover"))
	if first.ThreadId != "" || first.GetMessagePosted().ReplyTo != "" {
		t.Errorf("an answer to a plain message is in thread %q", first.ThreadId)
	}
	s.reply(first, "did you run them?")
	mine := s.until("the reply", 1, said(person, "did you run them?"))
	second := s.until("Rowan's second answer", 1, said("rowan", "Yes, twice."))
	if second.ThreadId != first.Id || second.GetMessagePosted().ReplyTo != mine.Id {
		t.Errorf("answered in thread %q to %q, not in %q to %q", second.ThreadId, second.GetMessagePosted().ReplyTo, first.Id, mine.Id)
	}
	got := s.fake.Calls()[1].Messages[0].Text
	if want := "It answers this: Rowan: The tests cover the empty list."; !strings.Contains(got, want) {
		t.Errorf("Rowan wasn't told %q", want)
	}

	// An answer to one's own message goes to whoever is in the thread.
	s.reply(mine, "and nothing failed?")
	third := s.until("Rowan's third answer", 1, said("rowan", "It was only that one."))
	if third.ThreadId != first.Id {
		t.Errorf("answered in thread %q", third.ThreadId)
	}
	got = s.fake.Calls()[2].Messages[0].Text
	for _, want := range []string{"did you run them?", "Also in that thread, oldest first:\n  - Rowan: The tests cover", "  - Rowan: Yes, twice."} {
		if !strings.Contains(got, want) {
			t.Errorf("Rowan wasn't told %q", want)
		}
	}
}

func TestOnlyWhatIsAllInOneThreadIsAnsweredThere(t *testing.T) {
	s := fold([]*pb.Event{
		{Seq: 1, Id: "A", ActorId: "rowan", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "a"}}},
		{Seq: 2, Id: "B", ActorId: person, ThreadId: "A", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "b", ReplyTo: "A"}}},
		{Seq: 3, Id: "C", ActorId: person, ThreadId: "A", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "c", ReplyTo: "B"}}},
		{Seq: 4, Id: "D", ActorId: person, ThreadId: "X", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "d", ReplyTo: "X"}}},
	})
	b, c, d := "- The person wrote: b\n  "+underThis+"B.", "- The person wrote: c\n  "+underThis+"C.", "- The person wrote: d\n  "+underThis+"D."
	for _, x := range []struct {
		want string
		why  []string
	}{
		{"C", []string{b, c}},
		{"", []string{b, d}},
		{"", []string{b, "- The person wrote: something else"}},
		{"B", []string{b, "- Kai handed in T-1"}},
		{"B", cutOff([]string{b}, "the cap is reached")},
		{"", []string{"- Kai handed in T-1"}},
	} {
		got := ""
		if l := s.answering(x.why); l != nil {
			got = l.id
		}
		if got != x.want {
			t.Errorf("%q is answered under %q, not %q", x.why, got, x.want)
		}
	}
}

func TestSomeoneCodingAnswersInTheThread(t *testing.T) {
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
		for told := 0; told == 0 && ctx.Err() == nil; time.Sleep(time.Millisecond) {
			b.mu.Lock()
			told = len(b.steers)
			b.mu.Unlock()
		}
		if _, err := b.office.Use(ctx, j.Run, toolCall("answer", `{"text":"Yes, half done."}`)); err != nil {
			t.Error(err)
		}
		return handsIn(ctx, b, j)
	}}}
	s := workshop(t, b, model.NewFake(), model.NewFake(), 5, "kai: Write the parser")
	s.until("Kai coding", 1, func(ev *pb.Event) bool { return ev.ActorId == "kai" && ev.GetRunStarted() != nil })
	task := s.until("the task", 1, func(ev *pb.Event) bool { return ev.GetTaskCreated() != nil })
	s.reply(task, "@kai is it going well?")
	if got := s.until("Kai's answer", 1, said("kai", "Yes, half done.")); got.ThreadId != task.Id {
		t.Errorf("answered in thread %q, not %q", got.ThreadId, task.Id)
	}
}
