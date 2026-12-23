package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func TestARoomIsPutAwayTakenOutAndDeleted(t *testing.T) {
	s, _ := start(t)
	ctx := context.Background()
	var log []string
	s.OnRoom = func(r *room.Room) { log = append(log, "start "+r.ID) }
	s.OnGone = func(id string) { log = append(log, "stop "+id) }
	s.OnDelete = func(_ context.Context, id string) error { log = append(log, "delete "+id); return nil }
	do := func(id string, c *pb.Command) *pb.CommandResult { c.RoomId = id; return s.command(ctx, c) }
	must := func(id string, c *pb.Command) {
		t.Helper()
		if r := do(id, c); !r.Ok {
			t.Fatal(r.Message)
		}
	}
	must("", &pb.Command{Action: &pb.Command_CreateRoom{CreateRoom: &pb.CreateRoom{Name: "Shed"}}})
	r, _ := s.Room("shed")
	for _, ev := range []*pb.Event{
		{RunId: "1", Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{Provider: pb.Provider_PROVIDER_ANTHROPIC}}},
		{RunId: "1", Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: &pb.Money{Micros: 2_000_000}}}},
	} {
		ev.ActorId = "morgan"
		if _, err := r.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	delete := func(name string) *pb.Command {
		return &pb.Command{Action: &pb.Command_DeleteRoom{DeleteRoom: &pb.DeleteRoom{Name: name}}}
	}
	must("shed", &pb.Command{Action: &pb.Command_ArchiveRoom{ArchiveRoom: &pb.ArchiveRoom{}}})
	if do("shed", say("hi").GetCommand()).Ok {
		t.Error("an archived room took a message")
	}
	must("shed", &pb.Command{Action: &pb.Command_RestoreRoom{RestoreRoom: &pb.RestoreRoom{}}})
	must("shed", &pb.Command{Action: &pb.Command_ArchiveRoom{ArchiveRoom: &pb.ArchiveRoom{}}})
	must("shed", &pb.Command{Action: &pb.Command_RestoreRoom{RestoreRoom: &pb.RestoreRoom{}}})
	if do("shed", delete("she")).Ok {
		t.Error("deleted without its name")
	}
	// In use: its crew stops, and it is only archived if its VM can't go.
	gone := s.OnDelete
	s.OnDelete = func(context.Context, string) error { return errors.New("tart is stuck") }
	if do("shed", delete("Shed")).Ok {
		t.Error("said deleted when its VM stayed")
	}
	if sum, err := r.Summarize(ctx); err != nil || !sum.Archived {
		t.Errorf("it isn't archived: %v", err)
	}
	s.OnDelete = gone
	must("shed", delete("Shed"))
	if _, err := s.Room("shed"); err == nil {
		t.Error("it is still there")
	}
	if got := strings.Join(log, ", "); got != "start shed, stop shed, start shed, stop shed, start shed, stop shed, stop shed, delete shed" {
		t.Error(got)
	}
	now := time.Now()
	use, err := s.Usage(ctx, now)
	day, derr := s.SpentBy(ctx, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	if err != nil || derr != nil || use[0].Spent != 2 || day[""] != 2_000_000 {
		t.Errorf("its cost was forgotten: %+v, %v today", use[0], day)
	}
}

func TestANewRoomCanStartWithAnothersCrew(t *testing.T) {
	s, _ := start(t)
	ctx := context.Background()
	make := func(x *pb.CreateRoom) {
		t.Helper()
		if r := s.command(ctx, &pb.Command{Action: &pb.Command_CreateRoom{CreateRoom: x}}); !r.Ok {
			t.Fatal(r.Message)
		}
	}
	make(&pb.CreateRoom{Name: "one"})
	one, _ := s.Room("one")
	if evs, _ := one.Since(ctx, 0, 1); !slices.Contains(evs[0].GetRoomCreated().Settings.Registries, "proxy.golang.org") {
		t.Error("a new room can't download packages")
	}
	set := DefaultSettings()
	set.HopLimit, set.DigestHour, set.Registries = 3, 18, []string{"registry.npmjs.org"}
	for _, c := range []*pb.Command{
		{RoomId: "one", Action: &pb.Command_UpsertMember{UpsertMember: &pb.UpsertMember{MemberId: "quinn", Config: &pb.MemberConfig{Name: "Quinn", Role: pb.Role_ROLE_TECH_LEAD, Model: "claude-opus-5-5"}}}},
		{RoomId: "one", Action: &pb.Command_RemoveMember{RemoveMember: &pb.RemoveMember{MemberId: "morgan"}}},
		{RoomId: "one", Action: &pb.Command_UpdateRoomSettings{UpdateRoomSettings: &pb.UpdateRoomSettings{Settings: set}}},
	} {
		if r := s.command(ctx, c); !r.Ok {
			t.Fatal(r.Message)
		}
	}
	make(&pb.CreateRoom{Name: "two", TemplateId: "one"})
	r, _ := s.Room("two")
	quinn, _ := r.HasMember(ctx, "quinn")
	morgan, _ := r.HasMember(ctx, "morgan")
	evs, _ := r.Since(ctx, 0, 1)
	if !quinn || morgan || evs[0].GetRoomCreated().Settings.HopLimit != 3 || evs[0].GetRoomCreated().Settings.DigestHour != 18 {
		t.Errorf("quinn %v, morgan %v, %v", quinn, morgan, evs[0])
	}
	set.Registries = []string{"http://evil"}
	if checkSettings(set) == nil {
		t.Error("that isn't a host name")
	}
}

func TestWaitingForAnotherRoomsGoal(t *testing.T) {
	s, _ := start(t)
	ctx := context.Background()
	add := func(id string, ev *pb.Event) {
		t.Helper()
		r, err := s.CreateRoom(id)
		if err != nil {
			t.Fatal(err)
		}
		ev.ActorId = "morgan"
		if _, err := r.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	add("client", &pb.Event{Body: &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: "Q-1", Text: "client"}}})
	add("api", &pb.Event{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "The API"}}})
	hold := func(room string) *pb.CommandResult {
		return s.command(ctx, &pb.Command{RoomId: "client", Action: &pb.Command_QueueHold{QueueHold: &pb.QueueHold{ItemId: "Q-1", RoomId: room}}})
	}
	if hold("api").Ok || hold("client").Ok || hold("nowhere").Ok {
		t.Error("it waits for nothing")
	}
	add("api", &pb.Event{Body: &pb.Event_GoalStarted{GoalStarted: &pb.GoalStarted{GoalId: "g1", Title: "v2"}}})
	if x := hold("the api"); !x.Ok {
		t.Fatal(x.Message)
	}
	r, _ := s.Room("client")
	if sum, _ := r.Summarize(ctx); sum.Queue[0].After == nil || sum.Queue[0].After.Title != "v2" || sum.Queue.Next() != nil {
		t.Errorf("%+v", sum.Queue[0])
	}
	add("api", &pb.Event{Body: &pb.Event_GoalStateChanged{GoalStateChanged: &pb.GoalStateChanged{GoalId: "g1", State: pb.GoalState_GOAL_STATE_FINISHED}}})
	if _, st, err := s.Elsewhere(ctx, "api", "g1"); err != nil || st != pb.GoalState_GOAL_STATE_FINISHED {
		t.Errorf("%v %v", st, err)
	}
	if x := hold(""); !x.Ok {
		t.Error(x.Message)
	}
	if sum, _ := r.Summarize(ctx); sum.Queue.Next() == nil {
		t.Error("it still waits")
	}
}
