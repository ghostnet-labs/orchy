// Package hands is where a room's agents do work that touches code: one VM
// for the room, the runner inside it, and the few services orchyd offers it
// (PLAN: Isolation). An agent's identity, messages and budget stay in
// internal/crew; only its hands are in here.
package hands

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/oklog/ulid/v2"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/vm"
)

//go:embed runner.mjs
var runnerJS []byte

// Office is what the crew answers for a coding run: whether it may spend, and
// its room tools. Every request from a VM goes through it.
type Office interface {
	// Saw gets each model request a run made, as it was passed on.
	Saw(run string, body []byte)
	Allow(ctx context.Context, run string) error // blocks while paused; an error ends the call
	Spent(run string, u model.Usage, micros int64)
	Tools(run string) []model.Tool
	Use(ctx context.Context, run string, call model.ToolCall) (string, error)
}

// Machine is where the runner lives: a VM, or a process in tests.
type Machine interface {
	Listen(port uint16) (net.Listener, error)
	ListenPacket(port uint16) (net.PacketConn, error)
	Gone() <-chan struct{}
	Stop()
}

// Config describes a room's hands.
type Config struct {
	Dir    string // where the room's repository copy and logs are kept
	Worker string // who uses this one, where a room has several
	From   string // the person's clone, or a URL
	Base   string // the base branch
	Key    func() (string, error)
	// PerTask starts each task on a machine without the last one's processes;
	// otherwise the room has one that runs on.
	PerTask  bool
	Start    func(ctx context.Context, task string, logs io.Writer) (Machine, error)
	Reset    func(ctx context.Context) error
	Discard  func(ctx context.Context, tasks ...string) error // deletes what these tasks' helpers worked on
	Room     func() bool                                      // whether another machine may start now; nil if always
	Upstream string                                           // the model API; "" for Anthropic's
	GitHub   string                                           // "" for https://github.com
	// Registries are the package registries the VM may reach, by host name.
	Registries func() []string
	Dial       func(ctx context.Context, network, address string) (net.Conn, error) // nil for the real network
	Network    http.RoundTripper                                                    // nil for the real one
	// Setup is the room's own commands for its VM image, run after what the
	// repository's lock files name is installed.
	Setup func() []string
	// Say tells the room something, if set.
	Say func(text string)
	// Sites are the websites a room's browser may open, by host name.
	Sites   func() []string
	room    string // where each has an image of its own
	browser bool   // it is a browser's machine, not one for code
}

// Golden is the image each kind of room's VM is cloned from.
var Golden = map[pb.Isolation]string{
	pb.Isolation_ISOLATION_UNSPECIFIED: "orchy-linux",
	pb.Isolation_ISOLATION_LINUX_VM:    "orchy-linux",
	pb.Isolation_ISOLATION_MACOS_VM:    "orchy-macos-golden",
}

// macs are the macOS VMs that may run at once: Apple allows two on a Mac.
var macs = make(chan struct{}, 2)

// linuxes are the Linux VMs that may run at once. Each takes 4 GB.
var linuxes = make(chan struct{}, 5)

// held are the VMs this orchyd runs, by name. Whoever starts one another
// worker of the room still holds takes it over.
var (
	heldMu sync.Mutex
	held   = map[string]*vm.VM{}
)

// clearing is held while tasks' VMs are deleted, so that none is started again
// halfway through.
var clearing sync.Mutex

func vmName(room string) string { return "orchy-room-" + room }

// webName is the VM of a room's browser, apart from the others so that a new
// goal's clean machine doesn't take the person's sign-ins with it.
func webName(room string) string { return "orchy-web-" + room }

// DeleteVM deletes a room's VMs, if it has any.
func DeleteVM(ctx context.Context, room string) error {
	return errors.Join(deleteVMs(ctx, vmName(room)), deleteVMs(ctx, webName(room)), deleteVMs(ctx, imageName(room)))
}

func deleteVMs(ctx context.Context, base string) error {
	all, _, err := vm.Named(ctx, base)
	for _, name := range all {
		err = errors.Join(err, vm.Reset(ctx, name))
	}
	return err
}

