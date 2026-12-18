package room

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestTheSummaryIsWhatTheFleetShows(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "shed.sqlite"), "shed")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := context.Background()
	add := func(who, run string, ev *pb.Event) {
		t.Helper()
		ev.ActorId, ev.RunId = who, run
		if _, err := r.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	goal := func(id string) {
		add("morgan", "", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: id, Title: id}}})
	}
	task := func(id, goal string, st pb.TaskState) {
		add("morgan", "", &pb.Event{Body: &pb.Event_TaskCreated{TaskCreated: &pb.TaskCreated{TaskId: id, GoalId: goal}}})
		add("morgan", "", &pb.Event{Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: id, State: st}}})
	}
	add("you", "", &pb.Event{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "Shed", Settings: &pb.RoomSettings{DailyCap: &pb.Money{Micros: 5_000_000}}}}})
	add("you", "", &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "kai", Config: &pb.MemberConfig{Name: "Kai", Role: pb.Role_ROLE_ENGINEER}}}})
	goal("slow")
	task("T-1", "slow", pb.TaskState_TASK_STATE_DONE)
	task("T-2", "slow", pb.TaskState_TASK_STATE_DOING)
	task("T-3", "slow", pb.TaskState_TASK_STATE_DROPPED)
	goal("fire")
	add("orchyd", "", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "slow", State: pb.GoalState_GOAL_STATE_ACTIVE}}})
	add("kai", "r1", &pb.Event{Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{MemberId: "kai"}}})
	add("kai", "r1", &pb.Event{Body: &pb.Event_RunStep{RunStep: &pb.RunStep{}}})
	add("kai", "r1", &pb.Event{Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: &pb.Money{Micros: 250_000}}}})
	add("morgan", "", &pb.Event{Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a", Summary: "Ship it?", Options: []string{"Yes"}}}})
	add("you", "", &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: "100% blue_paint"}}})

	s, err := r.Summarize(ctx)
	if err != nil || s.Goal != "slow" || s.Done != 1 || s.Total != 2 || s.Cap != 5 || s.Spent != 0.25 || s.Hour != 0.25 ||
		len(s.Crew) != 1 || s.Crew[0].Name != "Kai" || s.Needs != 1 || s.Waiting[0].Summary != "Ship it?" || s.Activity[len(s.Activity)-1] == 0 {
		t.Errorf("%+v %v", s, err)
	}
	if old := r.summary(nil, time.Now()); old.Cap != 0 {
		t.Errorf("%+v", old)
	}
	for q, n := range map[string]int{"BLUE 100%": 1, "blue%paint": 0, "blue_": 1, "red": 0, " ": 0} {
		if got, err := r.Search(ctx, q, 5); err != nil || len(got) != n {
			t.Errorf("%q found %v, %v", q, got, err)
		}
	}
}
