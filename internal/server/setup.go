package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/notify"
	"github.com/ghostnet-labs/orchy/internal/setup"
	"github.com/ghostnet-labs/orchy/internal/tailnet"
)

// Setup is what the page needs to walk the person through setting up the Mac
// the rooms run on. Only that Mac's own page gets it.
type Setup struct {
	Done  bool    `json:"done"` // the person has been through it, or has rooms
	Mac   string  `json:"mac"`
	Rooms int     `json:"rooms"`
	Key   bool    `json:"key"`
	Net   Network `json:"net"`

	Tools    setup.Part `json:"tools"`
	Linux    setup.Part `json:"linux"`
	MacOS    setup.Part `json:"macos"`
	NeedsMac bool       `json:"needsMac"` // a room works in a macOS VM
	GitHub   setup.Part `json:"github"`
	Name     string     `json:"name"`
	Email    string     `json:"email"`
	Repos    []Repo     `json:"repos"` // the ones rooms from another Mac look for
}

// Network is this Mac on Tailscale.
type Network struct {
	Installed bool   `json:"installed"`
	Host      string `json:"host"`    // its name there, once signed in
	Open      bool   `json:"open"`    // the person's other devices reach orchy there
	Problem   string `json:"problem"` // why not
}

// Repo is a clone, here or still to make.
type Repo struct {
	Path string `json:"path"`
	From string `json:"from"`
	setup.Part
}

func (s *Server) network(ctx context.Context) (n Network) {
	me, err := tailnet.Look(ctx)
	if n.Installed = !errors.Is(err, tailnet.ErrMissing); err != nil {
		n.Problem = err.Error()
		return n
	}
	n.Host = me.Host
	if p, err := s.phone(); err == nil {
		n.Open = p.Host == me.Host
	}
	return n
}

func (s *Server) setup(ctx context.Context) (*Setup, error) {
	rooms, err := s.real()
	if err != nil {
		return nil, err
	}
	_, err = os.Stat(s.file("setup.json"))
	x := &Setup{Done: err == nil, Mac: thisMac(), Rooms: len(rooms), Key: keys.Present("anthropic"), Net: s.network(ctx),
		Tools: s.Setup.Tools(), Linux: s.Setup.Image("linux"), MacOS: s.Setup.Image("macos"), GitHub: s.Setup.GitHub(), Repos: []Repo{}}
	x.Name, x.Email = s.Setup.Author()
	for _, r := range rooms {
		evs, err := r.Since(ctx, 0, 1)
		if err != nil {
			return nil, err
		}
		if len(evs) > 0 && evs[0].GetRoomCreated().GetIsolation() == pb.Isolation_ISOLATION_MACOS_VM {
			x.NeedsMac = true
		}
	}
	var from map[string]string
	readJSON(s.file("repos.json"), &from)
	for path, origin := range from {
		x.Repos = append(x.Repos, Repo{path, origin, s.Setup.Repo(path)})
	}
	sort.Slice(x.Repos, func(i, j int) bool { return x.Repos[i].Path < x.Repos[j].Path })
	return x, nil
}

// Found is another of the person's Macs with orchy on it.
type Found struct {
	Address string   `json:"address"`
	Mac     string   `json:"mac"`
	Rooms   []string `json:"rooms"`
}

// found looks for orchy on the person's other Macs that are on.
func (s *Server) found(ctx context.Context) ([]Found, error) {
	me, err := tailnet.Look(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := []Found{}
	// A Mac that follows sends us on to the one it follows.
	seen := map[string]bool{}
	for _, name := range me.Macs {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+"/api/host", nil)
			if err != nil {
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var h Host
			at := resp.Request.URL
			if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&h) != nil || h.ID == "" || !slices.Contains(append(me.Macs, me.Host), at.Hostname()) {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if id, _ := s.hostID(); h.ID != id && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, Found{"https://" + at.Host, h.Mac, h.Rooms})
			}
		})
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

var tailscaleAsks = regexp.MustCompile(`https://login\.tailscale\.com/\S+`)

// reach lets the person's own devices open orchy over Tailscale.
func (s *Server) reach(ctx context.Context, port string) error {
	me, err := tailnet.Look(ctx)
	if err != nil {
		return err
	}
	ts, err := tailnet.Command()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// It may wait for the person to allow HTTPS on a page of Tailscale's.
	out, err := exec.CommandContext(ctx, ts, "serve", "--bg", "--https=443", "http://127.0.0.1:"+port).CombinedOutput()
	if link := tailscaleAsks.Find(out); err != nil && link != nil {
		return fmt.Errorf("Tailscale asks you to allow this first, at %s. Then try again.", link)
	}
	if err != nil {
		return fmt.Errorf("Tailscale couldn't do it: %s", strings.TrimSpace(string(out)))
	}
	return s.letIn(me.Host, me.Login)
}