// InVM fills in how a room's VMs are started and reset. In a Linux room each
// Engineer has one for the whole goal, and so has whoever checks their work, so
// what is installed for one task is there for the next. A helper works beside
// its Engineer, so it gets one for its task. macOS allows too few at once, so a
// macOS room has one for everybody.
// waiting, if set, is called when it has to wait for another room's to stop.
func InVM(c Config, room string, kind pb.Isolation, waiting func()) Config {
	c.PerTask = kind != pb.Isolation_ISOLATION_MACOS_VM
	c.room = room
	return inVM(c, vmName(room), kind, waiting)
}

// InBrowserVM does the same for a room's browser, which keeps one Linux VM.
func InBrowserVM(c Config, room string, waiting func()) Config {
	return inVM(c, webName(room), pb.Isolation_ISOLATION_LINUX_VM, waiting)
}

func inVM(c Config, base string, kind pb.Isolation, waiting func()) Config {
	slots := linuxes
	if kind == pb.Isolation_ISOLATION_MACOS_VM {
		slots = macs
	}
	c.Room = func() bool { return len(slots) < cap(slots) }
	c.Start = func(ctx context.Context, task string, logs io.Writer) (Machine, error) {
		all, left, err := vm.Named(ctx, base)
		if err != nil {
			return nil, err
		}
		name := base
		if c.PerTask && task != "" {
			name += "." + c.Worker
			// A helper's id is its lead's with a number. What one began and its
			// lead takes up again goes on where it was.
			if own := base + "." + strings.ToLower(task); strings.Contains(c.Worker, ".") || slices.Contains(all, own) {
				name = own
			}
		}
		clearing.Lock()
		heldMu.Lock()
		mine := held[name]
		heldMu.Unlock()
		clearing.Unlock()
		if mine != nil {
			mine.Stop()
		}
		for _, other := range left {
			heldMu.Lock()
			known := held[other] != nil
			heldMu.Unlock()
			if !known && other != name { // Start sees to its own
				vm.Halt(ctx, other)
			}
		}
		golden := Golden[kind]
		if c.PerTask && !slices.Contains(all, name) {
			golden = c.image(ctx, slots, waiting)
		}
		return boot(ctx, name, golden, logs, slots, waiting)
	}
	c.Reset = func(ctx context.Context) error { return deleteVMs(ctx, base) }
	c.Discard = func(ctx context.Context, tasks ...string) error {
		if !c.PerTask {
			return nil
		}
		clearing.Lock()
		defer clearing.Unlock()
		all, _, err := vm.Named(ctx, base)
		for _, task := range tasks {
			name := base + "." + strings.ToLower(task)
			if !slices.Contains(all, name) {
				continue
			}
			heldMu.Lock()
			v := held[name]
			heldMu.Unlock()
			if v != nil {
				v.Stop()
			}
			err = errors.Join(err, vm.Reset(ctx, name))
		}
		return err
	}
	return c
}

