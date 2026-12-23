package server

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// conn is one client: frames from it are handled in order, and frames to it
// from every subscription go through one writer.
type conn struct {
	s    *Server
	ws   *websocket.Conn
	ctx  context.Context // until the connection ends
	json bool
	away bool   // it is on another of the person's devices
	lock string // of the phone it is on, or ""

	wmu  sync.Mutex
	mu   sync.Mutex
	subs map[string]context.CancelFunc // room id → its forwarding goroutine
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	// websocket.Accept refuses cross-origin pages by default.
	var from []string
	if p, err := s.phone(); err == nil && isPhone(r.Context()) {
		from = []string{p.Host} // whatever Host it was passed on with
	}
	// Events are much alike, so each is compressed knowing the ones before it.
	// Those under 128 bytes go plain, the library's default: Go's compressor
	// forgets what came before when given less, and all would take more. A client
	// that doesn't offer compression gets everything plain.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: from, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	c := &conn{s: s, ws: ws, json: r.URL.Query().Get("json") == "1", away: isPhone(r.Context()), lock: lockOf(r.Context()), subs: map[string]context.CancelFunc{}}
	ctx, cancel := context.WithCancel(r.Context())
	c.ctx = ctx
	defer func() {
		cancel()
		ws.CloseNow()
	}()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		f := &pb.ClientFrame{}
		if typ == websocket.MessageText {
			err = protojson.Unmarshal(data, f)
		} else {
			err = proto.Unmarshal(data, f)
		}
		if err != nil {
			c.send(ctx, errFrame("", "bad_frame", err.Error()))
			continue
		}
		c.handle(ctx, f)
	}
}

// send writes a frame, unless ctx is over by the time it is its turn: nothing of
// a subscription follows once that is cancelled.
func (c *conn) send(ctx context.Context, f *pb.ServerFrame) error {
	var (
		data []byte
		err  error
		typ  = websocket.MessageBinary
	)
	if c.json {
		data, err = protojson.Marshal(f)
		typ = websocket.MessageText
	} else {
		data, err = proto.Marshal(f)
	}
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Not with ctx: one that ends halfway through a write closes the connection.
	return c.ws.Write(c.ctx, typ, data)
}

func errFrame(reqID, code, msg string) *pb.ServerFrame {
	return &pb.ServerFrame{Frame: &pb.ServerFrame_Error{Error: &pb.Error{RequestId: reqID, Code: code, Message: msg}}}
}

func (c *conn) handle(ctx context.Context, f *pb.ClientFrame) {
	switch x := f.Frame.(type) {
	case *pb.ClientFrame_Subscribe:
		if err := c.subscribe(ctx, f.RequestId, x.Subscribe); err != nil {
			c.send(ctx, errFrame(f.RequestId, "subscribe", err.Error()))
		}
	case *pb.ClientFrame_Unsubscribe:
		c.mu.Lock()
		if stop, ok := c.subs[x.Unsubscribe.RoomId]; ok {
			stop()
			delete(c.subs, x.Unsubscribe.RoomId)
		}
		c.mu.Unlock()
	case *pb.ClientFrame_Command:
		var res *pb.CommandResult
		if why := fromAway(x.Command, c.lock); c.away && why != "" {
			res = &pb.CommandResult{Message: why}
		} else {
			res = c.s.command(ctx, x.Command)
		}
		res.RequestId = f.RequestId
		c.send(ctx, &pb.ServerFrame{Frame: &pb.ServerFrame_Result{Result: res}})
	default:
		c.send(ctx, errFrame(f.RequestId, "unsupported", "this frame isn't handled yet"))
	}
}

// subscribe replays the room after the client's last seq, then forwards it live.
// A subscriber that falls behind is dropped by the room; the client then gets an
// error frame and subscribes again from the last seq it saw. A subscription with
// a request id is answered first: what follows of the room is this one's, and
// what came before may be left from an earlier one.
func (c *conn) subscribe(ctx context.Context, reqID string, sub *pb.Subscribe) error {
	r, err := c.s.Room(sub.RoomId)
	if err != nil {
		return err
	}
	// Asked before the past is read, which has whatever starts or ends meanwhile.
	var going []string
	if sub.IncludeLiveOutput {
		if going, err = r.Going(ctx); err != nil {
			return err
		}
	}
	past, live, err := r.Subscribe(ctx, sub.AfterSeq, sub.IncludeLiveOutput)
	if err != nil {
		return err
	}
	sctx, stop := context.WithCancel(ctx)
	c.mu.Lock()
	if old, ok := c.subs[sub.RoomId]; ok {
		old()
	}
	c.subs[sub.RoomId] = stop
	c.mu.Unlock()
	if reqID != "" {
		c.send(ctx, &pb.ServerFrame{Frame: &pb.ServerFrame_Result{Result: &pb.CommandResult{RequestId: reqID, Ok: true}}})
	}

	go func() {
		defer r.Unsubscribe(live)
		for _, ev := range past {
			if c.send(sctx, &pb.ServerFrame{Frame: &pb.ServerFrame_Event{Event: ev}}) != nil {
				return
			}
		}
		if c.send(sctx, &pb.ServerFrame{Frame: &pb.ServerFrame_CaughtUp{CaughtUp: &pb.CaughtUp{RoomId: sub.RoomId}}}) != nil {
			return
		}
		if sub.IncludeLiveOutput {
			c.sendRecentOutput(sctx, r, going, past)
		}
		for {
			select {
			case <-sctx.Done():
				return
			case f, ok := <-live.C:
				if !ok {
					c.send(sctx, errFrame("", "behind", "fell too far behind; subscribe again from the last seq"))
					return
				}
				if c.send(sctx, f) != nil {
					return
				}
			}
		}
	}()
	return nil
}

// sendRecentOutput sends the tail of each run still going, so a client that
// joins mid-run sees its recent output. Those are the runs that were going, some
// perhaps from before the past it asked for, as that past leaves them.
func (c *conn) sendRecentOutput(ctx context.Context, r *room.Room, going []string, past []*pb.Event) {
	running, order := map[string]bool{}, going
	for _, id := range going {
		running[id] = true
	}
	for _, ev := range past {
		switch ev.Body.(type) {
		case *pb.Event_RunStarted:
			if !running[ev.RunId] {
				order = append(order, ev.RunId)
			}
			running[ev.RunId] = true
		case *pb.Event_RunFinished, *pb.Event_RunInterrupted:
			running[ev.RunId] = false
		}
	}
	for _, id := range order {
		if !running[id] {
			continue
		}
		chunks, err := r.Output(ctx, id, 200)
		if err != nil && !errors.Is(err, context.Canceled) {
			return
		}
		for _, ch := range chunks {
			if c.send(ctx, &pb.ServerFrame{Frame: &pb.ServerFrame_Output{Output: ch}}) != nil {
				return
			}
		}
	}
}
