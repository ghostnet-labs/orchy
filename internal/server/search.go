package server

import (
	"context"
	"encoding/json"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/ghostnet-labs/orchy/internal/room"
)

// search looks through what was said in every room, archived ones included,
// newest first.
func (s *Server) search(ctx context.Context, q string) ([]room.Found, error) {
	out := []room.Found{}
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		r, err := s.Room(id)
		if err != nil {
			continue // one bad file shouldn't hide the rest
		}
		found, err := r.Search(ctx, q, 20)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		sum, err := r.Summarize(ctx)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			f.Name = sum.Name
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b room.Found) int { return b.At.Compare(a.At) })
	return out[:min(len(out), 30)], nil
}

// CrewFile is a room's settings and crew as a file, to keep or to copy into
// another room. Both are the schema's messages as JSON.
type CrewFile struct {
	Settings json.RawMessage            `json:"settings"`
	Members  map[string]json.RawMessage `json:"members"`
}

func (s *Server) crewFile(ctx context.Context, id string) (*CrewFile, error) {
	if _, err := s.Room(id); err != nil {
		return nil, err
	}
	settings, crew, err := s.template(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &CrewFile{Members: map[string]json.RawMessage{}}
	if out.Settings, err = protojson.Marshal(settings); err != nil {
		return nil, err
	}
	for _, ev := range crew {
		x := ev.GetMemberJoined()
		if out.Members[x.MemberId], err = protojson.Marshal(x.Config); err != nil {
			return nil, err
		}
	}
	return out, nil
}
