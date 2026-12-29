package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

func start(t *testing.T) (*Server, string) {
	t.Helper()
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRoom("demo"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); s.Close() })
	return s, ts.URL
}

func TestUnknownRoomsAreNotCreatedBySubscribing(t *testing.T) {
	s, url := start(t)
	c := dial(t, url)
	c.send(&pb.ClientFrame{RequestId: "x", Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: "nope"}}})
	if e := c.next().GetError(); e == nil || !strings.Contains(e.Message, "no room") {
		t.Fatalf("got %v", e)
	}
	if ids, _ := s.RoomIDs(); len(ids) != 1 {
		t.Fatalf("rooms on disk: %v", ids)
	}
}

type client struct {
	t  *testing.T
	ws *websocket.Conn
}

func dial(t *testing.T, url string) *client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return &client{t, ws}
}

func (c *client) send(f *pb.ClientFrame) {
	c.t.Helper()
	data, _ := proto.Marshal(f)
	if err := c.ws.Write(context.Background(), websocket.MessageBinary, data); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next() *pb.ServerFrame {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	f := &pb.ServerFrame{}
	if err := proto.Unmarshal(data, f); err != nil {
		c.t.Fatal(err)
	}
	return f
}

func say(text string) *pb.ClientFrame {
	return &pb.ClientFrame{RequestId: "r-" + text, Frame: &pb.ClientFrame_Command{Command: &pb.Command{RoomId: "demo",
		Action: &pb.Command_SendMessage{SendMessage: &pb.SendMessage{Text: text}}}}}
}

func TestSubscribeReplaysThenStreamsCommands(t *testing.T) {
	_, url := start(t)
	a := dial(t, url)
	a.send(say("first, @Kai"))
	if r := a.next().GetResult(); !r.GetOk() || r.RequestId != "r-first, @Kai" || r.EventSeq != 1 {
		t.Fatalf("result: %v", r)
	}

	b := dial(t, url)
	b.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: "demo"}}})
	ev := b.next().GetEvent()
	if ev.GetSeq() != 1 || ev.ActorId != Person || ev.GetMessagePosted().GetMentions()[0] != "kai" {
		t.Fatalf("replayed: %v", ev)
	}
	if f := b.next(); f.GetCaughtUp().GetRoomId() != "demo" {
		t.Fatalf("it wasn't told that this is all of the past: %v", f)
	}
	a.send(say("second"))
	if ev := b.next().GetEvent(); ev.GetSeq() != 2 || ev.GetMessagePosted().GetText() != "second" {
		t.Fatalf("live: %v", ev)
	}
}

func TestAReplyGoesInTheThreadOfWhatItAnswers(t *testing.T) {
	_, url := start(t)
	c := dial(t, url)
	c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: "demo"}}})
	c.next() // that the past is over
	post := func(text, to string) (ev *pb.Event, failed string) {
		f := say(text)
		f.GetCommand().GetSendMessage().ReplyTo = to
		c.send(f)
		for range 2 {
			switch f := c.next(); {
			case f.GetEvent() != nil:
				ev = f.GetEvent()
			case !f.GetResult().GetOk():
				return nil, f.GetResult().GetMessage()
			}
		}
		return ev, ""
	}
	first, _ := post("first", "")
	second, _ := post("second", first.Id)
	third, _ := post("third", second.Id)
	if first.ThreadId != "" || second.ThreadId != first.Id || third.ThreadId != first.Id || third.GetMessagePosted().ReplyTo != second.Id {
		t.Errorf("threads %q, %q and %q under %q", first.ThreadId, second.ThreadId, third.ThreadId, first.Id)
	}
	if _, failed := post("lost", "nothing"); failed == "" {
		t.Error("answered a message that isn't there")
	}
}