// boot starts a VM once this Mac has room for one more, cloning it from golden if
// there is none by that name.
func boot(ctx context.Context, name, golden string, logs io.Writer, slots chan struct{}, waiting func()) (Machine, error) {
	select {
	case slots <- struct{}{}:
	default:
		if waiting != nil {
			waiting()
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	give := func() { <-slots }
	v, err := vm.Start(ctx, name, golden, logs)
	if err != nil {
		give()
		return nil, err
	}
	heldMu.Lock()
	held[name] = v
	heldMu.Unlock()
	go func() {
		<-v.Gone()
		give()
		heldMu.Lock()
		if held[name] == v {
			delete(held, name)
		}
		heldMu.Unlock()
	}()
	return v, nil
}

// Hands works for one room. One coding run uses it at a time; commands can
// run beside it.
type Hands struct {
	cfg    Config
	repo   repo
	office Office

	boot     sync.Mutex // one start or stop at a time
	checking sync.Mutex

	mu      sync.Mutex
	machine Machine
	conn    *websocket.Conn
	ready   chan struct{} // closed once the runner has connected
	files   []File        // of the job about to start
	run     string        // the coding run under way
	model   string        // and its model
	events  chan Event
	ended   chan Event // the run's end, apart so that it always fits
	here    bool       // the run's model is asked from this Mac
	steers  []string   // what was said to that run since its last step
	execs   map[string]*command
	used    time.Time
	task    string // whose machine it is, where each has its own

	// A browser's: what it was asked, who is watching, and what they saw last.
	browsing map[string]chan *pb.Browsed
	watchers map[chan *pb.Screen]bool
	screen   *pb.Screen
}

func New(c Config, office Office) *Hands {
	if c.Upstream == "" {
		c.Upstream = "https://api.anthropic.com"
	}
	if c.GitHub == "" {
		c.GitHub = "https://github.com"
	}
	return &Hands{cfg: c, office: office, execs: map[string]*command{},
		repo: repo{dir: filepath.Join(c.Dir, "repo.git"), from: c.From, base: c.Base}}
}

// Repo is where finished branches are kept, for the person to fetch from.
func (h *Hands) Repo() string { return h.repo.dir }

// Event is something the harness did.
type Event struct {
	Type    string `json:"-"` // ready, text, tool, tool_done, compacted, end
	Session string
	Tools   string // the room tools' connection, with ready
	ID      string
	Name    string
	About   string
	Text    string
	Output  string
	At, MS  int64
	Before  int64 // tokens of context, when it was summed up, and after
	After   int64
	Failed  bool
	OK      bool
	Stopped bool
}

// ---- The machine ----

// up makes sure the machine is running and its runner is connected.
func (h *Hands) up(ctx context.Context) error {
	h.boot.Lock()
	defer h.boot.Unlock()
	h.mu.Lock()
	h.used = time.Now()
	m, ready := h.machine, h.ready
	h.mu.Unlock()
	if m == nil {
		if err := os.MkdirAll(h.cfg.Dir, 0o700); err != nil {
			return err
		}
		logs, err := os.Create(filepath.Join(h.cfg.Dir, "vm"+h.cfg.Worker+".log"))
		if err != nil {
			return err
		}
		if m, err = h.cfg.Start(ctx, h.task, logs); err != nil {
			logs.Close()
			return err
		}
		l, err := m.Listen(80)
		if err != nil {
			m.Stop()
			return err
		}
		names, err := m.ListenPacket(53)
		if err != nil {
			m.Stop()
			return err
		}
		go serveDNS(names)
		ready = make(chan struct{})
		h.mu.Lock()
		h.machine, h.ready = m, ready
		h.mu.Unlock()
		gateway := h.gateway()
		if h.cfg.browser {
			gateway = h.browserGateway()
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect { // a mux has no path to send it by
				h.connect(w, r)
				return
			}
			gateway.ServeHTTP(w, r)
		})}
		go srv.Serve(l)
		go func() {
			<-m.Gone()
			srv.Close()
			names.Close()
			logs.Close()
			h.mu.Lock()
			if h.machine == m {
				h.machine = nil
			}
			h.mu.Unlock()
		}()
	}
	select {
	case <-ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-m.Gone():
		return errors.New("the VM stopped while starting")
	case <-time.After(3 * time.Minute):
		go h.Stop() // it may be wedged; the next try starts it again
		return errors.New("the VM started, but its runner never connected")
	}
}

// Stop shuts the machine down, keeping its disk.
func (h *Hands) Stop() {
	h.mu.Lock()
	up := h.machine != nil && h.conn != nil
	h.mu.Unlock()
	if up { // a VM that doesn't shut down in time is switched off, with what it hadn't written yet
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if h.cfg.browser { // it writes its sign-ins down as it closes
			(&Browser{h}).send(ctx, "close", struct{}{}, nil)
		} else {
			h.exec(ctx, "", "sync", 8*time.Second)
		}
		cancel()
	}
	h.boot.Lock()
	defer h.boot.Unlock()
	h.mu.Lock()
	m := h.machine
	h.machine = nil
	h.mu.Unlock()
	if m != nil {
		m.Stop()
	}
}

// forTask makes the machine the next thing runs on the task's own.
func (h *Hands) forTask(task string) {
	h.mu.Lock()
	other := h.cfg.PerTask && h.task != task
	h.mu.Unlock()
	if other {
		h.Stop()
		h.mu.Lock()
		h.task = task
		h.mu.Unlock()
	}
}

