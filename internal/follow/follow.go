// Package follow is orchyd on another of the person's Macs: the rooms stay
// where they run, and this one shows their notifications and menu bar item,
// takes the orchy commands and orchy-tui to them, and keeps itself the same
// version.
package follow

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/backup"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/server"
)

// Address is the orchyd to follow: over HTTPS, or on this machine in tests.
func Address(text string) (*url.URL, error) {
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") != "" || (u.Scheme != "https" && !(u.Scheme == "http" && loopback(u.Host))) {
		return nil, fmt.Errorf("%q isn't the address of an orchyd", text)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// Home is the file in orchy's data folder that has the address to follow.
const Home = "home"

// Following is the orchyd that a Mac with this data folder follows, or nil if
// it works on rooms itself. given is an address from its command line.
func Following(dataDir, given string) (*url.URL, error) {
	if b, err := os.ReadFile(filepath.Join(dataDir, Home)); err == nil {
		rooms, _ := filepath.Glob(filepath.Join(dataDir, "rooms", "*.sqlite"))
		if given != "" || len(rooms) == 0 || server.ReadMoved(dataDir) != nil {
			given = strings.TrimSpace(string(b))
		}
	}
	if given == "" {
		return nil, nil
	}
	return Address(given)
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// Relay takes what asks orchyd on this Mac to the one it follows, so that the
// commands and orchy-tui work as they do there. Pages are sent to its own
// address, which their passkeys belong to. A request from any web page is
// refused: passed on, it would count as the person's.
func Relay(of *url.URL) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(of) },
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "orchy on "+of.Host+" can't be reached; is that Mac awake, and Tailscale on?", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Tailscale-User-Login") != "" && r.Method == http.MethodGet:
			// This Mac had the rooms once, and one of the person's devices still looks
			// for them here.
			if r.URL.Path == "/api/notices" {
				w.Header().Set("Content-Type", "text/event-stream")
				b, _ := json.Marshal(server.Followed{State: &server.State{Moved: of.String(), Waiting: []server.Notice{}}})
				fmt.Fprintf(w, "data: %s\n\n", b)
				return
			}
			http.Redirect(w, r, of.String()+r.URL.RequestURI(), http.StatusFound)
		case !loopback(r.Host) || r.Header.Get("Origin") != "":
			http.Error(w, "orchyd here answers only this Mac's own programs", http.StatusForbidden)
		case r.URL.Path == "/ws" || strings.HasPrefix(r.URL.Path, "/api/"):
			proxy.ServeHTTP(w, r)
		case r.Method == http.MethodGet:
			http.Redirect(w, r, Page(of, r.URL.Query().Get("room")), http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
}

// Page is where a room is shown, or all of them. app says that this Mac has the
// app, so the page needn't offer it.
func Page(of *url.URL, room string) string {
	q := url.Values{"app": {"1"}}
	if room != "" {
		q.Set("room", room)
	}
	return of.String() + "/?" + q.Encode()
}

// Mac is this one, as it follows.
type Mac struct {
	Of      *url.URL
	Version string // of the orchyd this is; "" to leave it as it is
	Post    func(server.Notice) error
	Remove  func(id string) error
	Menu    func(on bool)
	Update  func(ctx context.Context, version string) error
	Move    func(address string) // the rooms went to another Mac: follow that
	Backups string               // the folder to keep copies of the rooms in; "" for none

	stamp string          // of the last copy kept
	shown map[string]bool // the decisions on screen
}

// silence is how long a stream may say nothing; orchyd speaks every 20 seconds.
const silence = time.Minute

// Run follows until ctx ends, connecting again whenever it has to: the other
// Mac sleeps, or this one does.
func (m *Mac) Run(ctx context.Context) {
	if m.Backups != "" {
		go m.keep(ctx)
	}
	m.shown = map[string]bool{}
	wait, said := time.Second, ""
	for ctx.Err() == nil {
		began := time.Now()
		err := m.listen(ctx)
		if time.Since(began) > silence {
			wait = time.Second
		}
		if ctx.Err() != nil {
			return
		}
		if text := fmt.Sprint(err); text != said {
			log.Printf("not following %s: %v; trying again", m.Of.Host, err)
			said = text
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func (m *Mac) listen(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	quiet := time.AfterFunc(silence, cancel)
	defer quiet.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.Of.String()+"/api/notices", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		quiet.Reset(silence)
		data, ok := strings.CutPrefix(lines.Text(), "data: ")
		if !ok {
			continue
		}
		var x server.Followed
		if err := json.Unmarshal([]byte(data), &x); err != nil {
			return err
		}
		if x.State != nil && x.State.Moved != "" {
			m.Move(x.State.Moved)
			return errors.New("the rooms went to " + x.State.Moved)
		}
		if x.State != nil {
			if v := x.State.Version; v != "" && m.Version != "" && v != m.Version {
				quiet.Stop() // it is a big download
				if err := m.Update(ctx, v); err != nil {
					log.Printf("orchy here stays as it was: %v", err)
				}
				quiet.Reset(silence)
			}
			m.catchUp(x.State)
		}
		if x.Notice != nil {
			m.show(*x.Notice)
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return errors.New("it stopped")
}

// keepEvery is how often a Mac looks for something new to keep a copy of.
const keepEvery = 15 * time.Minute

// keep has this Mac hold copies of the rooms, for when theirs is gone.
func (m *Mac) keep(ctx context.Context) {
	for wait := 20 * time.Second; ; wait = keepEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := m.Copy(ctx); err != nil && ctx.Err() == nil {
			log.Printf("no new copy of the rooms: %v", err)
		}
	}
}

// Copy keeps a copy of the rooms as they are now, unless the last is the same.
func (m *Mac) Copy(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.Of.String()+"/api/backup", nil)
	if err != nil {
		return err
	}
	// In a header as plain text, whatever the Mac's name has in it.
	req.Header.Set(server.MacHeader, strings.Map(func(r rune) rune {
		if r == '’' {
			return '\''
		}
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, server.ThisMac()))
	req.Header.Set(server.VersionHeader, m.Version)
	if m.stamp != "" {
		req.Header.Set("If-None-Match", m.stamp)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil
	case http.StatusOK:
	default:
		return errors.New(resp.Status)
	}
	k, err := backup.Keep(m.Backups, resp.Body)
	if err != nil {
		return err
	}
	if len(k.Rooms) == 0 { // a Mac that has just been set up; it mustn't push a real copy out
		return os.Remove(k.Path)
	}
	m.stamp = resp.Header.Get("ETag")
	return nil
}

// catchUp has the screen show what waits now, whatever was missed.
func (m *Mac) catchUp(st *server.State) {
	m.Menu(st.MenuBar)
	waiting := map[string]bool{}
	for _, n := range st.Waiting {
		waiting[n.ID] = true
		if !m.shown[n.ID] {
			m.show(n)
		}
	}
	for id := range m.shown {
		if !waiting[id] {
			m.show(server.Notice{ID: id, Gone: true})
		}
	}
}

func (m *Mac) show(n server.Notice) {
	var err error
	if n.Gone {
		delete(m.shown, n.ID)
		err = m.Remove(n.ID)
	} else {
		if n.Card {
			m.shown[n.ID] = true
		}
		err = m.Post(n)
	}
	if err != nil {
		log.Print(err)
	}
}

// Update puts another version of orchy in place, as the followed Mac has it.
// What is running carries on until it is started again.
func Update(ctx context.Context, of *url.URL, version, bin, app string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, of.String()+"/mac.tar.gz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("the new version wasn't there: " + resp.Status)
	}
	fresh, err := os.MkdirTemp(bin, ".orchy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(fresh)
	if err := programs.Unpack(resp.Body, fresh); err != nil {
		return err
	}
	// Anything else would be fetched again and again.
	if got, err := programs.Version(filepath.Join(fresh, "orchyd")); err != nil || got != version {
		return errors.Join(errors.New("what arrived isn't the version it was said to be"), err)
	}
	if _, err := programs.Release(ctx, filepath.Join(fresh, "orchyd")); err != nil {
		return fmt.Errorf("the new version doesn't start here: %w", err)
	}
	return programs.Place(fresh, bin, app)
}
