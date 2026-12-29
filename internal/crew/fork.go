package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// What an agent was shown, kept for whoever looks into a run, and trying a run
// again another way.

// partClip is how much of one part is kept. A turn's system prompt and brief
// are kept whole, since a fork is made from them.
const partClip = 20_000

// shown lists what a turn's request holds.
func shown(req *model.Request) (parts []room.Part) {
	parts = append(parts, room.Part{Kind: "system", Name: "Charter, role and rules", Text: req.System})
	var tools []string
	for _, t := range req.Tools {
		tools = append(tools, t.Name+": "+t.Description)
	}
	parts = append(parts, room.Part{Kind: "tools", Name: fmt.Sprintf("%d tools", len(tools)), Text: strings.Join(tools, "\n")})
	for i, m := range req.Messages {
		if i == 0 {
			parts = append(parts, room.Part{Kind: "brief", Name: "The room as it stood", Text: m.Text})
			continue
		}
		if m.Text != "" {
			parts = append(parts, room.Part{Kind: "said", Name: "What it said", Text: clip(m.Text, partClip)})
		}
		for _, c := range m.ToolCalls {
			parts = append(parts, room.Part{Kind: "said", Name: "It called " + c.Name, Text: clip(string(c.Input), partClip)})
		}
		for _, r := range m.ToolResults {
			parts = append(parts, room.Part{Kind: "result", Name: "The answer", Text: clip(r.Content, partClip)})
		}
	}
	return parts
}

// Saw keeps the latest request a coding run made, as the proxy passed it on.
func (c *Crew) Saw(run string, body []byte) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	if l := c.live[run]; l != nil {
		l.saw = body
	}
}

// block is one piece of a Messages API request.
type block struct {
	Type, Text, Name string
	Input            json.RawMessage
	Content          json.RawMessage
}

func blocks(raw json.RawMessage) (out []block) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []block{{Type: "text", Text: text}}
	}
	json.Unmarshal(raw, &out)
	return out
}

// requested lists what a coding run's request holds.
func requested(body []byte) (parts []room.Part) {
	var req struct {
		System   json.RawMessage
		Tools    []struct{ Name, Description string }
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	var sys []string
	for _, b := range blocks(req.System) {
		sys = append(sys, b.Text)
	}
	parts = append(parts, room.Part{Kind: "system", Name: "Coding tool, role and rules", Text: clip(strings.Join(sys, "\n\n"), 5*partClip)})
	var tools []string
	for _, t := range req.Tools {
		tools = append(tools, t.Name+": "+t.Description)
	}
	parts = append(parts, room.Part{Kind: "tools", Name: fmt.Sprintf("%d tools", len(tools)), Text: clip(strings.Join(tools, "\n"), 5*partClip)})
	for _, m := range req.Messages {
		for _, b := range blocks(m.Content) {
			x := room.Part{Kind: "said", Name: "What it said", Text: b.Text}
			switch {
			case b.Type == "tool_use":
				x.Name, x.Text = "It called "+b.Name, string(b.Input)
			case b.Type == "tool_result":
				x.Kind, x.Name = "result", "The answer"
				var all []string
				for _, y := range blocks(b.Content) {
					all = append(all, y.Text)
				}
				x.Text = strings.Join(all, "\n")
			case m.Role == "user":
				x.Kind, x.Name = "brief", "Its task, and what it was told"
			}
			if x.Text = clip(x.Text, partClip); x.Text != "" {
				parts = append(parts, x)
			}
		}
	}
	return parts
}

// fork tries a run again another way, because the person asked to. A coding run
// carries on from where it is, on another model or with a steer. A turn is
// asked again from what it was shown then, and only says what it would do.
func (c *Crew) fork(ev *pb.Event) {
	s, x := c.now, ev.GetRunForked()
	was, ok := s.ran[ev.RunId]
	if !ok {
		return
	}
	t := s.task(was.task)
	if was.kind != pb.RunKind_RUN_KIND_CODING || t == nil {
		c.forks = append(c.forks, ev)
		return
	}
	if t.state == pb.TaskState_TASK_STATE_DONE || t.state == pb.TaskState_TASK_STATE_REVIEW || t.state == pb.TaskState_TASK_STATE_DROPPED {
		c.refuse = append(c.refuse, fmt.Sprintf("%s isn't being worked on any more, so there is nothing to carry on from. Ask for a change instead, and it goes back to %s.", t.id, s.nameOf(t.owner)))
		return
	}
	how := "Carry on from where it is."
	if x.FromStep > 0 {
		how = fmt.Sprintf(named("The person had you go back to just after step %d of an earlier run. The checkout is as it was then, and what came later is undone."), x.FromStep)
	}
	if x.Steer != "" {
		how += " They want it done differently from here: " + x.Steer
	}
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	for _, l := range c.live {
		if l.task == t.id && c.busy[l.who] != nil {
			l.forked = how
			c.busy[l.who]()
			return
		}
	}
	c.again = append(c.again, again{t.id, how}) // it had stopped
}

// again is a task to start again, and how.
type again struct{ task, how string }

func startAgain(x again) *pb.Event {
	return &pb.Event{ActorId: daemon, TaskId: x.task, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: x.task, State: pb.TaskState_TASK_STATE_TODO,
		Reason: "Carrying on another way, as you asked.", Detail: x.how}}}
}

