// Package server is orchyd's API: one WebSocket per client on 127.0.0.1,
// carrying orchy.v1 ClientFrame and ServerFrame messages (binary protobuf, or
// protojson text frames with ?json=1 for debugging), and the web UI's files.
package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/release"
	"github.com/ghostnet-labs/orchy/internal/room"
	"github.com/ghostnet-labs/orchy/internal/setup"
	"github.com/ghostnet-labs/orchy/internal/tailnet"
)

type Server struct {
	dataDir string
	ui      fs.FS
	// OnRoom, if set, is called with each room the person creates or restores.
	OnRoom func(*room.Room)
	// OnGone, if set, is called when a room is archived, and returns once its
	// agents have stopped. OnDelete removes what a room has outside its record.
	OnGone   func(id string)
	OnDelete func(ctx context.Context, id string) error
	// OnRepo, if set, drops orchyd's copy of a room's repository, while its crew
	// is stopped, because it gets another.
	OnRepo func(id string) error
	// OnMenuBar, if set, is told when the person turns the menu bar item on or off.
	OnMenuBar func(bool)
	// AdminKey reads the person's Anthropic admin key, if they gave orchy one; nil
	// if they didn't. Only accountReport uses it.
	AdminKey   func() (string, error)
	HasAdmin   func() bool
	accountAPI string
	reportMu   sync.Mutex
	account    account

	// CapToday is the daily cap across rooms as it is today; nil for as it is set.
	CapToday func() int64
	// PlanReady says what keeps crews from using the person's Claude plan, and
	// PlanUsed how much of its limits is gone; nil where there is none.
	PlanReady func(context.Context) error
	PlanUsed  func() map[string]model.Window
	// Diff, if set, is what a room's task has changed.
	Diff func(ctx context.Context, room, task string) (string, error)
	// Pull, if set, is a task's pull request as it stands on GitHub, and PullLog
	// why a check on it failed.
	Pull    func(ctx context.Context, room, task string) (*hands.PullView, error)
	PullLog func(ctx context.Context, room, task string, job int64) (string, error)
	// Browser, if set, finds a room's browser, and whether the person has it.
	Browser func(room string) (b Browser, held func() bool)

	// Programs is the folder orchy is installed in, and App the app, for the
	// person's other Macs to have; "" for a build that isn't installed.
	Programs, App string
	// Release, if set, says which release this is and what becomes of the next.
	Release func() release.Status
	// Setup, if set, is what sets this Mac up.
	Setup *setup.Setup
	// OnStop, if set, stops every crew and returns once they have. Restart has
	// orchyd start afresh, as whatever its data folder then says it is.
	OnStop    func()
	Restart   func()
	Moved     *Moved       // the rooms are another Mac's now; nothing is worked on here
	macClient *http.Client // nil for the usual one
	hostMu    sync.Mutex
	handing   *time.Timer // set while another Mac takes the rooms

	versionOnce     sync.Once
	programsVersion string
	macsMu          sync.Mutex
	macs            map[chan Followed]bool // the ones following now

	mu    sync.Mutex
	rooms map[string]*room.Room

	phoneMu    sync.Mutex // guards phone.json and the rest
	ceremonies map[string]ceremony
	code       string // lets one phone add a passkey
	codeUntil  time.Time
	codeLeft   int
	pushClient webpush.HTTPClient // nil for the network

	unlockedPhones map[string]*openPhone // by what their cookie says; phoneMu guards it
	relock         time.Duration
	osMu           sync.Mutex
	osOf           map[string]deviceOS // by address on the person's network
	lookOS         func(ctx context.Context, ip string) (string, error)
}

// New serves the rooms under dataDir/rooms and the web UI's built files in ui
// (nil to serve no UI).
func New(dataDir string, ui fs.FS) (*Server, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "rooms"), 0o700); err != nil {
		return nil, err
	}
	return &Server{dataDir: dataDir, ui: ui, rooms: map[string]*room.Room{}, accountAPI: anthropicAPI, relock: relockAfter, lookOS: tailnet.OS}, nil
}

