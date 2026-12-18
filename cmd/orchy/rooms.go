package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

var errUsage = errors.New("usage")

// work carries out the commands for the rooms: pause, resume and queue.
func (s *setup) work(args []string) error {
	name := ""
	if len(args) > 1 {
		name = args[1]
	}
	switch {
	case args[0] == "pause" && len(args) == 1:
		if err := s.send("", &pb.Command{Action: &pb.Command_PauseAll{PauseAll: &pb.PauseAll{}}}); err != nil {
			return err
		}
		s.say("Every room is paused. orchy resume takes them up again.")
	case args[0] == "resume" && len(args) == 1:
		if err := s.send("", &pb.Command{Action: &pb.Command_ResumeAll{ResumeAll: &pb.ResumeAll{}}}); err != nil {
			return err
		}
		s.say("Resumed, except for rooms that were paused on their own.")
	case args[0] == "pause" && len(args) == 2:
		return s.send(name, &pb.Command{Action: &pb.Command_PauseRoom{PauseRoom: &pb.PauseRoom{}}})
	case args[0] == "resume" && len(args) == 2:
		return s.send(name, &pb.Command{Action: &pb.Command_ResumeRoom{ResumeRoom: &pb.ResumeRoom{}}})
	case args[0] == "queue" && len(args) >= 2:
		r, err := s.room(name)
		if err != nil {
			return err
		}
		if len(args) > 2 {
			c, err := change(r.Queue, args[2], args[3:])
			if err != nil {
				return err
			}
			if err := s.send(r.ID, c); err != nil {
				return err
			}
			if r, err = s.room(r.ID); err != nil {
				return err
			}
		}
		if len(r.Queue) == 0 {
			s.say("The Queue is empty.")
		}
		for i, q := range r.Queue {
			urgent := ""
			if q.Urgent {
				urgent = "  (urgent)"
			}
			s.say("%d. %s%s", i+1, q.Text, urgent)
		}
	default:
		return errUsage
	}
	return nil
}

// change is the command that does one thing to a Queue. An item is named by its
// place in it.
func change(q room.Queue, what string, args []string) (*pb.Command, error) {
	if what == "add" && len(args) == 1 {
		return &pb.Command{Action: &pb.Command_QueueAdd{QueueAdd: &pb.QueueAdd{Text: args[0]}}}, nil
	}
	want := map[string]int{"edit": 2, "move": 2, "urgent": 1, "cancel": 1}[what]
	if want == 0 || len(args) != want {
		return nil, errUsage
	}
	place := func(x string) (int, error) {
		n, err := strconv.Atoi(x)
		if err != nil || n < 1 || n > len(q) {
			return 0, fmt.Errorf("there is no number %s on the Queue", x)
		}
		return n - 1, nil
	}
	at, err := place(args[0])
	if err != nil {
		return nil, err
	}
	id := q[at].ID
	switch what {
	case "edit":
		return &pb.Command{Action: &pb.Command_QueueEdit{QueueEdit: &pb.QueueEdit{ItemId: id, Text: args[1]}}}, nil
	case "urgent":
		return &pb.Command{Action: &pb.Command_QueueMarkUrgent{QueueMarkUrgent: &pb.QueueMarkUrgent{ItemId: id}}}, nil
	case "cancel":
		return &pb.Command{Action: &pb.Command_QueueCancel{QueueCancel: &pb.QueueCancel{ItemId: id}}}, nil
	}
	to, err := place(args[1])
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, x := range q {
		ids = append(ids, x.ID)
	}
	ids = slices.Insert(slices.Delete(ids, at, at+1), to, id)
	return &pb.Command{Action: &pb.Command_QueueReorder{QueueReorder: &pb.QueueReorder{ItemIds: ids}}}, nil
}

// room finds a room in use by its name or id.
func (s *setup) room(name string) (room.Summary, error) {
	rooms, err := s.rooms()
	if err != nil {
		return room.Summary{}, fmt.Errorf("orchyd doesn't answer at http://%s; see orchy --status", s.addr)
	}
	var names []string
	for _, r := range rooms {
		if r.Archived {
			continue
		}
		if strings.EqualFold(r.ID, name) || strings.EqualFold(r.Name, name) {
			return r, nil
		}
		names = append(names, r.Name)
	}
	return room.Summary{}, fmt.Errorf("there is no room %q; there is: %s", name, strings.Join(names, ", "))
}

// send gives orchyd one command, for the room called name if it is for one.
func (s *setup) send(name string, c *pb.Command) error {
	if name != "" {
		r, err := s.room(name)
		if err != nil {
			return err
		}
		c.RoomId = r.ID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+s.addr+"/ws", nil)
	if err != nil {
		return fmt.Errorf("orchyd doesn't answer at http://%s; see orchy --status", s.addr)
	}
	defer ws.CloseNow()
	data, err := proto.Marshal(&pb.ClientFrame{RequestId: "orchy", Frame: &pb.ClientFrame_Command{Command: c}})
	if err != nil {
		return err
	}
	if err := ws.Write(ctx, websocket.MessageBinary, data); err != nil {
		return err
	}
	_, data, err = ws.Read(ctx)
	if err != nil {
		return err
	}
	f := &pb.ServerFrame{}
	if err := proto.Unmarshal(data, f); err != nil {
		return err
	}
	if r := f.GetResult(); !r.GetOk() {
		return errors.New(r.GetMessage() + f.GetError().GetMessage())
	}
	return nil
}
