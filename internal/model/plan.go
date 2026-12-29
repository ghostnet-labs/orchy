package model

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Plan makes calls on the person's own Claude plan. It runs the Claude Code
// they installed and signed in to, one process for each conversation, and
// never sees their login. Claude Code's own tools are off, as they would work
// on this Mac: the only ones it has are the request's, which it asks for over
// MCP and which wait here until the caller has carried them out.
type Plan struct {
	mu    sync.Mutex
	bin   string // the claude command, for tests
	addr  string
	talks map[string]*talk // by token
	used  map[string]Window
}

// Window is one of the plan's limits: how much of it is used, by the person
// too, and when it starts again.
type Window struct {
	Used   float64   `json:"used"` // 1 is all of it
	Resets time.Time `json:"resets"`
}

const (
	FiveHours = "five_hour"
	Week      = "seven_day"
	Spent     = "spent" // the plan refused; which limit it was doesn't matter
)

// PlanOver is what a call answers once the plan has nothing left for now.
type PlanOver struct{ Until time.Time }

func (e *PlanOver) Error() string { return "the Claude plan's limit is reached" }

func NewPlan() *Plan {
	return &Plan{bin: "claude", talks: map[string]*talk{}, used: map[string]Window{}}
}

// Used is how much of each limit is gone, as Claude Code last said. One that
// has started again since isn't listed.
func (p *Plan) Used() map[string]Window {
	p.mu.Lock()
	defer p.mu.Unlock()
	maps.DeleteFunc(p.used, func(_ string, w Window) bool { return !w.Resets.After(time.Now()) })
	return maps.Clone(p.used)
}

// Ready reports whether Claude Code is here and signed in to a plan.
func (p *Plan) Ready(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, p.bin, "auth", "status")
	cmd.Env = planEnv()
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("Claude Code isn't installed on this Mac")
	}
	var st struct {
		LoggedIn         bool
		AuthMethod       string
		SubscriptionType string
	}
	if json.Unmarshal(out, &st) != nil || !st.LoggedIn || st.AuthMethod != "claude.ai" || st.SubscriptionType == "" {
		return errors.New("Claude Code isn't signed in to a Claude plan on this Mac; run claude auth login in Terminal")
	}
	return nil
}

// planEnv leaves out everything else orchyd was started with, an API key above
// all, which Claude Code would use instead of the plan.
func planEnv(more ...string) []string {
	env := []string{"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"ENABLE_TOOL_SEARCH=false", "MCP_TOOL_TIMEOUT=86400000", "CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT=86400000", "MAX_MCP_OUTPUT_TOKENS=1000000"}
	for _, k := range []string{"HOME", "USER", "LOGNAME", "PATH", "TMPDIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return append(env, more...)
}

// Kept is what Claude Code keeps free of its window: it sums up this far before
// the end (measured on 2026-12-21: at 67,000 of 100,000). runner.mjs has it too.
const Kept = 33_000

const planServer = "orchy" // Claude Code calls its tools mcp__orchy__<name>

// talk is one conversation: a process, and the tools it is waiting for.
type talk struct {
	tools  []Tool
	in     io.WriteCloser
	events chan json.RawMessage
	stop   context.CancelFunc
	stderr *tail

	mu      sync.Mutex
	results map[string]chan ToolResult // by call; each gets one
	files   map[string][]File
}

func (t *talk) result(id string) chan ToolResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.results[id] == nil {
		t.results[id] = make(chan ToolResult, 1)
	}
	return t.results[id]
}

// Complete starts a conversation, or takes one up where its last answer left
// it. The process lives until it answers without asking for a tool, or until
// the context of the call that started it ends.
func (p *Plan) Complete(ctx context.Context, req *Request) (*Response, error) {
	if err := CheckModel(req.Model); err != nil {
		return nil, err
	}
	last := -1
	for i, m := range req.Messages {
		if m.Role == Assistant {
			last = i
		}
	}
	var t *talk
	if last < 0 {
		var err error
		if t, err = p.open(ctx, req); err != nil {
			return nil, err
		}
		if err := t.say(req.Messages); err != nil {
			t.stop()
			return nil, err
		}
	} else {
		var ok bool
		if t, ok = req.Messages[last].Raw.(*talk); !ok {
			return nil, errors.New("an assistant turn came from another provider")
		}
		if err := t.answer(req.Messages[last+1:]); err != nil {
			t.stop()
			return nil, err
		}
	}
	r, err := p.listen(ctx, t, req)
	if err == nil && r.Stop != ToolUse && req.Talk != nil {
		t.settle(ctx)
	}
	if err != nil || r.Stop != ToolUse {
		t.stop()
	}
	return r, err
}

// settle waits until Claude Code has written the last answer down.
func (t *talk) settle(ctx context.Context) {
	t.in.Close()
	late := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-t.events:
			if !ok {
				return
			}
		case <-late:
			return
		case <-ctx.Done():
			return
		}
	}
}

