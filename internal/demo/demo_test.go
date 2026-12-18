package demo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// The whole script plays into a real room, and the crew answers the person.
func TestScriptPlaysAndAnswersApproval(t *testing.T) {
	r, err := room.Open(filepath.Join(t.TempDir(), "demo.sqlite"), "demo")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go Run(ctx, r, 200)

	waitFor := func(what string, ok func(*pb.Event) bool) {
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
	waitFor("the PR approval request", func(ev *pb.Event) bool { return ev.GetApprovalRequested() != nil })
	waitFor("T-15 falling behind", func(ev *pb.Event) bool { return ev.GetTaskBehind() != nil })

	r.Append(ctx, &pb.Event{ActorId: you, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
		ApprovalId: "a1", Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}})
	waitFor("the PR being opened", func(ev *pb.Event) bool { return ev.GetGateExecuted() != nil })

	r.Append(ctx, &pb.Event{ActorId: you, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
		MessageId: "m1", Text: "@kai how is it going?", Mentions: []string{"kai"}}}})
	waitFor("Kai's reply", func(ev *pb.Event) bool {
		return ev.ActorId == kai && ev.GetMessagePosted() != nil
	})
	out, _ := r.Output(ctx, "run-t14", 100)
	if len(out) < 5 {
		t.Fatalf("run-t14 output: %d chunks", len(out))
	}
}
