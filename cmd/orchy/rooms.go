package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
	"github.com/ghostnet-labs/orchy/internal/server"
)

var errUsage = errors.New("usage")

// work carries out the commands for the rooms: pause, resume and queue.
func (s *setup) work(args []string) error {
	name := ""
	if len(args) > 1 {
		name = args[1]
	}
	switch {
	case args[0] == "swap" && len(args) == 3: // orchyd's own; see internal/release
		return s.swap(args[1], args[2])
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
			if q.After != nil {
				urgent = fmt.Sprintf("  (after %q in %s)", q.After.Title, q.After.Name)
			}
			s.say("%d. %s%s", i+1, q.Text, urgent)
		}
	case args[0] == "join" && (len(args) == 2 || len(args) == 3):
		return s.join(name, strings.Join(args[2:], ""))
	case args[0] == "place" && len(args) == 2: // for bootstrap.sh
		return s.place(name)
	case args[0] == "pack" && len(args) == 3: // for scripts/release.py
		return s.pack(name, args[2])
	case args[0] == "backup" && len(args) == 2:
		return s.save(name)
	case args[0] == "restore" && len(args) == 2:
		if err := s.putBack(name); err != nil {
			return err
		}
		s.say("Your rooms are back.")
	case args[0] == "phone" && s.of != nil:
		return fmt.Errorf("that is done on the Mac your rooms are on, %s", s.of.Host)
	case args[0] == "phone" && len(args) == 2 && (name == "on" || name == "off"):
		return s.phone(name, os.Stdin)
	case args[0] == "crew" && len(args) == 2:
		r, err := s.room(name)
		if err != nil {
			return err
		}
		f, err := s.crew(r.ID)
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			return err
		}
		s.say("%s", b)
	case args[0] == "crew" && len(args) == 4 && args[2] == "set":
		return s.setCrew(name, args[3])
	default:
		return errUsage
	}
	return nil
}

func (s *setup) crew(id string) (*server.CrewFile, error) {
	resp, err := http.Get("http://" + s.addr + "/api/crew?room=" + url.QueryEscape(id))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	f := &server.CrewFile{}
	return f, json.NewDecoder(resp.Body).Decode(f)
}

// setCrew gives a room the settings and members in a file. Members it doesn't
// name stay: removing someone hands their work on, which a file shouldn't do.
func (s *setup) setCrew(name, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f server.CrewFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s isn't a crew file: %w", path, err)
	}
	if len(f.Settings) > 0 {
		x := &pb.RoomSettings{}
		if err := protojson.Unmarshal(f.Settings, x); err != nil {
			return fmt.Errorf("settings: %w", err)
		}
		if err := s.send(name, &pb.Command{Action: &pb.Command_UpdateRoomSettings{UpdateRoomSettings: &pb.UpdateRoomSettings{Settings: x}}}); err != nil {
			return fmt.Errorf("settings: %w", err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(f.Members)) {
		x := &pb.MemberConfig{}
		if err := protojson.Unmarshal(f.Members[id], x); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		if err := s.send(name, &pb.Command{Action: &pb.Command_UpsertMember{UpsertMember: &pb.UpsertMember{MemberId: id, Config: x}}}); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	s.say("Set. Anyone the file doesn't name is still there.")
	return nil
}

// change is the command that does one thing to a Queue. An item is named by its
// place in it.
func change(q room.Queue, what string, args []string) (*pb.Command, error) {
	if what == "add" && len(args) == 1 {
		return &pb.Command{Action: &pb.Command_QueueAdd{QueueAdd: &pb.QueueAdd{Text: args[0]}}}, nil
	}
	want := map[string]int{"after": 2, "edit": 2, "move": 2, "urgent": 1, "cancel": 1}[what]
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
	case "after":
		if args[1] == "none" {
			args[1] = ""
		}
		return &pb.Command{Action: &pb.Command_QueueHold{QueueHold: &pb.QueueHold{ItemId: id, RoomId: args[1]}}}, nil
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
