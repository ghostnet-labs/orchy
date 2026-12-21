package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestANewRoomStartsOnTheModelsChosen(t *testing.T) {
	s, _ := start(t)
	starts := func(query string) (out []struct{ ID, Model string }) {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:7477/api/startcrew?"+query, nil))
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if got := starts("sites"); len(got) != 2 || got[0].ID != "morgan" || got[1].ID != "wren" {
		t.Errorf("without a repository: %v", got)
	}
	if got := starts("repo"); len(got) != 3 || got[1].ID != "kai" {
		t.Errorf("with one: %v", got)
	}
	create := func(name, like string, crew ...*pb.MemberRunsOn) *pb.CommandResult {
		return s.command(t.Context(), &pb.Command{Action: &pb.Command_CreateRoom{CreateRoom: &pb.CreateRoom{Name: name, TemplateId: like, Crew: crew}}})
	}
	if r := create("one", "", &pb.MemberRunsOn{MemberId: "morgan", Model: "claude-fable-5-2", Effort: pb.Effort_EFFORT_MAX}); !r.Ok {
		t.Fatal(r.Message)
	}
	if got := starts("like=one"); len(got) != 1 || got[0].Model != "claude-fable-5-2" {
		t.Errorf("another like it: %v", got)
	}
	for want, x := range map[string]*pb.MemberRunsOn{
		"no kai":      {MemberId: "kai", Model: "claude-opus-5-6"},
		"high effort": {MemberId: "morgan", Model: "claude-sonnet-5-6", Effort: pb.Effort_EFFORT_LOW},
		"no price":    {MemberId: "morgan", Model: "claude-opus-99"},
	} {
		if r := create("two", "", x); r.Ok || !strings.Contains(r.Message, want) {
			t.Errorf("%v: %v", x, r)
		}
	}
	if ids, _ := s.RoomIDs(); len(ids) != 2 { // and the test's own
		t.Errorf("a refused room was made: %v", ids)
	}
}
