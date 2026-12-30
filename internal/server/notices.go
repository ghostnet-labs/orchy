package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/release"
)

// Notice is something to put on the person's screen on their other Macs, or to
// take off it again.
type Notice struct {
	ID    string `json:"id"`
	Room  string `json:"room"`
	Title string `json:"title"`
	Body  string `json:"body"`
	Card  bool   `json:"card"` // a decision, which goes once it is made
	Gone  bool   `json:"gone"`
}

// Followed is what orchyd tells another of the person's Macs, as things happen
// and, first of all, how they are.
type Followed struct {
	State  *State  `json:"state,omitempty"`
	Notice *Notice `json:"notice,omitempty"`
}

// State is how things are when a Mac starts to follow.
type State struct {
	Version string   `json:"version"` // of the programs it can have; "" for none
	MenuBar bool     `json:"menubar"`
	Waiting []Notice `json:"waiting"`
	Moved   string   `json:"moved,omitempty"` // follow the orchyd at this address instead
}

// stillHere is how often a quiet stream says so; a Mac that hears nothing for
// much longer connects again.
const stillHere = 20 * time.Second

// Show puts a notice on the screens of the Macs that follow.
func (s *Server) Show(n Notice) { s.tellMacs(Followed{Notice: &n}) }

// following is how many Macs do now.
func (s *Server) following() int {
	s.macsMu.Lock()
	defer s.macsMu.Unlock()
	return len(s.macs)
}

func (s *Server) tellMacs(x Followed) {
	s.macsMu.Lock()
	defer s.macsMu.Unlock()
	for ch := range s.macs {
		select {
		case ch <- x:
		default: // it has stopped reading; it starts over with how things are
			delete(s.macs, ch)
			close(ch)
		}
	}
}

func (s *Server) state(ctx context.Context) (*State, error) {
	st := &State{MenuBar: s.MenuBar(), Waiting: []Notice{}}
	st.Version = s.toGive()
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if strings.HasPrefix(id, DemoPrefix) {
			continue
		}
		r, err := s.Room(id)
		if err != nil {
			return nil, err
		}
		sum, err := r.Summarize(ctx)
		if err != nil {
			return nil, err
		}
		if sum.Archived {
			continue
		}
		for _, c := range sum.Waiting {
			st.Waiting = append(st.Waiting, Notice{ID: c.ID, Room: id, Title: sum.Name + " needs you", Body: c.Summary, Card: true})
		}
	}
	return st, nil
}

// serveNotices is the stream a Mac follows: events for as long as it listens.
func (s *Server) serveNotices(w http.ResponseWriter, r *http.Request) {
	ch := make(chan Followed, 64)
	s.macsMu.Lock()
	if s.macs == nil {
		s.macs = map[chan Followed]bool{}
	}
	s.macs[ch] = true
	s.macsMu.Unlock()
	defer func() {
		s.macsMu.Lock()
		delete(s.macs, ch)
		s.macsMu.Unlock()
	}()
	st, err := s.state(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	out := http.NewResponseController(w)
	send := func(x Followed) error {
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err
		}
		return out.Flush()
	}
	if send(Followed{State: st}) != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case x, ok := <-ch:
			if !ok || send(x) != nil {
				return
			}
		case <-time.After(stillHere):
			if _, err := fmt.Fprint(w, ":\n\n"); err != nil || out.Flush() != nil {
				return
			}
		}
	}
}

// toGive is the version other Macs can have, or "": one that is still tried
// here may be gone again in a minute.
func (s *Server) toGive() string {
	if s.Programs == "" || s.Release != nil && s.Release().State == release.Trying {
		return ""
	}
	return s.version()
}

// Settled lets the Macs that follow have the version this is, now that it is
// here to stay.
func (s *Server) Settled(ctx context.Context) {
	if st, err := s.state(ctx); err == nil {
		s.tellMacs(Followed{State: st})
	}
}

// Backup writes everything as it is now to a file.
func (s *Server) Backup(ctx context.Context, path string) error {
	f, err := os.OpenFile(path+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(s.writeBackup(ctx, f), f.Close()); err != nil {
		os.Remove(path + ".new")
		return err
	}
	return os.Rename(path+".new", path)
}

// Quiet says whether an update would cut nobody off: no agent works, and
// nothing is being set up or moved to another Mac.
func (s *Server) Quiet(ctx context.Context) bool {
	s.hostMu.Lock()
	handing := s.handing != nil
	s.hostMu.Unlock()
	if handing || s.Setup != nil && s.Setup.Busy() {
		return false
	}
	rooms, err := s.real()
	if err != nil {
		return false
	}
	for _, r := range rooms {
		if sum, err := r.Summarize(ctx); err != nil || sum.Busy > 0 || sum.Working > 0 {
			return false
		}
	}
	return true
}

// version is of the orchyd in Programs, read once.
func (s *Server) version() string {
	s.versionOnce.Do(func() {
		v, err := programs.Version(filepath.Join(s.Programs, "orchyd"))
		if err != nil {
			log.Printf("other Macs won't be updated: %v", err)
		}
		s.programsVersion = v
	})
	return s.programsVersion
}

// installer is what the person runs on another Mac, which needs nothing but
// what macOS has. It is all in a function so that half of it never runs.
const installer = `#!/bin/sh
# Puts orchy on this Mac, to work with the rooms on {host}.
set -eu
main() {
	if [ "$(uname -sm)" != "Darwin arm64" ]; then
		echo "orchy needs a Mac with Apple silicon." >&2
		exit 1
	fi
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	echo "Getting orchy from {host}"
	curl -fsS -o "$tmp/orchy.tar.gz" "https://{host}/mac.tar.gz"
	mkdir "$tmp/orchy"
	tar -xzf "$tmp/orchy.tar.gz" -C "$tmp/orchy"
	"$tmp/orchy/orchy" join "https://{host}" "$tmp/orchy"
}
main
`

// macRoutes let the person's other Macs have orchy too.
func (s *Server) macRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notices", s.serveNotices)
	mux.HandleFunc("GET /mac", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.phone()
		if err != nil || p.Host == "" || s.Programs == "" {
			http.Error(w, "echo 'orchy can only be installed from a Mac where it is installed and orchy phone is on.' >&2; exit 1", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, strings.ReplaceAll(installer, "{host}", p.Host))
	})
	mux.HandleFunc("GET /mac.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		if s.Programs == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		if err := programs.Pack(w, s.Programs, s.App); err != nil {
			log.Printf("orchy wasn't sent to another Mac: %v", err)
			panic(http.ErrAbortHandler) // so that it doesn't look complete
		}
	})
}