// A page that comes back to a room, or reconnects, asks only for what is new.
func TestARunStartedBeforeWhatIsAskedForSendsItsOutput(t *testing.T) {
	s, url := start(t)
	r, err := s.Room("demo")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	started := func() *pb.Event {
		return &pb.Event{Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{MemberId: "kai"}}}
	}
	finished := func() *pb.Event { return &pb.Event{Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{}}} }
	add := func(run string, ev *pb.Event) int64 {
		t.Helper()
		ev.ActorId, ev.RunId = "kai", run
		if ev, err = r.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
		return ev.Seq
	}
	printed := func(run, text string) {
		t.Helper()
		if err := r.AppendOutput(ctx, run, pb.OutputStream_OUTPUT_STREAM_STDOUT, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, run := range []string{"over", "stopped", "going", "ends"} {
		add(run, started())
		printed(run, run+" before\n")
	}
	add("over", finished())
	seen := add("stopped", &pb.Event{Body: &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{}}})
	printed("going", "going meanwhile\n")
	add("ends", finished())
	add("new", started())
	printed("new", "new\n")

	for after, want := range map[int64]string{
		seen:     "caught up, going before, going meanwhile, new",
		seen + 2: "caught up, going before, going meanwhile, new", // nothing is new
		0:        "caught up, going before, going meanwhile, new",
	} {
		c := dial(t, url)
		c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: "demo", AfterSeq: after, IncludeLiveOutput: true}}})
		var got []string
		for len(got) < 4 {
			switch f := c.next().Frame.(type) {
			case *pb.ServerFrame_Event:
				if f.Event.Seq <= after {
					t.Errorf("after %d: event %d came again", after, f.Event.Seq)
				}
			case *pb.ServerFrame_CaughtUp:
				got = append(got, "caught up")
			case *pb.ServerFrame_Output:
				got = append(got, strings.TrimSpace(string(f.Output.Data)))
			}
		}
		if got := strings.Join(got, ", "); got != want {
			t.Errorf("after %d: got %s, want %s", after, got, want)
		}
	}
}

// A page that leaves a room while it loads and comes back has to know which
// frames answer the second visit.
func TestASubscriptionWithARequestIDSaysWhereItStarts(t *testing.T) {
	s, url := start(t)
	if _, err := s.CreateRoom("other"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Room("demo")
	if err != nil {
		t.Fatal(err)
	}
	const events = 2000 // of 8 KB: more than the connection holds, so the first replay is cut off halfway
	for range events {
		if _, err := r.Append(context.Background(), &pb.Event{ActorId: "kai", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{Text: strings.Repeat("long ", 1600)}}}); err != nil {
			t.Fatal(err)
		}
	}
	subscribe := func(c *client, id, room string) {
		c.send(&pb.ClientFrame{RequestId: id, Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: room, IncludeLiveOutput: true}}})
	}
	leave := func(c *client, room string) {
		c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Unsubscribe{Unsubscribe: &pb.Unsubscribe{RoomId: room}}})
	}

	c := dial(t, url)
	subscribe(c, "first", "demo")
	if f := c.next(); f.GetResult().GetRequestId() != "first" || !f.GetResult().GetOk() {
		t.Fatalf("before its events came %v", f)
	}
	for seq := int64(1); seq <= 3; seq++ {
		if ev := c.next().GetEvent(); ev.GetSeq() != seq {
			t.Fatalf("got %v, want event %d", ev, seq)
		}
	}
	leave(c, "demo")
	subscribe(c, "between", "other")
	leave(c, "other")
	subscribe(c, "second", "demo")
	left := 0
	for c.next().GetResult().GetRequestId() != "second" {
		left++
	}
	if left >= events {
		t.Fatalf("%d frames came before it: the first replay wasn't cut off", left)
	}
	for seq := int64(1); seq <= events; seq++ {
		if f := c.next(); f.GetEvent().GetSeq() != seq {
			t.Fatalf("after the answer came %.200s, want event %d", f, seq)
		}
	}
	if f := c.next(); f.GetCaughtUp() == nil {
		t.Fatalf("after the past came %.200s", f)
	}

	without := dial(t, url)
	subscribe(without, "", "demo")
	if f := without.next(); f.GetEvent().GetSeq() != 1 {
		t.Fatalf("without a request id came %.200s", f)
	}
}

