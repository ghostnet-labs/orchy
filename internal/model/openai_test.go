package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// script answers each call with the next reply, and keeps what was sent. The
// replies follow OpenAI's API reference; none was recorded from the real API.
type script struct {
	t       *testing.T
	status  int
	replies []string
	sent    []map[string]any
}

func (s *script) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer the-key" {
		s.t.Errorf("called %s with %q", r.URL, r.Header.Get("Authorization"))
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.t.Fatal(err)
	}
	s.sent = append(s.sent, body)
	reply := s.replies[0]
	s.replies = s.replies[1:]
	kind := "application/json"
	if s.status == 200 { // a reply comes as a stream, whole in its last event
		var got struct{ Status string }
		json.Unmarshal([]byte(reply), &got)
		ev := "response." + got.Status
		reply = `event: response.output_text.delta
data: {"type":"response.output_text.delta","delta":"Th","item_id":"msg_1","content_index":0,"output_index":0,"sequence_number":1,"logprobs":[]}

event: ` + ev + `
data: {"type":"` + ev + `","sequence_number":2,"response":` + strings.ReplaceAll(strings.ReplaceAll(reply, "\n", ""), "\t", "") + "}\n\n"
		kind = "text/event-stream"
	}
	return &http.Response{StatusCode: s.status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
}

func reply(status, output, rest string) string {
	return `{"id":"resp_1","object":"response","status":"` + status + `","model":"gpt-6.3-astra","output":[` + output + `],
		"usage":{"input_tokens":12000,"input_tokens_details":{"cached_tokens":4000,"cache_write_tokens":7000},"output_tokens":100,"output_tokens_details":{"reasoning_tokens":60},"total_tokens":12100}` + rest + `}`
}

const (
	thinking = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"sealed"}`
	answer   = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"Three.","annotations":[]}]}`
)

func call(id, state string) string {
	return `{"type":"function_call","id":"fc_` + id + `","call_id":"` + id + `","name":"read_board","arguments":"{\"state\":\"` + state + `\"}","status":"completed"}`
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sameJSON(t *testing.T, what string, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if g, w := asJSON(t, got), asJSON(t, w); g != w {
		t.Errorf("%s:\n got %s\nwant %s", what, g, w)
	}
}

func TestOpenAIToolRoundTrip(t *testing.T) {
	s := &script{t: t, status: 200, replies: []string{
		reply("completed", thinking+","+call("c1", "open")+","+call("c2", "done"), ""),
		reply("completed", answer, "")}}
	o := NewOpenAI("the-key", s)
	schema := `{"type":"object","properties":{"state":{"type":"string"},"owner":{"type":"string"}},"required":["state"]}`
	req := &Request{Model: "gpt-6.3-astra", Effort: "xhigh", MaxTokens: 2000, System: "You run a small crew.",
		Messages: []Message{{Role: User, Text: "How many tasks?"}},
		Tools:    []Tool{{Name: "read_board", Description: "The crew's tasks.", Schema: json.RawMessage(schema)}}}
	ctx := context.Background()
	first, err := o.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	asked := `{"role":"developer","content":"You run a small crew."},{"role":"user","content":"How many tasks?"}`
	sameJSON(t, "first request", s.sent[0], `{"model":"gpt-6.3-astra","max_output_tokens":2000,"reasoning":{"effort":"xhigh"},"store":false,"stream":true,"service_tier":"default",
		"tools":[{"type":"function","name":"read_board","description":"The crew's tasks.","strict":false,"parameters":`+schema+`}],"input":[`+asked+`]}`)
	if first.Stop != ToolUse || len(first.ToolCalls) != 2 || first.ToolCalls[0].ID != "c1" || first.ToolCalls[1].ID != "c2" ||
		first.ToolCalls[1].Name != "read_board" || string(first.ToolCalls[1].Input) != `{"state":"done"}` {
		t.Fatalf("want two read_board calls, got %+v", first)
	}

	req.Messages = append(req.Messages, Message{Role: Assistant, Raw: first.Raw},
		Message{Role: User, Text: "Be quick.", ToolResults: []ToolResult{{CallID: "c1", Content: "T-1, T-2"}, {CallID: "c2", Content: "no such state", IsError: true}}})
	second, err := o.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	// The model's own turn goes back whole, its sealed reasoning included.
	sameJSON(t, "second input", s.sent[1]["input"], `[`+asked+`,`+thinking+`,`+call("c1", "open")+`,`+call("c2", "done")+`,
		{"type":"function_call_output","call_id":"c1","output":"T-1, T-2"},{"type":"function_call_output","call_id":"c2","output":"Error: no such state"},
		{"role":"user","content":"Be quick."}]`)
	if second.Stop != EndTurn || second.Text != "Three." || len(second.ToolCalls) != 0 {
		t.Fatalf("want an answer, got %+v", second)
	}
	// 1,000 new tokens at $8, 4,000 cached at $0.40, 7,000 written at $10, 100 out at $40.
	if second.Usage != (Usage{Input: 1000, Output: 100, CacheRead: 4000, CacheWrite: 7000}) || second.Micros != 8000+1600+70_000+4000 {
		t.Errorf("%+v cost %d", second.Usage, second.Micros)
	}
}

func TestOpenAIStops(t *testing.T) {
	refused := `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"refusal","refusal":"I can't help with that."}]}`
	for what, c := range map[string]struct {
		reply string
		stop  StopReason
		err   string
	}{
		"a refusal":         {reply("completed", refused, ""), Refusal, ""},
		"a filtered reply":  {reply("incomplete", "", `,"incomplete_details":{"reason":"content_filter"}`), Refusal, ""},
		"a policy stop":     {reply("failed", "", `,"error":{"code":"bio_policy","message":"no"}`), Refusal, ""},
		"too long":          {reply("incomplete", thinking, `,"incomplete_details":{"reason":"max_output_tokens"}`), MaxTokens, ""},
		"too long mid-call": {reply("incomplete", call("c1", "open"), `,"incomplete_details":{"reason":"max_output_tokens"}`), MaxTokens, ""},
		"a failure":         {reply("failed", "", `,"error":{"code":"server_error","message":"it broke"}`), "", "OpenAI stopped partway: it broke"},
		"another cut":       {reply("incomplete", "", `,"incomplete_details":{"reason":"steered"}`), "", "OpenAI left the reply incomplete steered"},
	} {
		r, err := NewOpenAI("the-key", &script{t: t, status: 200, replies: []string{c.reply}}).Complete(context.Background(), &Request{Model: "gpt-6.3-astra"})
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%s: %v", what, err)
			}
			continue
		}
		if err != nil || r.Stop != c.stop || r.Micros == 0 {
			t.Errorf("%s: %+v, %v", what, r, err)
		}
	}
}