// say writes the first message.
func (t *talk) say(msgs []Message) error {
	var blocks []any
	for _, m := range msgs {
		for _, f := range m.Files {
			kind := "image"
			if f.Type == "application/pdf" {
				kind = "document"
			}
			blocks = append(blocks, map[string]any{"type": kind, "source": map[string]string{"type": "base64", "media_type": f.Type, "data": base64.StdEncoding.EncodeToString(f.Data)}})
		}
		if m.Text != "" {
			blocks = append(blocks, map[string]string{"type": "text", "text": m.Text})
		}
	}
	b, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": blocks}, "parent_tool_use_id": nil})
	if err != nil {
		return err
	}
	_, err = t.in.Write(append(b, '\n'))
	return err
}

// answer hands over what its tools brought. Anything else that was said since
// goes with the last of them, as Claude Code waits for those first.
func (t *talk) answer(msgs []Message) error {
	var results []ToolResult
	var files []File
	var also []string
	for _, m := range msgs {
		results = append(results, m.ToolResults...)
		files = append(files, m.Files...)
		if m.Text != "" {
			also = append(also, m.Text)
		}
	}
	if len(results) == 0 {
		return errors.New("this conversation is over")
	}
	end := &results[len(results)-1]
	end.Content = strings.Join(append([]string{end.Content}, also...), "\n\n")
	t.mu.Lock()
	t.files[end.CallID] = files
	t.mu.Unlock()
	for _, r := range results {
		select {
		case t.result(r.CallID) <- r:
		default: // answered twice
		}
	}
	return nil
}

