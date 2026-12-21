package crew

import (
	"context"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
)

func TestPicturesAndFilesReachTheCrew(t *testing.T) {
	read := func(name string) model.Step {
		return model.Step{Reply: &model.Response{Stop: model.ToolUse, ToolCalls: []model.ToolCall{{ID: "c", Name: "read_attachment", Input: []byte(`{"item":"` + name + `"}`)}}}}
	}
	s := play(t, 5, read("notes.txt"), read("SHOT.png"), model.Step{Reply: &model.Response{Stop: model.EndTurn, Text: "The button is cut off."}})
	ctx := context.Background()
	var ids []string
	for _, f := range [][3]string{{"shot.png", "image/png", "picture"}, {"notes.txt", "text/plain", "it is on the left"}} {
		a, err := s.r.AddFile(ctx, f[0], f[1], []byte(f[2]))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.Id)
	}
	files, err := s.r.SendFiles(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	s.add(person, &pb.Event{Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: "what is wrong here?", Attachments: files}}})
	s.until("the answer", 1, said("morgan", "cut off"))

	m := s.fake.Calls()[0].Messages
	if len(m[0].Files) != 1 || string(m[0].Files[0].Data) != "picture" || !strings.Contains(m[0].Text, "what is wrong here? [attached: shot.png, notes.txt]") {
		t.Errorf("shown %v with %q", m[0].Files, m[0].Text)
	}
	if got := m[2].ToolResults[0].Content; got != "it is on the left" {
		t.Errorf("the text file reads %q", got)
	}
	if len(m[4].Files) != 1 {
		t.Error("the picture wasn't shown again")
	}

	c := New(s.r, nil)
	got, about := c.forVM(ctx, fold(s.events()))
	if len(got) != 2 || got[0].Name != "shot.png" || !strings.Contains(about, "~/attachments/notes.txt, sent with: what is wrong here?") {
		t.Errorf("%v %q", got, about)
	}
}
