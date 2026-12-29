package hands

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ghostnet-labs/orchy/internal/model"
)

// A coding run on the person's Claude plan. Their login is on this Mac and must
// not enter a VM, so the model is asked from here, and each command and file it
// asks for is carried out in the VM. What it can do is what the harness in the
// VM can (runner.mjs), and it reports the same events.

//go:embed files.mjs
var filesJS string

const (
	planSteps  = 200     // as in runner.mjs
	planOutput = 64_000  // tokens one answer can have
	mostOutput = 30_000  // characters of a command's output it is shown
	mostShown  = 3 << 20 // bytes of a picture it can look at
	usualWait  = 15 * time.Minute
	longWait   = 30 * time.Minute
)

func schema(s string) json.RawMessage { return json.RawMessage(s) }

var vmTools = []model.Tool{
	{Name: "Bash", Description: "Run a command with bash in the VM. It starts in the task's worktree each time: cd and variables don't last. It answers with what was printed, and the exit code if that isn't 0. To leave something running, such as a server, send its output to a file and end the line with &. Search with rg or git grep and find files with git ls-files or find, a few commands at once where they don't depend on each other. Use Read, Edit and Write for files rather than cat, sed or echo.",
		Schema: schema(`{"type":"object","properties":{"command":{"type":"string"},"description":{"type":"string","description":"What it does, in a few words"},"timeout":{"type":"integer","description":"Milliseconds until it is stopped: 900000 if you don't say, 1800000 at most"}},"required":["command"]}`)},
	{Name: "Read", Description: "Read a file in the VM, with line numbers: 2000 lines, or fewer long ones, from offset. It shows you pictures and PDFs too.",
		Schema: schema(`{"type":"object","properties":{"file_path":{"type":"string","description":"From the worktree, or absolute"},"offset":{"type":"integer","description":"The line to start at"},"limit":{"type":"integer","description":"How many lines"}},"required":["file_path"]}`)},
	{Name: "Edit", Description: "Replace a piece of a file in the worktree. old_string must be in the file exactly, without Read's line numbers, and only once, unless replace_all is set.",
		Schema: schema(`{"type":"object","properties":{"file_path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["file_path","old_string","new_string"]}`)},
	{Name: "Write", Description: "Write a whole file in the worktree, over what is there. Use Edit to change part of one.",
		Schema: schema(`{"type":"object","properties":{"file_path":{"type":"string"},"content":{"type":"string"}},"required":["file_path","content"]}`)},
}

// remembered is what is kept of a task's conversation, so that work picked up
// again knows what was tried, and a run can be gone back to.
type remembered struct {
	ID    string
	Steps map[string]map[int32]place // by run
}

type place struct{ ID, At string }

func (h *Hands) talks() string { return filepath.Join(h.cfg.Dir, "talks") }

func (h *Hands) recall(task string) (m remembered) {
	if b, err := os.ReadFile(filepath.Join(h.talks(), task+".json")); err == nil {
		json.Unmarshal(b, &m)
	}
	if m.Steps == nil {
		m.Steps = map[string]map[int32]place{}
	}
	return m
}

func (h *Hands) remember(task string, m remembered) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(h.talks(), 0o700), os.WriteFile(filepath.Join(h.talks(), task+".json"), b, 0o600))
}

// snap keeps the files as they are after a step, and back puts them there again
// (runner.mjs, which keeps the same).
const (
	snap = `export GIT_INDEX_FILE="$(mktemp -u)"; git read-tree HEAD && git add -A && at="$(git commit-tree "$(git write-tree)" -p HEAD -m "$1" </dev/null)" && for ref; do git update-ref "$ref" "$at"; done; rm -f "$GIT_INDEX_FILE"; sync`
	back = `git rev-parse -q --verify "$1" >/dev/null && git reset -q --hard && git clean -fdq && git reset -q --hard "$1^" && git read-tree -m -u HEAD "$1" && git reset -q`
)

func stepRef(run string, step int32) string { return fmt.Sprintf("refs/orchy/%s/%d", run, step) }