// Warm starts a task's machine before it is needed, or the one checks run on
// with task "", unless it would have to wait for another to stop.
func (h *Hands) Warm(ctx context.Context, task string) error {
	h.mu.Lock()
	up, using := h.machine != nil, h.run != ""
	h.mu.Unlock()
	if using || (!up && h.cfg.Room != nil && !h.cfg.Room()) {
		return nil
	}
	h.forTask(task)
	return h.up(ctx)
}

// StopIdle shuts the machine down if nothing has used it for d, giving its
// memory back.
func (h *Hands) StopIdle(d time.Duration) {
	h.mu.Lock()
	idle := h.machine != nil && h.run == "" && len(h.execs) == 0 && time.Since(h.used) > d
	h.mu.Unlock()
	if idle {
		h.Stop()
	}
}

// Reset throws the machine away, so the next goal starts on a clean one.
func (h *Hands) Reset(ctx context.Context) error {
	h.Stop()
	return h.cfg.Reset(ctx)
}

// Discard throws away the machines that helpers had for finished tasks. Their
// commits are in orchyd's copy of the repository, so more work on one goes on
// from there on its Engineer's machine, which stays until the next goal.
func (h *Hands) Discard(ctx context.Context, tasks ...string) error {
	return h.cfg.Discard(ctx, tasks...)
}

// ---- What the VM can reach ----

func (h *Hands) gateway() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runner.mjs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(runnerJS)
	})
	mux.HandleFunc("GET /runner", h.serveRunner)
	mux.HandleFunc("GET /registries", h.serveRegistries)
	mux.HandleFunc("GET /go/{module...}", h.serveGo)
	mux.Handle("/v1/", &proxy{
		upstream: h.cfg.Upstream, key: h.cfg.Key, client: h.cfg.Network,
		model: func() string {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.model
		},
		allow: func(r *http.Request) error {
			run := h.current()
			if run == "" {
				return errors.New("no task is running")
			}
			h.mu.Lock()
			here := h.here
			h.mu.Unlock()
			if here {
				return errors.New("this run is on the Claude plan, so nothing in the VM may use the API key")
			}
			return h.office.Allow(r.Context(), run)
		},
		saw:   func(body []byte) { h.office.Saw(h.current(), body) },
		spent: func(u model.Usage, micros int64) { h.office.Spent(h.current(), u, micros) },
	})
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.roomTools() }, nil))
	mux.HandleFunc("GET /code.bundle", h.sendCode)
	mux.HandleFunc("PUT /work/{id}", h.takeWork)
	mux.HandleFunc("GET /files/{n}", h.sendFile)
	return mux
}

func (h *Hands) current() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.run
}

// roomTools serves the current run's room tools over MCP.
func (h *Hands) roomTools() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "orchy", Version: "1"}, nil)
	for _, t := range h.office.Tools(h.current()) {
		s.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.Schema},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				run := h.current()
				if run == "" {
					return nil, errors.New("no task is running")
				}
				out, err := h.office.Use(ctx, run, model.ToolCall{Name: req.Params.Name, Input: json.RawMessage(req.Params.Arguments)})
				if err != nil {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil
			})
	}
	return s
}

// serveRunner holds the runner's connection for as long as it lasts.
func (h *Hands) serveRunner(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // only the VM can reach this
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(4 << 20)
	for first := true; ; first = false {
		_, data, err := ws.Read(r.Context())
		if err != nil {
			break
		}
		f := &pb.RunnerFrame{}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, f); err != nil {
			log.Printf("a runner sent a bad frame: %v", err)
			continue
		}
		if first {
			if f.GetHello() == nil {
				return
			}
			h.mu.Lock()
			h.conn = ws
			select {
			case <-h.ready: // a runner that came back
			default:
				close(h.ready)
			}
			h.mu.Unlock()
			if h.cfg.browser {
				h.watch(nil)
			}
			continue
		}
		h.handle(f)
	}
	// The runner is gone: whatever was running in it has ended.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != ws {
		return
	}
	h.conn, h.screen = nil, nil
	h.ready = make(chan struct{})
	for id, c := range h.browsing {
		c <- nil
		delete(h.browsing, id)
	}
	for id, c := range h.execs {
		c.code = -1
		close(c.done)
		delete(h.execs, id)
	}
	if h.events != nil {
		close(h.events)
		h.events = nil
	}
}

