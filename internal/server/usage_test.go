package server

import (
	"context"
	"errors"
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
	// $2 of orchy's and $90 left of $100 means $8 went elsewhere, for this month.
	left := func(usd int64) error {
		return s.setBalance(ctx, &pb.SetBalance{Provider: pb.Provider_PROVIDER_ANTHROPIC, Left: &pb.Money{Micros: usd * 1_000_000}}, now)
	}
	if err := left(90); err != nil || left(101) == nil {
		t.Fatalf("a balance: %v", err)
	}
	if got, err := s.Usage(ctx, now); err != nil || got[0].Elsewhere != 8 || got[0].Checked == nil || got[1].Checked != nil {
		t.Errorf("with a balance: %+v %v", got, err)
	}
	if next, err := s.Usage(ctx, got[0].Resets); err != nil || next[0].Elsewhere != 0 || next[0].Checked != nil {
		t.Errorf("last month's balance was kept: %+v %v", next, err)
	}
	if err := left(98); err != nil { // none of it elsewhere
		t.Fatal(err)
	}
	var told []string
	watch := func() {
		if err := s.WatchMonth(ctx, time.Now(), func(_, title, _ string) { told = append(told, title) }); err != nil {
			t.Fatal(err)
		}
	}
	for _, usd := range []int64{100, 100, 2, 2} { // far from it, then all of it
		if err := s.setLimit(&pb.SetMonthlyLimit{Provider: pb.Provider_PROVIDER_ANTHROPIC, Limit: &pb.Money{Micros: usd * 1_000_000}}); err != nil {
			t.Fatal(err)
		}
		watch()
	}
	if len(told) != 1 || told[0] != "Your monthly Anthropic limit is used up" {
		t.Errorf("told %q", told)
	}
	if s.setLimit(&pb.SetMonthlyLimit{Provider: pb.Provider_PROVIDER_ANTHROPIC, Day: 32}) == nil {
		t.Error("the 32nd was taken")
	}
	if s.setLimit(&pb.SetMonthlyLimit{Provider: pb.Provider_PROVIDER_ANTHROPIC, Limit: &pb.Money{Micros: -1}}) == nil {
		t.Error("a negative limit was taken")
	}
}

func TestAMonthStartsOverOnItsDay(t *testing.T) {
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	for _, x := range []struct {
		now      time.Time
		day      int
		from, to time.Time
	}{
		// 5:30 pm on the 31st in Denver is already the next month.
		{time.Date(2026, 12, 31, 17, 30, 0, 0, time.FixedZone("MST", -7*3600)), 1, at(2027, 1, 1), at(2027, 2, 1)},
		{at(2026, 12, 19), 8, at(2026, 12, 8), at(2027, 1, 8)},
		{at(2027, 1, 7), 8, at(2026, 12, 8), at(2027, 1, 8)},
		{at(2027, 1, 8), 8, at(2027, 1, 8), at(2027, 2, 8)},
		{at(2027, 3, 1), 31, at(2027, 2, 28), at(2027, 3, 31)},
		{at(2026, 12, 19), 0, at(2026, 12, 1), at(2027, 1, 1)},
	} {
		if from, to := month(x.now, x.day); from != x.from || to != x.to {
			t.Errorf("on %v from day %d: %v to %v", x.now, x.day, from, to)
		}
	}
}

func TestTheClaudePlanIsUsedOnlyWhereItCanBe(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	set := func(on bool, share int32, api bool) error {
		return s.setClaudePlan(t.Context(), &pb.SetClaudePlan{On: on, Share: share, ThenApi: api})
	}
	if on, share, api := s.ClaudePlan(); on || share != 70 || api {
		t.Errorf("before it is set: %v %d %v", on, share, api)
	}
	s.PlanReady = func(context.Context) error { return errors.New("not signed in") }
	if set(true, 0, false) == nil {
		t.Error("turned on without a plan")
	}
	s.PlanReady = func(context.Context) error { return nil }
	if set(true, 101, false) == nil {
		t.Error("a share of 101% was taken")
	}
	if err := set(true, 50, true); err != nil {
		t.Error(err)
	}
	if on, share, api := s.ClaudePlan(); !on || share != 50 || !api {
		t.Errorf("after: %v %d %v", on, share, api)
	}
}