func (h *Hands) codeOnPlan(ctx context.Context, job Job, home string, on func(Event)) (Event, error) {
	kept := h.recall(job.Task)
	talk := &model.Talk{Dir: h.talks(), ID: kept.ID, CompactAt: job.CompactAt, Compacted: func(before, after int64) {
		on(Event{Type: "compacted", Before: before, After: after})
	}}
	if job.Back.Step > 0 {
		p, ok := kept.Steps[job.Back.Run][job.Back.Step]
		if ok {
			_, code, err := h.exec(ctx, home, back, time.Minute, stepRef(job.Back.Run, job.Back.Step))
			ok = err == nil && code == 0
		}
		if ok {
			talk.ID, talk.At = p.ID, p.At
		} else {
			on(Event{Type: "text", Text: fmt.Sprintf("Step %d isn't kept any more, so this carries on from where the task is.", job.Back.Step)})
		}
	}
	req := &model.Request{Model: job.Model, Effort: effort(job), System: job.Role, MaxTokens: planOutput, Talk: talk,
		Tools: append(append([]model.Tool{}, vmTools...), h.office.Tools(job.Run)...), Messages: []model.Message{{Role: model.User, Text: job.Prompt}}}
	said := []model.Message{req.Messages[0]}
	defer func() { h.office.Saw(job.Run, asRequest(req, said)) }()
	on(Event{Type: "ready", Tools: "connected"})

	var step int32
	var batch []int32 // the steps whose answers the next call brings
	for n, fresh := 1, talk.ID == ""; ; n++ {
		if n > planSteps {
			return Event{Text: fmt.Sprintf("it took %d steps without finishing", planSteps)}, nil
		}
		if err := h.office.Allow(ctx, job.Run); err != nil {
			return Event{Text: err.Error(), Stopped: ctx.Err() != nil}, nil
		}
		resp, err := job.Plan.Complete(ctx, req)
		if ctx.Err() != nil {
			return Event{Stopped: true}, nil
		}
		var over *model.PlanOver
		if err != nil && n == 1 && !fresh && !errors.As(err, &over) { // that conversation is gone
			talk.ID, talk.At, fresh = "", "", true
			continue
		}
		if err != nil {
			return Event{}, err
		}
		h.office.Spent(job.Run, resp.Usage, resp.Micros)
		kept.ID = talk.ID
		for _, i := range batch {
			if kept.Steps[job.Run] == nil {
				kept.Steps[job.Run] = map[int32]place{}
			}
			kept.Steps[job.Run][i] = place{talk.ID, talk.At}
		}
		batch = nil
		if err := h.remember(job.Task, kept); err != nil {
			return Event{}, err
		}
		if text := strings.TrimSpace(resp.Text); text != "" {
			on(Event{Type: "text", Text: text})
		}
		answer := model.Message{Role: model.Assistant, Text: resp.Text, ToolCalls: resp.ToolCalls, Raw: resp.Raw}
		said = append(said, answer)
		if resp.Stop == model.Refusal {
			return Event{Text: "the model declined this request"}, nil
		}
		if resp.Stop != model.ToolUse {
			next := h.steered()
			if resp.Stop == model.MaxTokens {
				next = strings.TrimSpace("Your answer was too long and was cut off. Carry on, in smaller pieces.\n\n" + next)
			}
			if next == "" {
				return Event{OK: true, Text: resp.Text}, nil
			}
			talk.At = "" // the process has ended; the conversation goes on in another
			req.Messages = []model.Message{{Role: model.User, Text: next}}
			said = append(said, req.Messages[0])
			continue
		}

		answers := model.Message{Role: model.User}
		for _, tc := range resp.ToolCalls {
			began := time.Now()
			on(Event{Type: "tool", ID: tc.ID, Name: tc.Name, About: about(tc.Input)})
			out, files, err := h.do(ctx, job.Run, home, tc)
			if ctx.Err() != nil {
				return Event{Stopped: true}, nil
			}
			if errors.Is(err, errGone) {
				return Event{}, err
			}
			if err != nil {
				out = err.Error()
			}
			answers.ToolResults = append(answers.ToolResults, model.ToolResult{CallID: tc.ID, Content: out, IsError: err != nil})
			answers.Files = append(answers.Files, files...)
			step++
			batch = append(batch, step)
			on(Event{Type: "tool_done", ID: tc.ID, Name: tc.Name, At: began.UnixMilli(), MS: time.Since(began).Milliseconds(), Failed: err != nil, Output: out[:min(len(out), 8000)]})
		}
		refs := make([]string, len(batch)) // all of one turn's answers belong together
		for i, n := range batch {
			refs[i] = stepRef(job.Run, n)
		}
		h.exec(ctx, home, snap, time.Minute, refs...) // this syncs the disk too, so a stop loses no work
		answers.Text = h.steered()
		said = append(said, answers)
		req.Messages = []model.Message{answer, answers}
	}
}

func effort(job Job) string {
	if s := strings.ToLower(strings.TrimPrefix(job.Effort.String(), "EFFORT_")); s != "unspecified" {
		return s
	}
	return "medium"
}

// steered is what was said to the run since it was last asked for.
func (h *Hands) steered() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := strings.Join(h.steers, "\n\n")
	h.steers = nil
	return s
}