// askAgain runs a turn's fork.
func (c *Crew) askAgain(ctx, life context.Context, ev *pb.Event, who string) {
	x := ev.GetRunForked()
	run := x.NewRunId
	c.begin(run, who, "")
	defer c.end(run)
	add := func(body *pb.Event) {
		body.ActorId, body.RunId = who, run
		if _, err := c.room.Append(life, body); err != nil {
			c.oops(err)
		}
	}
	p := pb.Provider_PROVIDER_ANTHROPIC
	if !strings.HasPrefix(x.Model, "claude-") {
		p = pb.Provider_PROVIDER_OPENAI
	}
	began := time.Now()
	fin := &pb.RunFinished{Result: pb.RunResult_RUN_RESULT_OK}
	s, err := c.state(life)
	if err != nil {
		c.oops(err)
		return
	}
	me := s.members[who]
	add(&pb.Event{Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{Kind: pb.RunKind_RUN_KIND_MODEL_CALL, MemberId: who, Provider: p, Model: x.Model, Effort: me.cfg.Effort, ForkedFromRunId: ev.RunId, OnPlan: p == pb.Provider_PROVIDER_ANTHROPIC && c.Governor.OnPlan()}}})
	text, err := c.wouldDo(ctx, run, me, p, x, ev.RunId)
	if err != nil {
		fin.Result, text = pb.RunResult_RUN_RESULT_FAILED, err.Error()
	}
	fin.Summary, fin.LatencyMs = text, time.Since(began).Milliseconds()
	c.bill(run, fin)
	add(&pb.Event{Body: &pb.Event_RunFinished{RunFinished: fin}})
}

func (c *Crew) wouldDo(ctx context.Context, run string, me *member, p pb.Provider, x *pb.RunForked, from string) (string, error) {
	ctx, done := context.WithCancel(ctx) // it is asked once, so nothing waits for its tools
	defer done()
	parts, err := c.room.Context(ctx, from)
	if err != nil {
		return "", err
	}
	effort := me.cfg.Effort
	if effort == pb.Effort_EFFORT_UNSPECIFIED {
		effort = pb.Effort_EFFORT_MEDIUM
	}
	req := &model.Request{Model: x.Model, Effort: short(max(effort, model.LeastEffort(x.Model)).String()), Tools: toolsFor(me, false), MaxTokens: maxOutputOpenAI}
	for _, part := range parts {
		switch part.Kind {
		case "system":
			req.System = part.Text
		case "brief":
			text := part.Text
			if x.Steer != "" {
				text += named("\n\n## From the person, about this turn in particular\n") + x.Steer
			}
			req.Messages = []model.Message{{Role: model.User, Text: text}}
		}
	}
	if len(req.Messages) == 0 {
		return "", errors.New("what that run was shown wasn't kept, so it can't be asked again")
	}
	provider, err := c.providers(p)
	if err != nil {
		return "", err
	}
	if err := c.Allow(ctx, run); err != nil {
		return "", err
	}
	w := c.writing(ctx, run)
	req.OnText = w.add
	resp, err := c.complete(ctx, p, provider, req)
	w.end()
	if resp != nil {
		c.Spent(run, resp.Usage, resp.Micros)
	}
	if err != nil {
		return "", err
	}
	if resp.Stop == model.Refusal {
		return "", errors.New("the model declined this request")
	}
	req.Messages = append(req.Messages, model.Message{Role: model.Assistant, Text: resp.Text, ToolCalls: resp.ToolCalls})
	if err := c.room.SaveContext(ctx, run, shown(req)); err != nil {
		c.oops(err)
	}
	out := []string{strings.TrimSpace(resp.Text)}
	for _, tc := range resp.ToolCalls {
		out = append(out, "- It would call "+tc.Name+": "+clip(inWords(tc.Input), 600))
	}
	return strings.TrimSpace(strings.Join(out, "\n")), nil
}
