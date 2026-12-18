package demo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func waitFor(t *testing.T, ctx context.Context, r *room.Room, what string, ok func(*pb.Event) bool) {
	t.Helper()
	for ctx.Err() == nil {
		evs, _ := r.Since(ctx, 0, -1)
		for _, ev := range evs {
			if ok(ev) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never saw %s", what)
}

// Every scenario plays into a real room, asks for its decision, and the crew
// acts on the person's approval and answers a message.
func TestScenariosPlayAndAnswer(t *testing.T) {
	for _, sc := range Scenarios {
		t.Run(sc.ID, func(t *testing.T) {
			r, err := room.Open(filepath.Join(t.TempDir(), "r.sqlite"), sc.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			go Play(ctx, r, sc, 200)
			time.Sleep(50 * time.Millisecond)
			if n := int(r.LastSeq()); n != len(sc.Seed()) {
				t.Fatalf("it played to event %d with nobody watching", n)
			}
			_, sub, err := r.Subscribe(ctx, 0, true)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Unsubscribe(sub)

			var approval string
			waitFor(t, ctx, r, "an approval request", func(ev *pb.Event) bool {
				approval = ev.GetApprovalRequested().GetApprovalId()
				return approval != ""
			})
			if sc.Approvals[approval] == nil {
				t.Fatalf("no answer scripted for approval %s", approval)
			}
			// Asking why gets a reason, and the decision still waits on the person.
			r.Append(ctx, &pb.Event{ActorId: you, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
				ApprovalId: approval, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY}}})
			waitFor(t, ctx, r, "the reason", func(ev *pb.Event) bool {
				return sc.Why[approval] != "" && ev.GetMessagePosted().GetText() == sc.Why[approval]
			})
			if sum, _ := r.Summarize(ctx); sum.Needs != 1 {
				t.Fatalf("after asking why, %d decisions wait; want 1", sum.Needs)
			}
			r.Append(ctx, &pb.Event{ActorId: you, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
				ApprovalId: approval, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
			waitFor(t, ctx, r, "the crew acting on the approval", func(ev *pb.Event) bool {
				return ev.GetDecisionMade().GetDecisionId() == "d2" || ev.GetGateExecuted() != nil
			})
			r.Append(ctx, &pb.Event{ActorId: you, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
				MessageId: "m1", Text: "@kai how is it going?", Mentions: []string{"kai"}}}})
			waitFor(t, ctx, r, "Kai's reply", func(ev *pb.Event) bool {
				return ev.ActorId == kai && ev.GetMessagePosted() != nil
			})
			if out, _ := r.Output(ctx, sc.IdleRun, 100); len(out) == 0 {
				t.Fatalf("no output on %s", sc.IdleRun)
			}
			if sum, _ := r.Summarize(ctx); sum.Name == sc.ID || sum.Goal == "" {
				t.Fatalf("summary: %+v", sum)
			}
		})
	}
}
