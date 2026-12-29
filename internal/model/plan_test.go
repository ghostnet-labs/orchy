package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if script := os.Getenv("FAKE_CLAUDE"); script != "" {
		fakeClaude(script)
		return
	}
	os.Exit(m.Run())
}

// fakeClaude stands in for Claude Code: it asks for two tools at once, says
// what they brought, and answers in the words Claude Code uses (2.1.358).
func fakeClaude(script string) {
	say := func(s string, a ...any) { fmt.Printf(s+"\n", a...) }
	arg := func(name string) string { return os.Args[slices.Index(os.Args, name)+1] }
	if os.Getenv("ANTHROPIC_API_KEY") != "" || arg("--tools") != "" || arg("--setting-sources") != "" || !slices.Contains(os.Args, "--strict-mcp-config") {
		fmt.Fprintln(os.Stderr, "it could reach this Mac, or spend on the key")
		os.Exit(1)
	}
	bufio.NewReader(os.Stdin).ReadBytes('\n')
	event := func(s string) { say(`{"type":"stream_event","event":%s}`, s) }
	limit := func(status string, used float64) {
		say(`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"resetsAt":%d,"unifiedWindows":{"seven_day":{"utilization":%v,"resetsAt":%d}}}}`, status, time.Now().Add(time.Hour).Unix(), used, time.Now().Add(time.Hour).Unix())
	}
	if script == "over" {
		limit("rejected", 1)
		time.Sleep(time.Minute)
	}
	if script == "error" {
		say(`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in"}`)
		return
	}
	event(`{"type":"message_start","message":{"model":"claude-opus-5-6"}}`)
	say(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__orchy__look","input":{"what":"a"}}]}}`)
	say(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b","name":"mcp__orchy__look","input":{"what":"b"}}]}}`)
	event(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":2,"output_tokens":5,"cache_creation_input_tokens":7}}`)
	event(`{"type":"message_stop"}`)
	limit("allowed", 0.21)

	var conf struct {
		Servers map[string]struct {
			URL     string
			Headers map[string]string
		} `json:"mcpServers"`
	}
	b, _ := os.ReadFile(arg("--mcp-config"))
	json.Unmarshal(b, &conf)
	call := func(id string) string {
		req, _ := http.NewRequest("POST", conf.Servers["orchy"].URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look","_meta":{"claudecode/toolUseId":"`+id+`"}}}`))
		req.Header.Set("Authorization", conf.Servers["orchy"].Headers["Authorization"])
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err.Error()
		}
		var out struct {
			Result struct {
				Content []struct{ Type, Text, MimeType string }
			}
		}
		json.NewDecoder(res.Body).Decode(&out)
		var all []string
		for _, c := range out.Result.Content {
			all = append(all, c.Text+c.MimeType)
		}
		return strings.Join(all, "+")
	}
	var got [2]string
	var wg sync.WaitGroup
	for i, id := range []string{"a", "b"} {
		wg.Go(func() { got[i] = call(id) })
	}
	wg.Wait()
	text, _ := json.Marshal(strings.Join(got[:], ", "))
	event(`{"type":"message_start","message":{"model":"claude-opus-5-6"}}`)
	event(`{"type":"content_block_delta","delta":{"type":"text_delta","text":` + string(text) + `}}`)
	say(`{"type":"assistant","message":{"content":[{"type":"text","text":%s}]}}`, text)
	event(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":2,"output_tokens":9,"cache_read_input_tokens":7}}`)
	event(`{"type":"message_stop"}`)
	io.Copy(io.Discard, os.Stdin) // it stays until it is stopped
}

func fakePlan(t *testing.T, script string) *Plan {
	t.Setenv("ANTHROPIC_API_KEY", "sk-not-for-the-plan")
	p := NewPlan()
	p.bin = filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(p.bin, []byte("#!/bin/sh\nFAKE_CLAUDE="+script+" exec "+os.Args[0]+` "$@"`), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAConversationOnThePlanWaitsForItsTools(t *testing.T) {
	p := fakePlan(t, "tools")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var heard string
	req := &Request{Model: Default, Effort: "medium", MaxTokens: 100, Tools: []Tool{{Name: "look", Schema: json.RawMessage(`{"type":"object"}`)}},
		OnText: func(s string) { heard += s }, Messages: []Message{{Role: User, Text: "go"}}}
	r, err := p.Complete(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if r.Stop != ToolUse || len(r.ToolCalls) != 2 || r.ToolCalls[1].Name != "look" || r.Usage != (Usage{Input: 2, Output: 5, CacheWrite: 7}) || r.Micros != 0 {
		t.Fatalf("%+v", r)
	}
	req.Messages = append(req.Messages, Message{Role: Assistant, ToolCalls: r.ToolCalls, Raw: r.Raw},
		Message{Role: User, ToolResults: []ToolResult{{CallID: "b", Content: "two"}, {CallID: "a", Content: "one"}}, Files: []File{{"x", "image/png", []byte("x")}}},
		Message{Role: User, Text: "sum up"})
	if r, err = p.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	if want := "one\n\nsum up+image/png, two"; r.Stop != EndTurn || r.Text != want || heard != want {
		t.Errorf("%s %q, heard %q", r.Stop, r.Text, heard)
	}
	if w := p.Used()[Week]; w.Used != 0.21 {
		t.Errorf("used: %+v", p.Used())
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) { // it was told to stop, and leaves nothing
		p.mu.Lock()
		n := len(p.talks)
		p.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the conversation is still open")
		}
	}
	res, err := http.Post("http://"+p.addr, "application/json", bytes.NewReader([]byte(`{"id":1,"method":"tools/list"}`)))
	if err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("anyone here can ask for its tools: %v %v", res, err)
	}
}

func TestThePlanSaysWhenItIsUsedUp(t *testing.T) {
	req := &Request{Model: Default, Effort: "medium", MaxTokens: 100, Messages: []Message{{Role: User, Text: "go"}}}
	p := fakePlan(t, "over")
	var over *PlanOver
	if _, err := p.Complete(t.Context(), req); !errors.As(err, &over) || time.Until(over.Until) < 50*time.Minute || p.Used()[Spent].Used != 1 {
		t.Errorf("%v %+v", err, p.Used())
	}
	if _, err := fakePlan(t, "error").Complete(t.Context(), req); err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Error(err)
	}
}

// A conversation that is kept is taken up where it was, gone back into, and
// summed up by Claude Code when it grows long.
func TestLivePlanKeepsAConversation(t *testing.T) {
	if os.Getenv("ORCHY_PLAN") == "" {
		t.Skip("set ORCHY_PLAN=1 to try this Mac's Claude plan")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	p := NewPlan()
	var sums [][2]int64
	talk := &Talk{Dir: t.TempDir(), CompactAt: 100_000, Compacted: func(b, a int64) { sums = append(sums, [2]int64{b, a}) }}
	ask := func(k *Talk, text string, answers ...string) (string, []string) {
		t.Helper()
		req := &Request{Model: "claude-haiku-5-5", Effort: "low", System: "Do just what you are asked, in as few words as you can.", MaxTokens: 2000, Talk: k,
			Tools: []Tool{{Name: "next_word", Description: "Gives the next word.", Schema: json.RawMessage(`{"type":"object"}`)}}, Messages: []Message{{Role: User, Text: text}}}
		var at []string
		for {
			r, err := p.Complete(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if len(req.Messages) > 1 {
				at = append(at, k.At)
			}
			if r.Stop != ToolUse {
				t.Logf("%s: %s (%+v)", k.ID, r.Text, r.Usage)
				return r.Text, at
			}
			if len(answers) == 0 {
				t.Fatal("it asked for more words than there are")
			}
			req.Messages = []Message{{Role: Assistant, ToolCalls: r.ToolCalls, Raw: r.Raw}, {Role: User, ToolResults: []ToolResult{{CallID: r.ToolCalls[0].ID, Content: answers[0]}}}}
			answers = answers[1:]
		}
	}
	_, at := ask(talk, "Call next_word once, then once more after its answer, then say ok.", "heron", "teal")
	if len(at) != 2 || at[0] == "" || at[0] == at[1] {
		t.Fatalf("the places in it: %q", at)
	}
	first := talk.ID
	talk.At = ""
	if s, _ := ask(talk, "Which words did you get? Don't call anything."); talk.ID != first || !strings.Contains(s, "heron") || !strings.Contains(s, "teal") {
		t.Errorf("taken up as %s: %q", talk.ID, s)
	}
	back := &Talk{Dir: talk.Dir, ID: first, At: at[0], CompactAt: talk.CompactAt, Compacted: talk.Compacted}
	if s, _ := ask(back, "Which words did you get so far? Don't call anything."); back.ID == first || !strings.Contains(s, "heron") || strings.Contains(s, "teal") {
		t.Errorf("gone back to as %s: %q", back.ID, s)
	}
	var long []string
	for i := range 6 {
		long = append(long, fmt.Sprintf("word %d is plum%d. The rest is filler:%s", i, i, strings.Repeat(" kiln", 20_000)))
	}
	ask(back, "Call next_word six times, one after another, then say ok.", long...)
	if len(sums) == 0 {
		t.Error("it was never summed up")
	}
	t.Logf("summed up: %v", sums)
}
