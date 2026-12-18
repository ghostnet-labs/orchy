package model

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAModelNeedsAPriceToBeUsed(t *testing.T) {
	for _, id := range []string{"claude-opus-4-8", "claude-opus-4-8-20260401", "claude-mythos-5-2", "gpt-6.3-astra", "gpt-6.2-sol-2026-12-01"} {
		if err := CheckModel(id); err != nil {
			t.Errorf("%s refused: %v", id, err)
		}
	}
	for _, c := range Choices() {
		if err := CheckModel(c.ID); err != nil || c.In == 0 || c.Out == 0 {
			t.Errorf("%+v is offered: %v", c, err)
		}
	}
	for _, id := range []string{"claude-opus-99", "claude-3-7-sonnet", "claude-instant-1", "gpt-99", "gpt-6.3-astra-healthcare"} {
		if CheckModel(id) == nil {
			t.Errorf("%s allowed", id)
		}
	}
}

func TestHaikuCostsMoreForALongPrompt(t *testing.T) {
	short, _ := Cost("claude-haiku-5-5", Usage{Input: 10_000, CacheRead: 90_000, Output: 1000})
	long, _ := Cost("claude-haiku-5-5", Usage{Input: 10_000, CacheRead: 90_001, Output: 1000})
	if short != 2400 || long != 12_000 {
		t.Errorf("%d then %d micro-dollars", short, long)
	}
}

func TestFakePlaysTheScriptInOrderAndKeepsRequests(t *testing.T) {
	boom := errors.New("rate limited")
	steps := append([]Step{Says("hi"), Calls("c1", "post_status", map[string]string{"doing": "tests"}), Refuses(), Fails(boom)}, Repeat(Says("again"), 2)...)
	f := NewFake(steps...)
	ctx := context.Background()

	if r, _ := f.Complete(ctx, &Request{Model: "a"}); r.Text != "hi" || r.Stop != EndTurn {
		t.Fatalf("step 1: %+v", r)
	}
	if r, _ := f.Complete(ctx, &Request{Model: "b"}); r.Stop != ToolUse || r.ToolCalls[0].Name != "post_status" || string(r.ToolCalls[0].Input) != `{"doing":"tests"}` {
		t.Fatalf("step 2: %+v", r)
	}
	if r, _ := f.Complete(ctx, &Request{}); r.Stop != Refusal {
		t.Fatalf("step 3: %+v", r)
	}
	if _, err := f.Complete(ctx, &Request{}); !errors.Is(err, boom) {
		t.Fatalf("step 4: %v", err)
	}
	for i := 0; i < 2; i++ {
		if r, _ := f.Complete(ctx, &Request{}); r.Text != "again" {
			t.Fatalf("repeat %d: %+v", i, r)
		}
	}
	if _, err := f.Complete(ctx, &Request{}); err == nil {
		t.Fatal("a call past the script succeeded")
	}
	if c := f.Calls(); len(c) != 7 || c[0].Model != "a" || c[1].Model != "b" {
		t.Fatalf("calls kept: %d", len(c))
	}
	if f.Left() != 0 {
		t.Fatalf("left: %d", f.Left())
	}
}

func TestFakeHangHonoursTheCallersDeadline(t *testing.T) {
	f := NewFake(Hangs(time.Hour))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := f.Complete(ctx, &Request{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("the hang ignored the deadline")
	}
}
