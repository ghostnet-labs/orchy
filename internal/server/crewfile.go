package server

import (
	"context"
	"encoding/json"

	"google.golang.org/protobuf/encoding/protojson"
)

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