func (h *Hands) handle(f *pb.RunnerFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch f := f.Frame.(type) {
	case *pb.RunnerFrame_Browsed:
		if c := h.browsing[f.Browsed.BrowseId]; c != nil {
			c <- f.Browsed
			delete(h.browsing, f.Browsed.BrowseId)
		}
	case *pb.RunnerFrame_Screen:
		h.screen = f.Screen
		for c := range h.watchers {
			offer(c, f.Screen)
		}
	case *pb.RunnerFrame_ExecOutput:
		if c := h.execs[f.ExecOutput.ExecId]; c != nil {
			c.write(f.ExecOutput.Data)
			if c.on != nil {
				c.on(f.ExecOutput.Data)
			}
		}
	case *pb.RunnerFrame_ExecExited:
		if c := h.execs[f.ExecExited.ExecId]; c != nil {
			c.code = int(f.ExecExited.ExitCode)
			close(c.done)
			delete(h.execs, f.ExecExited.ExecId)
		}
	case *pb.RunnerFrame_HarnessEvent:
		if f.HarnessEvent.RunId != h.run || h.events == nil {
			return
		}
		ev := Event{}
		if json.Unmarshal(f.HarnessEvent.Json, &ev) != nil {
			return
		}
		ev.Type = f.HarnessEvent.Type
		to := h.events
		if ev.Type == "end" {
			to = h.ended
		}
		select {
		case to <- ev:
		default: // a harness gone wild loses narration, never its end
		}
	}
}

func (h *Hands) send(ctx context.Context, f *pb.OrchydFrame) error {
	data, err := protojson.Marshal(f)
	if err != nil {
		return err
	}
	h.mu.Lock()
	ws := h.conn
	h.mu.Unlock()
	if ws == nil {
		return errGone
	}
	return ws.Write(ctx, websocket.MessageText, data)
}

// ---- Commands ----

var errGone = errors.New("the VM went away")

// keep is how much of a command's output is kept: its start and its end.
const keep = 64 << 10

type command struct {
	head, tail []byte
	cut        bool
	code       int
	done       chan struct{}
	on         func([]byte) // given its output as it comes; it mustn't wait for anything
}

func (c *command) write(b []byte) {
	if n := min(len(b), keep/2-len(c.head)); n > 0 {
		c.head = append(c.head, b[:n]...)
		b = b[n:]
	}
	c.tail = append(c.tail, b...)
	if over := len(c.tail) - keep/2; over > 0 {
		c.tail = append([]byte(nil), c.tail[over:]...)
		c.cut = true
	}
}

func (c *command) text() string {
	if c.cut {
		return string(c.head) + "\n… (output cut) …\n" + string(c.tail)
	}
	return string(c.head) + string(c.tail)
}

// exec runs a shell command in the VM and returns its output and exit code.
func (h *Hands) exec(ctx context.Context, dir, script string, timeout time.Duration, args ...string) (string, int, error) {
	return h.watched(ctx, dir, script, timeout, nil, args...)
}

// watched is exec for a command whose output is followed while it runs.
func (h *Hands) watched(ctx context.Context, dir, script string, timeout time.Duration, on func([]byte), args ...string) (string, int, error) {
	id := ulid.Make().String()
	c := &command{done: make(chan struct{}), on: on}
	h.mu.Lock()
	h.execs[id] = c
	h.mu.Unlock()
	argv := append([]string{"bash", "-c", script, "orchy"}, args...)
	err := h.send(ctx, &pb.OrchydFrame{Frame: &pb.OrchydFrame_Exec{Exec: &pb.Exec{
		ExecId: id, Worktree: dir, Argv: argv, TimeoutSeconds: int32(timeout.Seconds())}}})
	if err == nil {
		select {
		case <-c.done:
			h.mu.Lock()
			defer h.mu.Unlock()
			h.used = time.Now()
			if c.code == -1 {
				return c.text(), c.code, errGone
			}
			return c.text(), c.code, nil
		case <-ctx.Done():
			err = ctx.Err()
			h.send(context.WithoutCancel(ctx), &pb.OrchydFrame{Frame: &pb.OrchydFrame_KillExec{KillExec: &pb.KillExec{ExecId: id}}})
		}
	}
	h.mu.Lock()
	delete(h.execs, id)
	h.mu.Unlock()
	return "", -1, err
}

