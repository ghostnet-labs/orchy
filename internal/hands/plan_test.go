package hands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ghostnet-labs/orchy/internal/model"
)

// planned plays a script and names the conversation, as Claude Code does.
type planned struct {
	*model.Fake
	id    string
	calls int
	took  []model.Talk // what each new conversation was opened with
}

func (p *planned) Complete(ctx context.Context, req *model.Request) (*model.Response, error) {
	if req.Messages[0].Role == model.User {
		p.took = append(p.took, *req.Talk)
		if req.Talk.ID == "gone" {
			return nil, fmt.Errorf("No conversation found")
		}
	}
	p.calls++
	if req.Talk.ID == "" || req.Talk.At != "" && req.Messages[0].Role == model.User {
		req.Talk.ID = p.id
	}
	req.Talk.At = fmt.Sprintf("u%d", p.calls)
	was := *req // it is changed for the next call
	return p.Fake.Complete(ctx, &was)
}

func TestACodingRunOnThePlanWorksInTheVM(t *testing.T) {
	h, o, _ := setup(t, "")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	type in map[string]any
	png := "\x89PNG\r\n"
	outside := filepath.Join(t.TempDir(), "x")
	p := &planned{id: "s1", Fake: model.NewFake(
		model.Calls("1", "Read", in{"file_path": "a.txt"}),
		model.Calls("2", "Write", in{"file_path": "new/b.txt", "content": strings.Repeat("long ", 60_000) + "\nend $HOME `x`\n"}), // too long for a command
		model.Calls("3", "Edit", in{"file_path": "a.txt", "old_string": "one", "new_string": "two"}),
		model.Calls("4", "Edit", in{"file_path": "a.txt", "old_string": "one", "new_string": "three"}),
		model.Calls("5", "Write", in{"file_path": outside, "content": "x"}),
		model.Calls("6", "Bash", in{"command": `cat a.txt; tail -1 new/b.txt; printf '` + `\211PNG\r\n' > p.png; exit 3`}),
		model.Calls("7", "Read", in{"file_path": "p.png"}),
		model.Calls("8", "Bash", in{"command": `curl -s -X POST -d '{"model":"claude-opus-5-5"}' "$ORCHYD/v1/messages"`}),
		model.Calls("9", "Bash", in{"command": "sleep 5", "timeout": 300}),
		model.Calls("10", "notice", in{"what": "hi"}),
		model.Says("all done"),
	)}
	j := job("r1", "go")
	j.Plan = p
	var log []string
	on := func(ev Event) {
		if ev.Type == "tool_done" && ev.ID == "1" {
			h.Steer(ctx, "r1", "use tabs")
		}
		log = append(log, strings.TrimSpace(fmt.Sprintf("%s %s %s%s%s %v", ev.Type, ev.Name, ev.About, ev.Text, ev.Output, ev.Failed)))
	}
	end, err := h.Code(ctx, j, on)
	all := strings.Join(log, "\n")
	if err != nil || !end.OK || end.Text != "all done" {
		t.Fatalf("%+v %v\n%s", end, err, all)
	}
	for _, want := range []string{"tool Read a.txt", "tool_done Read      1\tone\n false", "Edit old_string isn't in the file", "Write only inside the task's worktree", "tool_done Bash two\nend $HOME `x`\nExit code 3 true",
		"on the Claude plan, so nothing in the VM may use the API key", "It was stopped after 1s. true", "tool_done notice noted false"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("it wrote outside the worktree")
	}
	calls := p.Calls()
	if m := calls[1].Messages[1]; m.Text != "use tabs" || m.ToolResults[0].CallID != "1" {
		t.Errorf("the steer: %+v", m)
	}
	if f := calls[7].Messages[1].Files; len(f) != 1 || string(f[0].Data) != png || f[0].Type != "image/png" {
		t.Errorf("the picture: %+v", f)
	}
	if len(o.used) != 1 || o.used[0] != `r1 notice {"what":"hi"}` || o.calls != 11 {
		t.Errorf("used %q, asked %d times whether it may go on", o.used, o.calls)
	}

	// More work on the task goes on in the same conversation, and going back to a
	// step brings back its files and that place in it.
	p.Fake, p.took = model.NewFake(model.Says("ok")), nil
	j.Run = "r2"
	if _, err := h.Code(ctx, j, on); err != nil || p.took[0].ID != "s1" || p.took[0].At != "" {
		t.Errorf("%+v %v", p.took, err)
	}
	p.Fake, p.took, p.id = model.NewFake(model.Calls("1", "Bash", in{"command": "cat a.txt; ls"}), model.Says("ok")), nil, "s2"
	j.Run, j.Back, log = "r3", Point{"r1", 2}, nil
	if _, err := h.Code(ctx, j, on); err != nil || p.took[0].ID != "s1" || p.took[0].At != "u3" || !strings.Contains(strings.Join(log, "\n"), "tool_done Bash one\na.txt\nnew\n false") {
		t.Errorf("%+v %v\n%s", p.took, err, strings.Join(log, "\n"))
	}
	if m := h.recall("T-1"); m.ID != "s2" {
		t.Errorf("it carries on in %q", m.ID)
	}

	// Without that conversation it starts another.
	h.remember("T-1", remembered{ID: "gone"})
	p.Fake, p.took = model.NewFake(model.Says("ok")), nil
	j.Run, j.Back = "r4", Point{}
	if end, err := h.Code(ctx, j, on); err != nil || !end.OK || len(p.took) != 2 || p.took[1].ID != "" {
		t.Errorf("%+v %+v %v", p.took, end, err)
	}

	// It can be stopped in the middle of a command.
	run, halt := context.WithCancel(ctx)
	p.Fake = model.NewFake(model.Calls("1", "Bash", in{"command": "sleep 30"}))
	j.Run = "r5"
	began := time.Now()
	end, err = h.Code(run, j, func(ev Event) {
		if ev.Type == "tool" {
			time.AfterFunc(200*time.Millisecond, halt)
		}
	})
	if err != nil || !end.Stopped || time.Since(began) > 10*time.Second {
		t.Errorf("stopping gave %+v %v after %s", end, err, time.Since(began))
	}
}

func TestLongOutputLosesItsMiddle(t *testing.T) {
	s := middleOut(strings.Repeat("é", 1000)+"end", 100)
	if !strings.HasPrefix(s, "éé") || !strings.HasSuffix(s, "éend") || !strings.Contains(s, "left out") || slices.Contains([]rune(s), '\uFFFD') {
		t.Error(s)
	}
}
