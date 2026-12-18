package server

import (
	"context"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestUsageAddsUpTheMonthAcrossRealRooms(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	spend := func(id, run string, p pb.Provider, micros int64) {
		r, err := s.CreateRoom(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range []*pb.Event{
			{RunId: run, Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{Provider: p}}},
			{RunId: run, Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: &pb.Money{Micros: micros}}}},
		} {
			ev.ActorId = "kai"
			if _, err := r.Append(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	spend("a", "1", pb.Provider_PROVIDER_ANTHROPIC, 1_500_000)
	spend("b", "2", pb.Provider_PROVIDER_ANTHROPIC, 500_000)
	spend("b", "3", pb.Provider_PROVIDER_OPENAI, 250_000)
	spend("demo-x", "4", pb.Provider_PROVIDER_ANTHROPIC, 9_000_000) // a script, not money
	if err := s.setLimit(&pb.SetMonthlyLimit{Provider: pb.Provider_PROVIDER_ANTHROPIC, Limit: &pb.Money{Micros: 100_000_000}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	got, err := s.Usage(ctx, now)
	if err != nil || got[0].Spent != 2 || got[0].Limit != 100 || got[1].Spent != 0.25 || got[1].Limit != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if next, err := s.Usage(ctx, got[0].Resets); err != nil || next[0].Spent != 0 || next[0].Limit != 100 {
		t.Errorf("after the reset: %+v %v", next, err)
	}
	if s.setLimit(&pb.SetMonthlyLimit{Provider: pb.Provider_PROVIDER_ANTHROPIC, Limit: &pb.Money{Micros: -1}}) == nil {
		t.Error("a negative limit was taken")
	}
}

func TestTheMonthIsCountedInUTC(t *testing.T) {
	// 5:30 pm on the 31st in Denver is already the next month.
	from, to := month(time.Date(2026, 12, 31, 17, 30, 0, 0, time.FixedZone("MST", -7*3600)))
	if from != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) || to != time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC) {
		t.Errorf("%v to %v", from, to)
	}
}
