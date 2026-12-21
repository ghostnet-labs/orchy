package crew

import (
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestALongTurnIsSummedUpAndGoesOn(t *testing.T) {
	look := func(read int64) model.Step {
		return model.Step{Reply: &model.Response{Stop: model.ToolUse, Usage: model.Usage{Input: 10, CacheRead: read, Output: 90},
			ToolCalls: []model.ToolCall{{ID: "c", Name: "search_history", Input: []byte(`{"query":"kiln"}`)}}}}
	}
	says := func(text string) model.Step {
		return model.Step{Reply: &model.Response{Stop: model.EndTurn, Text: text, Usage: model.Usage{Input: 500}}}
	}
	s := play(t, 5, look(60_000), look(120_000), says("The kiln is in src/kiln.go, line 4."), look(9_000), says("Found it."))
	s.write("where is the kiln?")
	s.until("the answer", 1, said("morgan", "Found it."))
	fin := s.until("the end", 1, finished).GetRunFinished()

	calls := s.fake.Calls()
	if len(calls) != 5 || len(calls[3].Messages) == 0 {
		t.Fatalf("%d calls", len(calls))
	}
	if last := calls[2].Messages[len(calls[2].Messages)-1].Text; last != sumUpNow {
		t.Errorf("it was asked %q", last)
	}
	first := calls[4].Messages[0].Text
	if !strings.Contains(first, "where is the kiln?") || !strings.Contains(first, "src/kiln.go, line 4") {
		t.Errorf("it went on from %q", first)
	}
	var steps, about []string
	var at []int64
	for _, ev := range s.events() {
		if x := ev.GetRunStep(); x != nil {
			steps, about, at = append(steps, x.Tool), append(about, x.Summary), append(at, x.ContextTokens)
		}
		if x := ev.GetRunStarted(); x != nil && x.ContextLimit != 100_000 {
			t.Errorf("limit %d", x.ContextLimit)
		}
	}
	if strings.Join(steps, " ") != "search_history search_history Sum up search_history" || about[2] != "its context, from 120k tokens" || at[1] != 120_100 || at[3] != 9_100 || fin.ContextTokens != 500 {
		t.Errorf("%v %q %v, %d at the end", steps, about, at, fin.ContextTokens)
	}
}

func TestWhereEachAgentIsSummedUp(t *testing.T) {
	for _, x := range []struct {
		role pb.Role
		own  int64
		want int
	}{{pb.Role_ROLE_DIRECTOR, 40_000, 100_000}, {pb.Role_ROLE_TECH_LEAD, 0, 120_000}, {pb.Role_ROLE_ENGINEER, 0, 200_000}, {pb.Role_ROLE_ENGINEER, 400_000, 400_000}, {pb.Role_ROLE_ENGINEER, 50_000, 100_000}} {
		if got := compactAt(&member{cfg: &pb.MemberConfig{Role: x.role, ContextCapTokens: x.own}}); got != x.want {
			t.Errorf("%v with %d: %d", x.role, x.own, got)
		}
	}
}