func (p *Plan) open(ctx context.Context, req *Request) (*talk, error) {
	addr, err := p.serve()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "orchy-plan-")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	token := rand.Text()
	t := &talk{tools: req.Tools, events: make(chan json.RawMessage, 256), stop: cancel, stderr: &tail{}, results: map[string]chan ToolResult{}, files: map[string][]File{}}
	clean := func() {
		cancel()
		p.mu.Lock()
		delete(p.talks, token)
		p.mu.Unlock()
		os.RemoveAll(dir)
	}
	mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{planServer: map[string]any{"type": "http", "url": "http://" + addr + "/", "headers": map[string]string{"Authorization": "Bearer " + token}}}})
	// It works in an empty folder, so that it finds no project of the person's.
	work, env, keep := filepath.Join(dir, "work"), []string{"DISABLE_AUTO_COMPACT=1"}, []string{"--no-session-persistence"}
	if k := req.Talk; k != nil {
		work, env, keep = k.Dir, nil, []string{"--settings", fmt.Sprintf(`{"autoCompactEnabled":true,"autoCompactWindow":%d}`, k.CompactAt+Kept)}
		if k.ID != "" {
			keep = append(keep, "--resume", k.ID)
		}
		if k.ID != "" && k.At != "" {
			keep = append(keep, "--resume-session-at", k.At, "--fork-session")
		}
	}
	if err := errors.Join(os.MkdirAll(work, 0o700), os.WriteFile(filepath.Join(dir, "system"), []byte(req.System), 0o600), os.WriteFile(filepath.Join(dir, "mcp.json"), mcp, 0o600)); err != nil {
		clean()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, p.bin, append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--include-partial-messages", "--verbose",
		"--model", req.Model, "--effort", req.Effort, "--system-prompt-file", filepath.Join(dir, "system"),
		"--tools", "", "--mcp-config", filepath.Join(dir, "mcp.json"), "--strict-mcp-config", "--allowedTools", "mcp__" + planServer,
		"--setting-sources", ""}, keep...)...)
	cmd.Dir, cmd.Stderr, cmd.WaitDelay = work, t.stderr, 5*time.Second
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) } // so that a conversation is kept up to here
	cmd.Env = planEnv(append(env, "CLAUDE_CODE_MAX_OUTPUT_TOKENS="+strconv.Itoa(req.MaxTokens))...)
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err := errors.Join(err1, err2); err != nil {
		clean()
		return nil, err
	}
	t.in = in
	p.mu.Lock()
	p.talks[token] = t
	p.mu.Unlock()
	if err := cmd.Start(); err != nil {
		clean()
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("Claude Code isn't installed on this Mac, so orchy can't use the Claude plan")
		}
		return nil, err
	}
	go func() {
		defer clean()
		defer cmd.Wait()
		defer close(t.events)
		lines := bufio.NewReader(out)
		for {
			b, err := lines.ReadBytes('\n')
			if len(b) > 1 {
				select {
				case t.events <- b:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return t, nil
}

// listen reads one answer of the model's.
func (p *Plan) listen(ctx context.Context, t *talk, req *Request) (*Response, error) {
	r := &Response{Raw: t}
	var name string
	var raw json.RawMessage
	for {
		var line json.RawMessage
		var ok bool
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok = <-t.events:
		}
		if !ok {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("Claude Code stopped: %s", t.stderr)
		}
		var ev struct {
			Type    string
			Subtype string
			UUID    string
			Session string `json:"session_id"`
			Compact struct {
				Before int64 `json:"pre_tokens"`
				After  int64 `json:"post_tokens"`
			} `json:"compact_metadata"`
			IsError bool `json:"is_error"`
			Result  string
			Errors  []string
			Event   struct {
				Type    string
				Message struct{ Model string }
				Delta   struct {
					Type, Text string
					StopReason string `json:"stop_reason"`
				}
				Usage json.RawMessage
			}
			Message struct {
				Content []struct {
					Type, Text, ID, Name string
					Input                json.RawMessage
				}
			}
			Limits *struct {
				Status   string
				ResetsAt int64
				Unified  map[string]struct {
					Utilization float64
					ResetsAt    int64
				} `json:"unifiedWindows"`
			} `json:"rate_limit_info"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			continue // not one of the kinds below
		}
		if k := req.Talk; k != nil {
			switch {
			case ev.Type == "system" && ev.Subtype == "init":
				if k.ID != ev.Session {
					k.At = "" // a place in the one it was taken from
				}
				k.ID = ev.Session
			case ev.Type == "system" && ev.Subtype == "compact_boundary":
				k.Compacted(ev.Compact.Before, ev.Compact.After)
			case ev.Type == "user" && ev.UUID != "":
				k.At = ev.UUID
			}
		}
		switch ev.Type {
		case "rate_limit_event":
			if ev.Limits == nil {
				continue
			}
			p.mu.Lock()
			for k, w := range ev.Limits.Unified {
				p.used[k] = Window{w.Utilization, time.Unix(w.ResetsAt, 0)}
			}
			p.mu.Unlock()
			if ev.Limits.Status == "rejected" {
				until := time.Unix(ev.Limits.ResetsAt, 0)
				p.mu.Lock()
				p.used[Spent] = Window{1, until}
				p.mu.Unlock()
				return nil, &PlanOver{Until: until}
			}
		case "stream_event":
			switch ev.Event.Type {
			case "message_start":
				name, raw = ev.Event.Message.Model, nil
				r = &Response{Raw: t}
			case "content_block_delta":
				if req.OnText != nil && ev.Event.Delta.Type == "text_delta" {
					req.OnText(ev.Event.Delta.Text)
				}
			case "message_delta":
				r.Stop, raw = StopReason(ev.Event.Delta.StopReason), ev.Event.Usage
			case "message_stop":
				// Micros stays 0: the plan is paid for already.
				if r.Usage, _, ok = Meter(name, raw); !ok {
					return nil, fmt.Errorf("Claude Code used %s, which orchy doesn't know", name)
				}
				return r, nil
			}
		case "assistant": // each block again, whole
			for _, b := range ev.Message.Content {
				switch b.Type {
				case "text":
					r.Text += b.Text
				case "tool_use":
					r.ToolCalls = append(r.ToolCalls, ToolCall{ID: b.ID, Name: strings.TrimPrefix(b.Name, "mcp__"+planServer+"__"), Input: b.Input})
				}
			}
		case "result": // before an answer was whole, so there is none
			why := strings.Join(append(ev.Errors, ev.Result), " ")
			return nil, fmt.Errorf("Claude Code couldn't answer: %s", clipped(strings.TrimSpace(why), 300))
		}
	}
}

func clipped(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// tail keeps the end of what a process said went wrong.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, b...)
	t.b = t.b[max(0, len(t.b)-2000):]
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := strings.TrimSpace(string(t.b)); s != "" {
		return clipped(s, 300)
	}
	return "it gave no reason"
}

// ---- The tools, over MCP ----

// serve listens on this Mac only. Each conversation has a token of its own, so
// that nothing else here can ask for its tools.
func (p *Plan) serve() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.addr != "" {
		return p.addr, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	p.addr = ln.Addr().String()
	go http.Serve(ln, http.HandlerFunc(p.mcp))
	return p.addr, nil
}

func (p *Plan) mcp(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	t := p.talks[token]
	p.mu.Unlock()
	if t == nil {
		http.Error(w, "not yours", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "nothing to stream", http.StatusMethodNotAllowed)
		return
	}
	var m struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ProtocolVersion string
			Meta            struct {
				Call string `json:"claudecode/toolUseId"`
			} `json:"_meta"`
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if m.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	reply := func(k string, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, k: v})
	}
	switch m.Method {
	case "initialize":
		reply("result", map[string]any{"protocolVersion": m.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": planServer, "version": "1"}})
	case "tools/list":
		list := []any{}
		for _, x := range t.tools {
			// Marked read-only so that several asked for at once are all waited
			// for at once, and not cut short however long the answer.
			list = append(list, map[string]any{"name": x.Name, "description": x.Description, "inputSchema": x.Schema,
				"annotations": map[string]bool{"readOnlyHint": true}, "_meta": map[string]int{"anthropic/maxResultSizeChars": 500_000}})
		}
		reply("result", map[string]any{"tools": list})
	case "tools/call":
		if m.Params.Meta.Call == "" {
			reply("error", map[string]any{"code": -32602, "message": "which call is it?"})
			return
		}
		select {
		case <-r.Context().Done():
		case res := <-t.result(m.Params.Meta.Call):
			t.mu.Lock()
			files := t.files[res.CallID]
			t.mu.Unlock()
			reply("result", map[string]any{"content": mcpContent(res.Content, files), "isError": res.IsError})
		}
	default:
		reply("error", map[string]any{"code": -32601, "message": "orchy doesn't do that"})
	}
}

func mcpContent(text string, files []File) []any {
	out := []any{map[string]string{"type": "text", "text": text}}
	for _, f := range files {
		data := base64.StdEncoding.EncodeToString(f.Data)
		if strings.HasPrefix(f.Type, "image/") {
			out = append(out, map[string]string{"type": "image", "data": data, "mimeType": f.Type})
		} else {
			out = append(out, map[string]any{"type": "resource", "resource": map[string]string{"uri": "orchy://" + f.Name, "mimeType": f.Type, "blob": data}})
		}
	}
	return slices.Clip(out)
}
