package model

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// On demand, on this Mac's own Claude plan: ORCHY_PLAN=1 go test ./internal/model -run LivePlan -v
func TestLivePlan(t *testing.T) {
	if os.Getenv("ORCHY_PLAN") == "" {
		t.Skip("set ORCHY_PLAN=1 to use a little of this Mac's Claude plan")
	}
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
	defer stop()
	p := NewPlan()
	if err := p.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	schema := json.RawMessage(`{"type":"object","properties":{"what":{"type":"string"}},"required":["what"]}`)
	req := &Request{Model: DefaultDirector, Effort: "medium", System: "You are Morgan. Use your tools as asked.", MaxTokens: 16000,
		Tools:    []Tool{{"look_up", "Look something up.", schema}, {"read_log", "Read a log.", schema}},
		Messages: []Message{{Role: User, Text: "In one step, look up apples and pears and read the log. Then answer with the two numbers and the last word of the log, and which tools you have in all."}}}
	for range 4 {
		r, err := p.Complete(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %q %v %+v $%d", r.Stop, r.Text, r.ToolCalls, r.Usage, r.Micros)
		if r.Stop == EndTurn {
			if !strings.Contains(r.Text, "17") || !strings.Contains(r.Text, "23") || !strings.Contains(strings.ToLower(r.Text), "zebra") {
				t.Errorf("answered %q", r.Text)
			}
			t.Logf("used: %+v", p.Used())
			return
		}
		var res []ToolResult
		for _, c := range r.ToolCalls {
			out := "17"
			if strings.Contains(string(c.Input), "pear") {
				out = "23"
			}
			if c.Name == "read_log" {
				out = strings.Repeat("all is well here\n", 6500) + "zebra" // 110,000 characters
			}
			res = append(res, ToolResult{CallID: c.ID, Content: out})
		}
		req.Messages = append(req.Messages, Message{Role: Assistant, Text: r.Text, ToolCalls: r.ToolCalls, Raw: r.Raw}, Message{Role: User, ToolResults: res})
	}
	t.Error("it never finished")
}