// must is exec for orchy's own steps, where any failure is an error.
func (h *Hands) must(ctx context.Context, what, script string, args ...string) (string, error) {
	out, code, err := h.exec(ctx, "", "set -euo pipefail\n"+script, 5*time.Minute, args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("%s failed in the VM: %s", what, strings.TrimSpace(out))
	}
	return out, err
}

// ---- Code in, commits out ----

func (h *Hands) sendCode(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, filepath.Join(h.cfg.Dir, "code"+h.cfg.Worker+".bundle"))
}

// sendFile gives the VM one of the files of the job it is about to start.
func (h *Hands) sendFile(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	files := h.files
	h.mu.Unlock()
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(files) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(files[n].Data)
}

// takeWork stores a bundle the VM uploads. Collect asked for it by this id.
func (h *Hands) takeWork(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	_, asked := h.execs["work-"+r.PathValue("id")]
	h.mu.Unlock()
	if !asked {
		http.Error(w, "nobody asked for this", http.StatusForbidden)
		return
	}
	path, err := save(h.cfg.Dir, r.Body)
	if err == nil {
		err = os.Rename(path, filepath.Join(h.cfg.Dir, "work-"+r.PathValue("id")+".bundle"))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
	}
}

// Job is one task for the coding harness.
type Job struct {
	Run, Task     string
	Branch, Start string // the task's branch, and what it starts from
	Model         string
	Effort        pb.Effort
	Role, Prompt  string
	Author        string // the agent, if the person's clone names nobody
	Back          Point  // where to go back to first, if anywhere
	Files         []File // put in ~/attachments
	CompactAt     int    // the tokens of context at which it is summed up
	// Plan, if set, is asked from this Mac, and the VM only does what it says.
	Plan model.Provider
}

// File is one the person attached, by a name that is safe in a shell.
type File struct {
	Name string
	Data []byte
}

// Point is the moment just after a step of a coding run. Its machine keeps the
// conversation and the files of each.
type Point struct {
	Run  string
	Step int32
}

// where is a task's checkout inside the VM, relative to its home folder.
const where = `dir="$HOME/work/$1"`