var colour = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

var roomID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Room opens an existing room's database.
func (s *Server) Room(id string) (*room.Room, error) { return s.open(id, false) }

// CreateRoom opens a room's database, creating it if needed.
func (s *Server) CreateRoom(id string) (*room.Room, error) { return s.open(id, true) }

func (s *Server) open(id string, create bool) (*room.Room, error) {
	if !roomID.MatchString(id) {
		return nil, fmt.Errorf("room id %q: use lowercase letters, numbers and hyphens", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.rooms[id]; ok {
		return r, nil
	}
	path := filepath.Join(s.dataDir, "rooms", id+".sqlite")
	if _, err := os.Stat(path); !create && err != nil {
		return nil, fmt.Errorf("no room %q", id)
	}
	r, err := room.Open(path, id)
	if err != nil {
		return nil, err
	}
	s.rooms[id] = r
	return r, nil
}

// RoomIDs lists the rooms on disk.
func (s *Server) RoomIDs() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(s.dataDir, "rooms", "*.sqlite"))
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, f := range files {
		ids = append(ids, strings.TrimSuffix(filepath.Base(f), ".sqlite"))
	}
	sort.Strings(ids)
	return ids, nil
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.rooms {
		r.Close()
		delete(s.rooms, id)
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws", s.serveWS)
	mux.HandleFunc("GET /api/browser", s.serveBrowser)
	mux.HandleFunc("GET /api/rooms", func(w http.ResponseWriter, r *http.Request) {
		ids, err := s.RoomIDs()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out := []room.Summary{}
		for _, id := range ids {
			rm, err := s.Room(id)
			if err != nil {
				continue
			}
			if sum, err := rm.Summarize(r.Context()); err == nil {
				out = append(out, sum)
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/context", func(w http.ResponseWriter, r *http.Request) {
		rm, err := s.Room(r.URL.Query().Get("room"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		parts, err := rm.Context(r.Context(), r.URL.Query().Get("run"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if parts == nil {
			parts = []room.Part{}
		}
		writeJSON(w, parts)
	})
	// What a run printed. The page is sent it live only for runs still going.
	mux.HandleFunc("GET /api/output", func(w http.ResponseWriter, r *http.Request) {
		rm, err := s.Room(r.URL.Query().Get("room"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		chunks, err := rm.Output(r.Context(), r.URL.Query().Get("run"), 200)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		type chunk struct {
			Seq    int64  `json:"seq"`
			Stream int32  `json:"stream"`
			Data   []byte `json:"data"`
		}
		out := make([]chunk, 0, len(chunks))
		for _, c := range chunks {
			out = append(out, chunk{c.Seq, int32(c.Stream), c.Data})
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/diff", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if s.Diff == nil {
			return
		}
		// A task that has handed nothing in yet has no change, which isn't an error.
		if out, err := s.Diff(r.Context(), r.URL.Query().Get("room"), r.URL.Query().Get("task")); err == nil {
			io.WriteString(w, out)
		}
	})
	mux.HandleFunc("GET /api/pull", func(w http.ResponseWriter, r *http.Request) {
		if s.Pull == nil {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if job, err := strconv.ParseInt(q.Get("job"), 10, 64); err == nil {
			log, err := s.PullLog(r.Context(), q.Get("room"), q.Get("task"), job)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			io.WriteString(w, log)
			return
		}
		p, err := s.Pull(r.Context(), q.Get("room"), q.Get("task"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, p)
	})
	mux.HandleFunc("GET /api/crew", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.crewFile(r.Context(), r.URL.Query().Get("room"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/theme", func(w http.ResponseWriter, r *http.Request) {
		// The person's own colours, if they made any; only what looks like one.
		out, own := map[string]string{}, map[string]string{}
		if b, err := os.ReadFile(filepath.Join(s.dataDir, "theme.json")); err == nil && json.Unmarshal(b, &own) == nil {
			for k, v := range own {
				if colour.MatchString(v) {
					out[k] = v
				}
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/keys", func(w http.ResponseWriter, r *http.Request) {
		// Whether each key exists; the keys themselves are never read here.
		writeJSON(w, map[string]bool{"anthropic": keys.Present("anthropic"), "openai": keys.Present("openai")})
	})
	mux.HandleFunc("GET /api/usage", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Usage(r.Context(), time.Now())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/cap", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		by, err := s.SpentBy(r.Context(), time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		spent, rooms := 0.0, map[string]float64{} // rooms deleted today together as ""
		for id, micros := range by {
			rooms[id] = float64(micros) / 1e6
			spent += rooms[id]
		}
		today := s.DailyCap()
		if s.CapToday != nil {
			today = s.CapToday()
		}
		writeJSON(w, map[string]any{"limit": float64(s.DailyCap()) / 1e6, "today": float64(today) / 1e6, "spent": spent, "rooms": rooms})
	})
	mux.HandleFunc("GET /api/plan", func(w http.ResponseWriter, r *http.Request) {
		on, share, thenAPI := s.ClaudePlan()
		out := map[string]any{"on": on, "share": share, "thenApi": thenAPI, "problem": "", "used": map[string]model.Window{}}
		if s.PlanReady == nil {
			out["problem"] = "there is no Claude plan to use here"
		} else if err := s.PlanReady(r.Context()); err != nil {
			out["problem"] = err.Error()
		}
		if s.PlanUsed != nil {
			out["used"] = s.PlanUsed()
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/repos", func(w http.ResponseWriter, r *http.Request) {
		out, err := reposHere(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/files", s.addFile)
	mux.HandleFunc("GET /api/files/{id}", s.serveFile)
	mux.HandleFunc("GET /api/menubar", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.MenuBar()) })
	mux.HandleFunc("GET /api/release", func(w http.ResponseWriter, r *http.Request) {
		st := release.Status{State: release.Checkout}
		if s.Release != nil {
			st = s.Release()
		}
		writeJSON(w, st)
	})
	mux.HandleFunc("GET /api/startcrew", s.serveCrew)
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, model.Choices()) })
	if s.ui != nil {
		mux.Handle("GET /", spa(s.ui))
	}
	s.phoneRoutes(mux)
	s.macRoutes(mux)
	return s.onlyMine(mux)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// spa serves the UI's files, falling back to index.html for client routes. The
// built files have their content's hash in their names, so a browser keeps them;
// everything else it asks about each time.
func spa(ui fs.FS) http.Handler {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files, small := http.FileServerFS(ui), squeezed(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if _, err := fs.Stat(ui, name); name == "" || err != nil {
			r = r.Clone(r.Context())
			r.URL.Path, name = "/", "index.html"
		}
		h := w.Header()
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if b := small[name]; b != nil {
			h.Set("Vary", "Accept-Encoding")
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				h.Set("Content-Encoding", "gzip")
				h.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
				h.Set("Content-Length", strconv.Itoa(len(b)))
				w.Write(b)
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

// squeezed is each of the UI's text files, compressed.
func squeezed(ui fs.FS) map[string][]byte {
	out := map[string][]byte{}
	fs.WalkDir(ui, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !slices.Contains([]string{".html", ".js", ".css"}, path.Ext(name)) {
			return err
		}
		if b, err := fs.ReadFile(ui, name); err == nil {
			var z bytes.Buffer
			g := gzip.NewWriter(&z)
			g.Write(b)
			g.Close()
			out[name] = z.Bytes()
		}
		return nil
	})
	return out
}

// Serve answers on ln until ctx ends.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler()}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		return err
	}
	return nil
}
