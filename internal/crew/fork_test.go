package crew

import (
	"context"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestATurnCanBeAskedAgainWithoutActing(t *testing.T) {
	s := play(t, 20, model.Says("Yes."), costs(model.Calls("1", "start_goal", map[string]any{"title": "other", "budget_usd": 1}), 0.5))
	s.write("shall we?")
	run := s.until("Morgan's turn", 1, finished).RunId
	s.add(person, &pb.Event{RunId: run, Body: &pb.Event_RunForked{RunForked: &pb.RunForked{NewRunId: "again", Model: "claude-fable-5-2", Steer: "Be bold."}}})
	ev := s.until("the other answer", 2, finished)
	req := s.fake.Calls()[1]
	if ev.RunId != "again" || !strings.Contains(ev.GetRunFinished().Summary, "would call start_goal") || ev.GetRunFinished().Cost.Micros != 500_000 {
		t.Errorf("%v", ev)
	}
	if req.Model != "claude-fable-5-2" || !strings.Contains(req.Messages[0].Text, "shall we?") || !strings.Contains(req.Messages[0].Text, "Be bold.") || !strings.Contains(req.System, "You are the Director") {
		t.Errorf("asked %s:\n%s", req.Model, req.Messages[0].Text)
	}
	if st := fold(s.events()); st.goal != nil {
		t.Error("it acted")
	}
	parts, err := s.r.Context(context.Background(), run)
	if err != nil || len(parts) < 3 || parts[0].Kind != "system" || parts[2].Kind != "brief" {
		t.Errorf("%d parts kept, %v", len(parts), err)
	}
}

func TestACodingRunCarriesOnWithAnotherModel(t *testing.T) {
	hold := func(ctx context.Context, b *bench, j hands.Job) (hands.Event, error) {
		b.office.Saw(j.Run, []byte(`{"system":[{"type":"text","text":"be good"}],"tools":[{"name":"Bash","description":"runs"}],"messages":[{"role":"user","content":"the task"},{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]},{"role":"user","content":[{"type":"tool_result","content":"a.go"}]}]}`))
		<-ctx.Done()
		return hands.Event{Stopped: true}, nil
	}
	b := &bench{runs: []func(context.Context, *bench, hands.Job) (hands.Event, error){hold, handsIn}}
	s := workshop(t, b, model.NewFake(model.Says("ok")), nil, 5, "kai: parse")
	run := s.until("Kai", 1, func(ev *pb.Event) bool { return ev.GetRunStarted().GetKind() == pb.RunKind_RUN_KIND_CODING }).RunId
	b.count(s.ctx, 1)
	s.add(person, &pb.Event{RunId: run, Body: &pb.Event_RunForked{RunForked: &pb.RunForked{NewRunId: "x", Model: "claude-fable-5-2", Steer: "use a table", FromStep: 1}}})
	s.until("T-1 handed in", 1, became("T-1", pb.TaskState_TASK_STATE_REVIEW))
	if j := b.jobs[1]; j.Back != (hands.Point{Run: run, Step: 1}) || b.jobs[0].Back != (hands.Point{}) {
		t.Errorf("went back to %+v", j.Back)
	}
	if st := fold(s.events()); st.tasks[0].back != (hands.Point{}) {
		t.Error("the next run would go back again")
	}
	if j := b.jobs[1]; j.Model != "claude-fable-5-2" || !strings.Contains(j.Prompt, "use a table") || b.jobs[0].Model != "claude-opus-5-5" {
		t.Errorf("carried on with %s:\n%s", j.Model, j.Prompt)
	}
	if st, err := b.office.(*Crew).state(context.Background()); err != nil || st.members["kai"].cfg.Model != "claude-opus-5-5" {
		t.Errorf("the run changed the state that others read, %v", err)
	}
	parts, _ := s.r.Context(context.Background(), run)
	var kinds []string
	for _, p := range parts {
		kinds = append(kinds, p.Kind)
	}
	if got := strings.Join(kinds, " "); got != "system tools brief said result" || parts[4].Text != "a.go" {
		t.Errorf("kept %s", got)
	}
	s.add(person, &pb.Event{RunId: run, Body: &pb.Event_RunForked{RunForked: &pb.RunForked{NewRunId: "y", Model: "claude-fable-5-2"}}})
	s.until("a word about it", 1, said(daemon, "isn't being worked on any more"))
}