// Code runs the harness on a job until it ends, reporting what it does to on.
// Cancelling ctx stops it at its next step.
func (h *Hands) Code(ctx context.Context, job Job, on func(Event)) (Event, error) {
	var end Event
	if err := h.Refresh(ctx); err != nil {
		return end, err
	}
	branches := []string{h.repo.base}
	for _, b := range []string{job.Start, job.Branch} {
		if b != h.repo.base && h.repo.has(ctx, b) {
			branches = append(branches, b)
		}
	}
	if err := h.repo.pack(ctx, filepath.Join(h.cfg.Dir, "code"+h.cfg.Worker+".bundle"), branches...); err != nil {
		return end, err
	}
	h.forTask(job.Task)
	if err := h.up(ctx); err != nil {
		return end, err
	}
	// A task keeps its checkout between runs; a new one, or one lost to a
	// reset, is cloned and picks up any commits already collected.
	name, email := h.repo.author(ctx, job.Author)
	home, err := h.must(ctx, "getting the code", where+`
		# The disk holds a whole goal's tasks. When it runs low, what the others built goes.
		if [ "$(df -Pk "$HOME" | awk 'NR==2{print $4}')" -lt 4000000 ]; then
			for other in "$HOME"/work/*/; do [ "${other%/}" = "$dir" ] || git -C "$other" clean -fdXq 2>/dev/null || true; done
		fi
		curl -sf "$ORCHYD/code.bundle" -o "/tmp/$1.bundle"
		if [ ! -d "$dir/.git" ]; then
			mkdir -p "$HOME/work"; rm -rf "$dir"
			git clone -q -b "$2" "/tmp/$1.bundle" "$dir"
			cd "$dir"
			git config user.name "$5"; git config user.email "$6"
			if git rev-parse -q --verify "refs/remotes/origin/$3" >/dev/null; then git checkout -q -B "$3" "origin/$3"
			else git checkout -q -B "$3" "origin/$4"; fi
			git branch -q --unset-upstream 2>/dev/null || true
			if [ -d .githooks ]; then git config core.hooksPath .githooks; fi # the repository's own checks on commits
		fi
		cd "$dir"
		git fetch -q "/tmp/$1.bundle" "+refs/heads/$2:refs/remotes/origin/$2"; rm "/tmp/$1.bundle" # the base may have moved on
		pwd`, job.Task, h.repo.base, job.Branch, job.Start, name, email)
	if err != nil {
		return end, err
	}

	if len(job.Files) > 0 {
		h.mu.Lock()
		h.files = job.Files
		h.mu.Unlock()
		names := make([]string, len(job.Files))
		for i, f := range job.Files {
			names[i] = f.Name
		}
		if _, err := h.must(ctx, "getting the attached files", `
			mkdir -p "$HOME/attachments"; i=0
			for name in "$@"; do curl -sf "$ORCHYD/files/$i" -o "$HOME/attachments/$name"; i=$((i+1)); done`, names...); err != nil {
			return end, err
		}
	}

	events, ended := make(chan Event, 4096), make(chan Event, 1)
	h.mu.Lock()
	if h.run != "" {
		h.mu.Unlock()
		return end, errors.New("another run is using the VM")
	}
	h.run, h.model, h.events, h.ended, h.here, h.steers = job.Run, job.Model, events, ended, job.Plan != nil, nil
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.run, h.events, h.here, h.used = "", nil, false, time.Now()
		h.mu.Unlock()
	}()
	if job.Plan != nil {
		return h.codeOnPlan(ctx, job, strings.TrimSpace(home), on)
	}
	if err := h.send(ctx, &pb.OrchydFrame{Frame: &pb.OrchydFrame_StartHarness{StartHarness: &pb.StartHarness{
		RunId: job.Run, Worktree: strings.TrimSpace(home), Model: job.Model, Effort: job.Effort, SystemPrompt: job.Role, TaskPrompt: job.Prompt, BackToRun: job.Back.Run, BackToStep: job.Back.Step,
		CompactAt: int64(job.CompactAt)}}}); err != nil {
		return end, err
	}
	stop := ctx.Done()
	var late <-chan time.Time
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return end, errors.New("the VM went away during the run")
			}
			on(ev)
		case ev := <-ended:
			for len(events) > 0 { // what it did just before ending
				on(<-events)
			}
			return ev, nil
		case <-stop:
			stop = nil
			late = time.After(15 * time.Second)
			h.send(context.WithoutCancel(ctx), &pb.OrchydFrame{Frame: &pb.OrchydFrame_InterruptHarness{InterruptHarness: &pb.InterruptHarness{RunId: job.Run}}})
		case <-late:
			go h.Stop() // it won't stop by itself
			return end, ctx.Err()
		}
	}
}

// Steer passes the harness a message, which it reads at its next step.
func (h *Hands) Steer(ctx context.Context, run, text string) error {
	h.mu.Lock()
	here := h.here && h.run == run
	if here {
		h.steers = append(h.steers, text)
	}
	h.mu.Unlock()
	if here {
		return nil
	}
	return h.send(ctx, &pb.OrchydFrame{Frame: &pb.OrchydFrame_SteerHarness{SteerHarness: &pb.SteerHarness{RunId: run, Text: text}}})
}

// Collect brings a task's commits out of the VM and says what they change from
// base. With rescue, uncommitted changes are committed first, so that work cut
// short isn't lost.
func (h *Hands) Collect(ctx context.Context, task, base, branch string, rescue bool) (Change, error) {
	var c Change
	id := ulid.Make().String()
	h.mu.Lock()
	h.execs["work-"+id] = &command{done: make(chan struct{})} // expected by takeWork
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.execs, "work-"+id)
		h.mu.Unlock()
	}()
	out, err := h.must(ctx, "collecting the commits", where+`
		cd "$dir"
		if [ "$4" = rescue ] && [ -n "$(git status --porcelain)" ]; then
			git add -A; git -c core.hooksPath=/dev/null commit -qm "wip: stopped before finishing"
		fi
		[ "$(git symbolic-ref --short HEAD)" = "$2" ] || { echo "the checkout isn't on $2"; exit 1; }
		git bundle create --quiet /tmp/work.bundle "refs/heads/$2"
		curl -sf -T /tmp/work.bundle "$ORCHYD/work/$3"; rm /tmp/work.bundle
		if [ -n "$(git status --porcelain)" ]; then echo dirty; fi`, task, branch, id, map[bool]string{true: "rescue", false: ""}[rescue])
	if err != nil {
		return c, err
	}
	bundle := filepath.Join(h.cfg.Dir, "work-"+id+".bundle")
	defer os.Remove(bundle)
	if err := h.repo.unpack(ctx, bundle, branch); err != nil {
		return c, err
	}
	c, err = h.repo.change(ctx, base, branch)
	c.Dirty = strings.HasSuffix(strings.TrimSpace(out), "dirty")
	return c, err
}

