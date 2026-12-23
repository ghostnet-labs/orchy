package room

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestTheSummaryIsWhatTheFleetShows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shed.sqlite")
	r, err := Open(path, "shed")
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
		if _, err := r.Summarize(ctx); err != nil { // the page asks all the time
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
	add("you", "", &pb.Event{Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: "Q-1", Text: "paint it"}}})
	add("morgan", "", &pb.Event{Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a", Summary: "Ship it?", Options: []string{"Yes"}}}})

	s, err := r.Summarize(ctx)
	if err != nil || s.Goal != "slow" || s.Done != 1 || s.Total != 2 || s.Cap != 5 || s.Spent != 0.25 || s.Hour != 0.25 ||
		len(s.Crew) != 1 || s.Crew[0].Name != "Kai" || s.Needs != 1 || s.Waiting[0].Summary != "Ship it?" || s.Active.IsZero() {
		t.Errorf("%+v %v", s, err)
	}
	add("orchyd", "", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "slow", State: pb.GoalState_GOAL_STATE_FINISHED}}})
	if s, err := r.Summarize(ctx); err != nil || s.Goal != "" || s.Total != 0 {
		t.Errorf("a goal that is over: %+v %v", s, err)
	}
	kept, _ := r.Summarize(ctx)
	again, err := Open(path, "shed")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if whole, err := again.Summarize(ctx); err != nil || !reflect.DeepEqual(whole, kept) {
		t.Errorf("kept up as it went:\n%+v\nread whole:\n%+v %v", kept, whole, err)
	}
	if old := r.folded.summary(time.Now().AddDate(0, 0, 1)); old.Spent != 0 || old.Cap != 5 {
		t.Errorf("the next day: %+v", old)
	}
}
