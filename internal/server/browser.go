package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Browser is a room's browser, as the live view uses it.
type Browser interface {
	Watch() (pictures <-chan *pb.Screen, stop func())
	Start(ctx context.Context) error
	Input(ctx context.Context, in json.RawMessage) error
}

// serveBrowser is the live view: pictures one way, and the person's mouse and
// keys the other while they have the browser. What they type goes straight
// through; it is in no log and no room's record. The phone only watches, since
// a click could place an order, which there takes Face ID.
func (s *Server) serveBrowser(w http.ResponseWriter, r *http.Request) {
	var b Browser
	held := func() bool { return false }
	if s.Browser != nil {
		b, held = s.Browser(r.URL.Query().Get("room"))
	}
	if b == nil {
		http.Error(w, "this room has no browser", http.StatusNotFound)
		return
	}
	away := isPhone(r.Context())
	var from []string
	if p, err := s.phone(); err == nil && away {
		from = []string{p.Host}
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: from})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	pictures, stop := b.Watch()
	defer stop()
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-pictures:
				wctx, done := context.WithTimeout(ctx, 10*time.Second)
				err := ws.Write(wctx, websocket.MessageBinary, p.Jpeg)
				done()
				if err != nil {
					return
				}
			}
		}
	}()
	say := func(v any) {
		data, _ := json.Marshal(v)
		ws.Write(ctx, websocket.MessageText, data)
	}
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		switch {
		case away:
			say(map[string]string{"error": "the browser can only be used on the Mac orchy runs on"})
			continue
		case !held():
			say(map[string]string{"error": "take the browser over first"})
			continue
		}
		var in struct{ Start bool }
		if json.Unmarshal(data, &in) != nil {
			continue
		}
		if in.Start {
			err = b.Start(ctx)
		} else {
			err = b.Input(ctx, data)
		}
		if err != nil {
			say(map[string]string{"error": err.Error()})
		} else if in.Start {
			say(map[string]bool{"ready": true})
		}
	}
}
