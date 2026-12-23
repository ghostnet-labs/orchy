package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/ghostnet-labs/orchy/internal/cassette"
)

// roundTrip answers every request with one body.
type roundTrip string

func (b roundTrip) RoundTrip(q *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b))), Request: q}, nil
}

func TestOnlyNewModelsWithoutAPriceAreUnknown(t *testing.T) {
	one := func(id, name, at string) string {
		return `{"type":"model","id":"` + id + `","display_name":"` + name + `","created_at":"` + at + `T00:00:00Z"}`
	}
	a := NewAnthropic("k", roundTrip(`{"has_more":false,"data":[`+one("claude-opus-6", "Claude Opus 6", "2027-02-01")+`,`+
		one("claude-opus-5-6", "Claude Opus 5.6", "2026-12-21")+`,`+one("claude-sonnet-4-6", "Claude Sonnet 4.6", "2026-02-17")+`]}`))
	if got, err := a.Unknown(t.Context()); err != nil || len(got) != 1 || got[0] != "Claude Opus 6" {
		t.Errorf("%v %v", got, err)
	}
}

// Agents wake every ten minutes or so, by when a five-minute cache is gone.
func TestWhoIsAskedAgainIsCachedForAnHour(t *testing.T) {
	for _, keep := range []bool{false, true} {
		var sent []byte
		a := NewAnthropic("k", asks(func(b []byte) { sent = b }))
		a.Complete(t.Context(), &Request{Model: Default, System: "s", Keep: keep, MaxTokens: 1, Messages: []Message{{Role: User, Text: "hi"}}})
		if got := strings.Count(string(sent), `"ttl":"1h"`); (got == 1) != keep || !strings.Contains(string(sent), `"cache_control":{"type":"ephemeral"}`) {
			t.Errorf("keep %v: %s", keep, sent)
		}
	}
}

// asks answers nothing, and shows what it was sent.
type asks func([]byte)

func (f asks) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	f(b)
	return nil, errors.New("no answer")
}

// A wake's shape against the real API: the model calls a tool, gets its result
// with its own turn sent back unchanged, and answers. Re-record with
// ORCHY_RECORD=1 (about a cent, using orchy's key from the Keychain).
func TestAnthropicToolRoundTrip(t *testing.T) {
	tape, err := cassette.Open("testdata/anthropic_tool.json", http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	key := "replayed"
	if tape.Recording() {
		out, err := exec.Command("security", "find-generic-password", "-s", "orchy-anthropic", "-a", "orchy", "-w").Output()
		if err != nil {
			t.Fatal("no Anthropic key in the Keychain")
		}
		key = strings.TrimSpace(string(out))
	}
	a := NewAnthropic(key, tape)
	req := &Request{
		Model: "claude-opus-5-5", Effort: "low", MaxTokens: 2000,
		System:   "You run a small crew. Use read_board to see the work before answering. Answer in one short sentence.",
		Messages: []Message{{Role: User, Text: "How many tasks are open?"}},
		Tools: []Tool{{Name: "read_board", Description: "The crew's tasks.",
			Schema: json.RawMessage(`{"type":"object","properties":{"state":{"type":"string","description":"Only tasks in this state"}},"required":["state"]}`)}},
	}
	ctx := context.Background()
	said := ""
	req.OnText = func(s string) { said += s }
	first, err := a.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Stop != ToolUse || len(first.ToolCalls) != 1 || first.ToolCalls[0].Name != "read_board" || !json.Valid(first.ToolCalls[0].Input) {
		t.Fatalf("want one read_board call, got %+v", first)
	}
	req.Messages = append(req.Messages,
		Message{Role: Assistant, Raw: first.Raw},
		Message{Role: User, ToolResults: []ToolResult{{CallID: first.ToolCalls[0].ID, Content: "T-1 doing, T-2 todo, T-3 review"}}})
	second, err := a.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.Stop != EndTurn || second.Text == "" || said != first.Text+second.Text {
		t.Fatalf("want an answer, got %+v", second)
	}
	for i, r := range []*Response{first, second} {
		if want, _ := Cost("claude-opus-5-5", r.Usage); r.Micros != want || r.Micros == 0 || r.Usage.Output == 0 {
			t.Errorf("call %d: cost %d, want %d for %+v", i+1, r.Micros, want, r.Usage)
		}
	}
	if err := tape.Save(); err != nil {
		t.Fatal(err)
	}
	if n := tape.Unused(); n != 0 {
		t.Errorf("%d recorded calls not replayed", n)
	}
}

func TestCost(t *testing.T) {
	u := Usage{Input: 1000, Output: 100, CacheRead: 10_000, CacheWrite: 200}
	if c, ok := Cost("claude-opus-5-5", u); !ok || c != 4000+2000+2000+1000 {
		t.Errorf("opus 5.5: %d %v", c, ok)
	}
	if dated, _ := Cost("claude-opus-4-8-20260401", u); dated == 0 {
		t.Error("a dated id should have its model's price")
	}
	if _, ok := Cost("claude-opus-9", u); ok {
		t.Error("a model without a price must not be priced")
	}
}

func TestAnthropicRefusesWhatItCannotMeter(t *testing.T) {
	a := NewAnthropic("unused", http.DefaultTransport)
	for _, id := range []string{"claude-opus-9", "claude-sonnet-5-5"} {
		if _, err := a.Complete(context.Background(), &Request{Model: id}); err == nil {
			t.Errorf("%s was not refused", id)
		}
	}
}

func TestMeterPricesFallbacksAndLongCaches(t *testing.T) {
	_, plain, _ := Meter("claude-opus-5-5", json.RawMessage(`{"input_tokens":1000,"output_tokens":100}`))
	if plain != 4000+2000 {
		t.Errorf("plain: %d", plain)
	}
	_, hour, _ := Meter("claude-opus-5-5", json.RawMessage(`{"cache_creation_input_tokens":1000,"cache_creation":{"ephemeral_1h_input_tokens":1000}}`))
	if hour != 8000 {
		t.Errorf("a one-hour cache write: %d, want twice the input price", hour)
	}
	u, both, _ := Meter("claude-opus-4-8", json.RawMessage(`{"input_tokens":1000,"output_tokens":100,"iterations":[
		{"model":"claude-opus-5-5","input_tokens":1000,"output_tokens":0},{"model":"claude-opus-4-8","input_tokens":1000,"output_tokens":100}]}`))
	if both != 4000+5000+2500 || u.Input != 2000 {
		t.Errorf("fallback: %d for %+v", both, u)
	}
}