// counted counts what a client reads from its connection.
type counted struct {
	net.Conn
	n *atomic.Int64
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func TestAReplayIsCompressedForAClientThatOffersIt(t *testing.T) {
	s, url := start(t)
	r, err := s.Room("demo")
	if err != nil {
		t.Fatal(err)
	}
	const events = 500
	text := func(i int) string {
		return fmt.Sprintf("Step %d is done and its tests pass. Next I read the code that calls it, and then I write down what is left for whoever looks at this after me.", i)
	}
	for i := range events {
		if _, err := r.Append(context.Background(), &pb.Event{ActorId: "kai", ThreadId: "t1", Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
			MessageId: fmt.Sprint("m", i), Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: text(i)}}}); err != nil {
			t.Fatal(err)
		}
	}
	// replay reads the whole room, and says what was agreed on and what it took.
	replay := func(mode websocket.CompressionMode) (agreed string, size int64) {
		var n atomic.Int64
		web := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			return counted{c, &n}, err
		}}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http")+"/ws", &websocket.DialOptions{HTTPClient: web, CompressionMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		c := &client{t, ws}
		c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Subscribe{Subscribe: &pb.Subscribe{RoomId: "demo"}}})
		for i := range events {
			ev := c.next().GetEvent()
			if ev.GetSeq() != int64(i+1) || ev.GetMessagePosted().GetText() != text(i) {
				t.Fatalf("event %d: %v", i+1, ev)
			}
		}
		if f := c.next(); f.GetCaughtUp() == nil {
			t.Fatalf("after the past: %v", f)
		}
		return resp.Header.Get("Sec-WebSocket-Extensions"), n.Load()
	}
	// The terminal app and the orchy command offer nothing.
	agreed, plain := replay(websocket.CompressionDisabled)
	if agreed != "" {
		t.Fatalf("a client that offered nothing was answered %q", agreed)
	}
	agreed, small := replay(websocket.CompressionContextTakeover)
	if agreed != "permessage-deflate" {
		t.Fatalf("agreed on %q", agreed)
	}
	t.Logf("%d events: %d bytes plain, %d compressed", events, plain, small)
	if small > plain/2 {
		t.Fatalf("compressed took %d bytes, plain %d", small, plain)
	}
}

func TestTheRosterTakesOnlyModelsItCanPrice(t *testing.T) {
	_, url := start(t)
	c := dial(t, url)
	effort := pb.Effort_EFFORT_HIGH
	upsert := func(model string) *pb.CommandResult {
		c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Command{Command: &pb.Command{RoomId: "demo",
			Action: &pb.Command_UpsertMember{UpsertMember: &pb.UpsertMember{MemberId: "kai",
				Config: &pb.MemberConfig{Name: "Kai", Role: pb.Role_ROLE_ENGINEER, Model: model, Effort: effort}}}}}})
		return c.next().GetResult()
	}
	if r := upsert("claude-opus-99"); r.GetOk() || !strings.Contains(r.Message, "no price") {
		t.Fatalf("an unknown model: %v", r)
	}
	if r := upsert("claude-opus-5-5"); !r.GetOk() {
		t.Fatalf("opus: %v", r)
	}
	if r := upsert("claude-opus-5-5"); !r.GetOk() || r.EventSeq != 2 {
		t.Fatalf("update: %v", r)
	}
	effort = pb.Effort_EFFORT_LOW
	if r := upsert("claude-opus-5-5"); r.GetOk() || !strings.Contains(r.Message, "medium effort or above") {
		t.Fatalf("opus at low effort: %v", r)
	}
	effort = pb.Effort_EFFORT_MEDIUM
	if r := upsert("claude-sonnet-5-6"); r.GetOk() || !strings.Contains(r.Message, "high effort or above") {
		t.Fatalf("sonnet at medium effort: %v", r)
	}
	effort = pb.Effort_EFFORT_HIGH
	if r := upsert("claude-sonnet-5-6"); !r.GetOk() {
		t.Fatalf("sonnet at high effort: %v", r)
	}
}

func TestOnlyLoopbackHostsAreServed(t *testing.T) {
	_, url := start(t)
	req, _ := http.NewRequest("GET", url+"/api/rooms", nil)
	req.Host = "evil.example:80"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestBadRoomIDIsRefused(t *testing.T) {
	s, _ := start(t)
	if _, err := s.Room("../etc"); err == nil {
		t.Fatal("opened a room outside the data folder")
	}
}

func TestUIRoutesFallBackToIndex(t *testing.T) {
	s, err := New(t.TempDir(), fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html>app")},
		"assets/app.js": {Data: []byte("js")},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	// A file an update took away is the page, which no browser may keep.
	for path, want := range map[string]string{"/": "app", "/rooms/demo": "app", "/assets/app.js": "js", "/assets/old.js": "app"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), want) {
			t.Errorf("%s: %q", path, body)
		}
		if keep, kept := path == "/assets/app.js", strings.Contains(resp.Header.Get("Cache-Control"), "immutable"); kept != keep || !resp.Uncompressed {
			t.Errorf("%s: kept %v, compressed %v", path, kept, resp.Uncompressed)
		}
	}
}