// about is what to say of a call: the file or the command, not all of it.
func about(input json.RawMessage) string {
	var in struct {
		Command, Title, Summary, Doing, Question, What string
		Path                                           string `json:"file_path"`
	}
	json.Unmarshal(input, &in)
	s, _, _ := strings.Cut(cmp.Or(in.Command, in.Path, in.Title, in.Summary, in.Doing, in.Question, in.What), "\n")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// do carries out what the model asked for.
func (h *Hands) do(ctx context.Context, run, home string, tc model.ToolCall) (string, []model.File, error) {
	switch tc.Name {
	case "Bash":
		var in struct {
			Command string
			Timeout int64
		}
		if err := json.Unmarshal(tc.Input, &in); err != nil || in.Command == "" {
			return "", nil, errors.New("command is missing")
		}
		wait := usualWait
		if in.Timeout > 0 {
			wait = max(min(time.Duration(in.Timeout)*time.Millisecond, longWait), time.Second)
		}
		began := time.Now()
		out, code, err := h.exec(ctx, home, in.Command, wait)
		if err != nil {
			return "", nil, err
		}
		out = middleOut(strings.ToValidUTF8(out, "\uFFFD"), mostOutput)
		if code == 137 && time.Since(began) >= wait {
			return "", nil, fmt.Errorf("%s\nIt was stopped after %s.", out, wait)
		}
		if code != 0 {
			return "", nil, fmt.Errorf("%s\nExit code %d", strings.TrimRight(out, "\n"), code)
		}
		return cmp.Or(out, "(it printed nothing)"), nil, nil
	case "Read", "Edit", "Write":
		var in struct {
			Path string `json:"file_path"`
		}
		json.Unmarshal(tc.Input, &in)
		if kind := shown[strings.ToLower(filepath.Ext(in.Path))]; tc.Name == "Read" && kind != "" {
			data, err := h.fetch(ctx, home, in.Path)
			if err != nil {
				return "", nil, err
			}
			return "Here it is.", []model.File{{Name: filepath.Base(in.Path), Type: kind, Data: data}}, nil
		}
		b, err := json.Marshal(map[string]any{"name": tc.Name, "input": tc.Input})
		if err != nil {
			return "", nil, err
		}
		h.mu.Lock()
		h.files = []File{{Data: b}}
		h.mu.Unlock()
		out, code, err := h.exec(ctx, home, `node --input-type=module -e "$1"`, time.Minute, filesJS)
		if err != nil {
			return "", nil, err
		}
		if code != 0 {
			return "", nil, errors.New(out)
		}
		return out, nil, nil
	}
	out, err := h.office.Use(ctx, run, tc)
	return out, nil, err
}

var shown = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".pdf": "application/pdf"}

// fetch brings a picture or a PDF out of the VM for the model to look at.
func (h *Hands) fetch(ctx context.Context, home, path string) ([]byte, error) {
	id := ulid.Make().String()
	h.mu.Lock()
	h.execs["work-"+id] = &command{done: make(chan struct{})} // expected by takeWork
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.execs, "work-"+id)
		h.mu.Unlock()
	}()
	from := filepath.Join(h.cfg.Dir, "work-"+id+".bundle")
	defer os.Remove(from)
	out, code, err := h.exec(ctx, home, fmt.Sprintf(`[ -f "$1" ] || { echo "There is no such file."; exit 1; }
		[ "$(wc -c <"$1")" -le %d ] || { echo "It is over 3 MB; make a smaller copy and read that."; exit 1; }
		curl -sf -T "$1" "$ORCHYD/work/$2" || { echo "It couldn't be read."; exit 1; }`, mostShown), time.Minute, path, id)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errors.New(strings.TrimSpace(out))
	}
	return os.ReadFile(from)
}

// middleOut leaves out the middle of what is too long.
func middleOut(s string, most int) string {
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most/2], "") + fmt.Sprintf("\n… (%d characters left out) …\n", len(s)-most) + strings.ToValidUTF8(s[len(s)-most/2:], "")
}

// asRequest puts what a run was shown in the form of a request to the API, as
// the ones the proxy sees are, for whoever looks into the run.
func asRequest(req *model.Request, said []model.Message) []byte {
	type block map[string]any
	var tools, msgs []block
	for _, t := range req.Tools {
		tools = append(tools, block{"name": t.Name, "description": t.Description})
	}
	for _, m := range said {
		var c []block
		for _, r := range m.ToolResults {
			c = append(c, block{"type": "tool_result", "content": r.Content})
		}
		if m.Text != "" {
			c = append(c, block{"type": "text", "text": m.Text})
		}
		for _, tc := range m.ToolCalls {
			c = append(c, block{"type": "tool_use", "name": tc.Name, "input": tc.Input})
		}
		msgs = append(msgs, block{"role": m.Role, "content": c})
	}
	b, _ := json.Marshal(block{"system": req.System, "tools": tools, "messages": msgs})
	return b
}
