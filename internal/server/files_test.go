package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestFilesGoWithAMessage(t *testing.T) {
	s, _ := start(t)
	if r := s.command(t.Context(), &pb.Command{Action: &pb.Command_CreateRoom{CreateRoom: &pb.CreateRoom{Name: "Shed"}}}); !r.Ok {
		t.Fatal(r.Message)
	}
	do := func(method, path string, body []byte, origin string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, "http://127.0.0.1:7477"+path, bytes.NewReader(body))
		if origin != "" {
			q.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, q)
		return w
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...)
	add := func(name string, data []byte) (f struct{ ID, Name, Type string }) {
		t.Helper()
		w := do("POST", "/api/files?room=shed&name="+name, data, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %s", name, w.Body)
		}
		json.Unmarshal(w.Body.Bytes(), &f)
		return f
	}
	shot, page := add("..%2Fshot.png", png), add("x.html", []byte("<html><script>alert(1)</script></html>"))
	if shot.Name != "shot.png" || shot.Type != "image/png" {
		t.Errorf("%+v", shot)
	}
	if do("POST", "/api/files?room=shed&name=a", nil, "").Code == 200 || do("POST", "/api/files?room=shed&name=big.png", append(png, make([]byte, pictureMost)...), "").Code == 200 ||
		do("POST", "/api/files?room=shed&name=a", png, "https://evil.example").Code == 200 {
		t.Error("it took an empty file, too big a picture, or one from another site")
	}
	w := do("GET", "/api/files/"+page.ID+"?room=shed", nil, "")
	if h := w.Header(); !strings.HasPrefix(h.Get("Content-Type"), "text/plain") || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a page could run: %v", h)
	}
	send := func(ids ...string) *pb.CommandResult {
		return s.command(t.Context(), &pb.Command{RoomId: "shed", Action: &pb.Command_SendMessage{SendMessage: &pb.SendMessage{Attachments: ids}}})
	}
	if r := send(shot.ID, page.ID, shot.ID); !r.Ok {
		t.Fatal(r.Message)
	}
	if send().Ok || send("nowhere").Ok {
		t.Error("an empty message, or one with a file that isn't there, was sent")
	}
	r, _ := s.Room("shed")
	evs, _ := r.Since(t.Context(), 0, -1)
	if got := evs[len(evs)-1].GetMessagePosted().GetAttachments(); len(got) != 2 || got[0].Name != "shot.png" || got[0].Size != int64(len(png)) {
		t.Errorf("%v", got)
	}
}