// tryKey asks Anthropic, at no cost, whether a key works.
func tryKey(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, anthropicAPI+"/v1/models?limit=1", nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("Anthropic can't be reached to check the key; is this Mac online?")
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errors.New("Anthropic doesn't accept that key")
	}
	return nil
}

func (s *Server) setupRoutes(mux *http.ServeMux, post func(path, where string, do func(r *http.Request, body []byte) (any, error))) {
	if s.Setup == nil { // a demo, which leaves this Mac alone
		mux.Handle("GET /api/setup/", http.NotFoundHandler())
		return
	}
	here := func(path string, do func(r *http.Request) (any, error)) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if isPhone(r.Context()) {
				http.Error(w, "that is for the Mac orchy runs on", http.StatusForbidden)
				return
			}
			x, err := do(r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, x)
		})
	}
	here("/api/setup", func(r *http.Request) (any, error) { return s.setup(r.Context()) })
	// What the page has to know before it shows anything, without the slow looks.
	here("/api/setup/brief", func(r *http.Request) (any, error) {
		rooms, err := s.real()
		_, undone := os.Stat(s.file("setup.json"))
		// Rooms that came from another Mac still lack its keys and repositories.
		_, own := os.Stat(s.file("repos.json"))
		return map[string]any{"needed": undone != nil && (len(rooms) == 0 || own == nil) && s.Moved == nil, "moved": s.Moved}, err
	})
	here("/api/setup/found", func(r *http.Request) (any, error) { return s.found(r.Context()) })
	post("/api/setup/{do}", "mac", func(r *http.Request, body []byte) (any, error) {
		var x struct{ Key, Name, Email, Path, Address string }
		if len(body) > 0 {
			if err := json.Unmarshal(body, &x); err != nil {
				return nil, errors.New("that can't be read") // without its words, which may have a key
			}
		}
		x.Address = strings.TrimSuffix(strings.TrimSpace(x.Address), "/")
		switch r.PathValue("do") {
		case "key":
			x.Key = strings.TrimSpace(x.Key)
			if err := keys.Check("anthropic", x.Key); err != nil {
				return nil, err
			}
			if err := tryKey(r.Context(), x.Key); err != nil {
				return nil, err
			}
			return true, keys.Set("anthropic", x.Key)
		case "machines":
			s.Setup.GetTools()
			s.Setup.BuildImage("linux")
		case "macos":
			s.Setup.BuildImage("macos")
		case "github":
			s.Setup.SignIn()
		case "author":
			return true, s.Setup.SetAuthor(x.Name, x.Email)
		case "clone":
			var from map[string]string
			readJSON(s.file("repos.json"), &from)
			origin, ok := from[x.Path]
			if !ok {
				return nil, errors.New("no room looks for that")
			}
			s.Setup.Clone(x.Path, origin)
		case "notify":
			if _, err := os.Stat(notify.App()); err != nil {
				return nil, errors.New("the app that shows them isn't installed")
			}
			if notify.Ask(r.Context(), notify.App()) != nil {
				return nil, errors.New("They aren't on. Turn them on in System Settings, Notifications, orchy.")
			}
		case "reach":
			_, port, _ := strings.Cut(r.Host, ":")
			return true, s.reach(r.Context(), port)
		case "bring":
			if !strings.HasPrefix(x.Address, "https://") {
				return nil, errors.New("that isn't the address of a Mac with orchy")
			}
			if err := s.bring(context.WithoutCancel(r.Context()), x.Address); err != nil {
				return nil, err
			}
			time.AfterFunc(time.Second, s.again)
		case "join":
			if err := s.empty(); err != nil {
				return nil, err
			}
			if !strings.HasPrefix(x.Address, "https://") || strings.Count(x.Address, "/") != 2 {
				return nil, errors.New("that isn't the address of a Mac with orchy")
			}
			if err := os.WriteFile(s.file("home"), []byte(x.Address+"\n"), 0o600); err != nil {
				return nil, err
			}
			time.AfterFunc(time.Second, s.again)
		case "done":
			return true, writeFile(s.file("setup.json"), map[string]bool{"done": true})
		default:
			return nil, errors.New("there is no such step")
		}
		return true, nil
	})
}