func TestSettingsAreCheckedBeforeTheyLand(t *testing.T) {
	_, url := start(t)
	c := dial(t, url)
	set := func(hop int32) *pb.CommandResult {
		c.send(&pb.ClientFrame{Frame: &pb.ClientFrame_Command{Command: &pb.Command{RoomId: "demo",
			Action: &pb.Command_UpdateRoomSettings{UpdateRoomSettings: &pb.UpdateRoomSettings{Settings: &pb.RoomSettings{
				DailyCap: &pb.Money{Micros: 20e6}, HeartbeatMinutes: 15, ActiveGoalLimit: 1, HopLimit: hop, FixAttempts: 3, PeerConsults: 2,
				ConsultTokens: 50_000, TaskBudgetFactor: 1.5, NeedsYouReminderMinutes: 30, SummaryAfterMessages: 30, SummaryAfterTokens: 20_000,
			}}}}}})
		return c.next().GetResult()
	}
	if r := set(0); r.GetOk() || !strings.Contains(r.Message, "Replies going nowhere") {
		t.Fatalf("hop 0: %v", r)
	}
	if r := set(8); !r.GetOk() {
		t.Fatalf("defaults: %v", r)
	}
}

func TestThePersonMakesARoomWithADirector(t *testing.T) {
	s, url := start(t)
	var made []string
	s.OnRoom = func(r *room.Room) { made = append(made, r.ID) }
	c := dial(t, url)
	create := func(name, repo string) *pb.CommandResult {
		c.send(&pb.ClientFrame{RequestId: name, Frame: &pb.ClientFrame_Command{Command: &pb.Command{
			Action: &pb.Command_CreateRoom{CreateRoom: &pb.CreateRoom{Name: name, Repo: &pb.RepoBinding{Url: repo}}}}}})
		return c.next().GetResult()
	}
	if r := create("My App!", ""); !r.Ok || r.Message != "my-app" {
		t.Fatalf("got %v", r)
	}
	for _, bad := range [][2]string{{"my app", ""}, {"!!", ""}, {"Demo two", ""}, {"x", "dev/x"}, {"y", t.TempDir()}} {
		if r := create(bad[0], bad[1]); r.Ok {
			t.Errorf("%q with repo %q was accepted", bad[0], bad[1])
		}
	}
	if len(made) != 1 || made[0] != "my-app" {
		t.Errorf("crews started for %v", made)
	}
	r, err := s.Room("my-app")
	if err != nil {
		t.Fatal(err)
	}
	if kai, _ := r.HasMember(context.Background(), "kai"); kai {
		t.Error("a room without a repository got an Engineer")
	}
	if ok, _ := r.HasMember(context.Background(), "morgan"); !ok {
		t.Error("the room has no Director")
	}
	if sum, _ := r.Summarize(context.Background()); sum.Name != "My App!" {
		t.Errorf("summary %+v", sum)
	}
	evs, _ := r.Since(context.Background(), 0, -1)
	if got := evs[len(evs)-1]; got.ActorId != "morgan" || !strings.HasPrefix(got.GetMessagePosted().GetText(), "I'm Morgan, the Director.") {
		t.Errorf("the Director didn't say hello: %v", got)
	}
}

// The page asks for this when it opens a run that is over: only runs still
// going have their output sent.
func TestWhatARunPrintedCanBeReadAfterItEnds(t *testing.T) {
	s, url := start(t)
	r, err := s.Room("demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AppendOutput(context.Background(), "run1", pb.OutputStream_OUTPUT_STREAM_STDOUT, []byte("ok\n")); err != nil {
		t.Fatal(err)
	}
	for run, want := range map[string]string{"run1": `[{"seq":1,"stream":1,"data":"b2sK"}]`, "run2": "[]"} {
		res, err := http.Get(url + "/api/output?room=demo&run=" + run)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if got := strings.TrimSpace(string(body)); got != want {
			t.Errorf("%s: got %s, want %s", run, got, want)
		}
	}
}
