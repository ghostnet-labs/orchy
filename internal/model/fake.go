package model

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Fake is a Provider that plays back a script, one step per call, and keeps
// every request it was sent. It covers the cases recordings can't pin down:
// refusals, timeouts, an agent that loops, a limit being hit.
type Fake struct {
	mu    sync.Mutex
	steps []Step
	calls []*Request
}

// Step is one scripted call: after Delay, return Reply or Err.
type Step struct {
	Reply *Response
	Err   error
	Delay time.Duration
}

func NewFake(steps ...Step) *Fake { return &Fake{steps: steps} }

func (f *Fake) Complete(ctx context.Context, req *Request) (*Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	n := len(f.calls)
	if len(f.steps) == 0 {
		f.mu.Unlock()
		return nil, fmt.Errorf("fake provider: call %d has no scripted step", n)
	}
	s := f.steps[0]
	f.steps = f.steps[1:]
	f.mu.Unlock()

	if s.Delay > 0 {
		t := time.NewTimer(s.Delay)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	if s.Err != nil {
		return nil, s.Err
	}
	if req.OnText != nil && s.Reply.Text != "" {
		req.OnText(s.Reply.Text)
	}
	return s.Reply, nil
}

// Calls returns the requests received so far.
func (f *Fake) Calls() []*Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*Request(nil), f.calls...)
}

// Left is the number of scripted steps not yet used.
func (f *Fake) Left() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.steps)
}

// Script helpers.

func Says(text string) Step {
	return Step{Reply: &Response{Text: text, Stop: EndTurn, Usage: Usage{Input: 100, Output: 20}}}
}

func Calls(id, tool string, input any) Step {
	raw, err := json.Marshal(input)
	if err != nil {
		panic(err)
	}
	return Step{Reply: &Response{ToolCalls: []ToolCall{{ID: id, Name: tool, Input: raw}}, Stop: ToolUse, Usage: Usage{Input: 100, Output: 20}}}
}

func Refuses() Step { return Step{Reply: &Response{Stop: Refusal, Usage: Usage{Input: 100}}} }

func Fails(err error) Step { return Step{Err: err} }

func Hangs(d time.Duration) Step { return Step{Delay: d, Err: context.DeadlineExceeded} }

// Repeat scripts the same step n times, for an agent that loops.
func Repeat(s Step, n int) []Step {
	out := make([]Step, n)
	for i := range out {
		out[i] = s
	}
	return out
}