// Check runs a command on a fresh checkout of a task's collected commits, so
// its result can't come from files that were never committed. The base branch
// is there too, as origin's. on gets the output as it comes.
func (h *Hands) Check(ctx context.Context, task, branch, command string, timeout time.Duration, on func([]byte)) (string, int, error) {
	h.checking.Lock() // until its code is inside; the commands themselves can run together
	unlock := sync.OnceFunc(h.checking.Unlock)
	defer unlock()
	if err := h.repo.pack(ctx, filepath.Join(h.cfg.Dir, "code"+h.cfg.Worker+".bundle"), h.repo.base, branch); err != nil {
		return "", -1, err
	}
	if err := h.up(ctx); err != nil {
		return "", -1, err
	}
	out, err := h.must(ctx, "preparing a clean checkout", `dir="$HOME/check/$1"; rm -rf "$dir"; mkdir -p "$HOME/check"
		curl -sf "$ORCHYD/code.bundle" -o "/tmp/check.bundle"
		git clone -q -b "$2" /tmp/check.bundle "$dir"; rm /tmp/check.bundle; cd "$dir"; pwd`, task, branch)
	if err != nil {
		return "", -1, err
	}
	unlock()
	began := time.Now()
	out, code, err := h.watched(ctx, strings.TrimSpace(out), command, timeout, on)
	if err == nil && code == 137 && time.Since(began) >= timeout {
		late := fmt.Sprintf("\nStopped, as it was still running after %g min.\n", timeout.Minutes())
		out += late
		on([]byte(late))
	}
	return out, code, err
}

// Diff is what a branch changes from base, up to limit bytes.
func (h *Hands) Diff(ctx context.Context, base, branch string, limit int) (string, error) {
	out, err := git(ctx, h.repo.dir, "diff", "--no-ext-diff", "--no-textconv", "refs/heads/"+base+"...refs/heads/"+branch, "--")
	if err == nil && len(out) > limit {
		out = out[:limit] + fmt.Sprintf("\n… (%d more bytes; read the files with read_file)", len(out)-limit)
	}
	return out, err
}

// File is one file at a branch's tip.
func (h *Hands) File(ctx context.Context, branch, path string) (string, error) {
	return git(ctx, h.repo.dir, "show", "--no-textconv", "refs/heads/"+branch+":"+path)
}

// Tree lists a branch's files.
func (h *Hands) Tree(ctx context.Context, branch string) (string, error) {
	return git(ctx, h.repo.dir, "ls-tree", "-r", "--name-only", "refs/heads/"+branch)
}

// Refresh updates orchyd's copy of the base branch: from GitHub if the
// repository is there, where finished work lands, and from the person's clone
// if it isn't or has never been reached.
func (h *Hands) Refresh(ctx context.Context) error {
	if name := h.GitHub(ctx); name != "" {
		if err := h.repo.open(ctx); err != nil {
			return err
		}
		base := "refs/heads/" + h.repo.base
		fctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if _, err := git(fctx, h.repo.dir, append(asHelper, "fetch", "--quiet", "--no-tags", "--", h.address(name), "+"+base+":"+base)...); err == nil || h.repo.has(ctx, h.repo.base) {
			return ctx.Err()
		}
	}
	return h.repo.refresh(ctx)
}

// Change is what a branch holds compared with base.
func (h *Hands) Change(ctx context.Context, base, branch string) (Change, error) {
	return h.repo.change(ctx, base, branch)
}