func TestOpenAIErrorsArePlain(t *testing.T) {
	for _, c := range []struct {
		status     int
		code, want string
	}{
		{401, "invalid_api_key", "OpenAI refused the key; check orchy's key in the OpenAI console and the Keychain"},
		{429, "rate_limit_exceeded", "OpenAI is busy or its rate limit is reached; try again in a few minutes"},
		{429, "credit_balance_exhausted", "the OpenAI account has no credit left; add some in the OpenAI console"},
		{429, "api_key_spend_limit_exceeded", "a spending limit set at OpenAI is reached; raise it in the OpenAI console"},
		{400, "invalid_value", "OpenAI answered 400: the detail"},
	} {
		s := &script{t: t, status: c.status, replies: []string{`{"error":{"message":"the detail","type":"x","param":null,"code":"` + c.code + `"}}`}}
		if _, err := NewOpenAI("the-key", s).Complete(context.Background(), &Request{Model: "gpt-6.2-sol"}); err == nil || err.Error() != c.want {
			t.Errorf("%d %s: %v", c.status, c.code, err)
		}
	}
	s := &script{t: t, status: 400, replies: []string{`{"error":{"message":"flagged","type":"x","param":null,"code":"cyber_policy"}}`}}
	if r, err := NewOpenAI("the-key", s).Complete(context.Background(), &Request{Model: "gpt-6.2-sol"}); err != nil || r.Stop != Refusal {
		t.Errorf("a request its safety checks declined: %+v, %v", r, err)
	}
}

func TestOpenAIRefusesWhatItCannotUse(t *testing.T) {
	s := &script{t: t}
	o := NewOpenAI("the-key", s)
	if _, err := o.Complete(context.Background(), &Request{Model: "gpt-99"}); err == nil || !strings.Contains(err.Error(), "no price") {
		t.Errorf("an unpriced model: %v", err)
	}
	// A wake is never carried from one provider to the other.
	if _, err := o.Complete(context.Background(), &Request{Model: "gpt-6.2-sol", Messages: []Message{{Role: Assistant, Raw: "Claude's"}}}); err == nil {
		t.Error("another provider's turn was sent")
	}
}

func TestOpenAICostsMoreForALongPrompt(t *testing.T) {
	short, _ := Cost("gpt-6.2-sol", Usage{Input: 72_000, CacheRead: 200_000, Output: 1000})
	long, _ := Cost("gpt-6.2-sol", Usage{Input: 72_001, CacheRead: 200_000, Output: 1000})
	if short != 144_000+20_000+10_000 || long != 288_004+40_000+15_000 {
		t.Errorf("%d then %d micro-dollars", short, long)
	}
}
