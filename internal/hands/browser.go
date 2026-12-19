package hands

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

//go:embed browser.mjs
var browserJS []byte

// Browser is a room's browser, in a VM of its own that no code is run in and
// that is kept between goals, because the person's sign-ins are in it.
type Browser struct{ h *Hands }

// NewBrowser makes a room's browser. c.Sites says where it may go.
func NewBrowser(c Config) *Browser {
	c.browser = true
	h := New(c, nil)
	h.browsing, h.watchers = map[string]chan *pb.Browsed{}, map[chan *pb.Screen]bool{}
	return &Browser{h}
}

// Page is what an agent is shown of a page.
type Page struct {
	URL, Title, Text string
	Did              string // what was done to get there
	Part, Parts      int
	Notes            []string
	Refused          []string // hosts it asked for that the room may not reach
}

// Button is one the person is asked about.
type Button struct {
	Site, Button, Kind string
	Shown, Only        bool
}

// Unsure is a press whose outcome never came back.
type Unsure struct{ error }

// do has the browser do one thing, starting it if need be.
func (b *Browser) do(ctx context.Context, action string, in, out any) error {
	if err := b.h.up(ctx); err != nil {
		return err
	}
	return b.send(ctx, action, in, out)
}

func (b *Browser) send(ctx context.Context, action string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	h, id, done := b.h, ulid.Make().String(), make(chan *pb.Browsed, 1)
	h.mu.Lock()
	h.browsing[id], h.used = done, time.Now()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.browsing, id)
		h.mu.Unlock()
	}()
	if err := h.send(ctx, &pb.OrchydFrame{Frame: &pb.OrchydFrame_Browse{Browse: &pb.Browse{BrowseId: id, Action: action, Json: data}}}); err != nil {
		return err
	}
	select {
	case r := <-done:
		switch {
		case r == nil:
			return Unsure{errors.New("the browser went away")}
		case r.Error != "":
			return errors.New(r.Error)
		case out == nil:
			return nil
		}
		return json.Unmarshal(r.Json, out)
	case <-ctx.Done():
		return Unsure{errors.New("the browser didn't answer in time")}
	}
}

// Do carries out one of an agent's actions and returns the page as it is then.
func (b *Browser) Do(ctx context.Context, action string, in any) (p Page, err error) {
	err = b.do(ctx, action, in, &p)
	return p, err
}

// About describes the button an agent wants the person to have pressed.
func (b *Browser) About(ctx context.Context, ref int, total string) (out Button, err error) {
	err = b.do(ctx, "about", map[string]any{"ref": ref, "total": total}, &out)
	return out, err
}

// Press presses what the person's card showed, if the page still shows it. It
// never starts the browser: a page that is gone has nothing to press.
func (b *Browser) Press(ctx context.Context, p *pb.Press) (out Page, err error) {
	err = b.send(ctx, "press", map[string]any{"site": p.Site, "button": p.Button, "total": p.Total}, &out)
	return out, err
}

// Input is the person's own hand on the browser, as the live view sent it.
func (b *Browser) Input(ctx context.Context, in json.RawMessage) error {
	return b.do(ctx, "input", in, nil)
}

// Start has it running, for someone who wants to use it.
func (b *Browser) Start(ctx context.Context) error { return b.h.up(ctx) }

// Watch passes on pictures of the browser until stop is called. One that isn't
// taken in time is dropped for the next. It doesn't start the browser.
func (b *Browser) Watch() (pictures <-chan *pb.Screen, stop func()) {
	c := make(chan *pb.Screen, 1)
	b.h.mu.Lock()
	b.h.watchers[c] = true
	b.h.mu.Unlock()
	b.h.watch(c)
	return c, func() {
		b.h.mu.Lock()
		delete(b.h.watchers, c)
		b.h.mu.Unlock()
		b.h.watch(nil)
	}
}

// watch tells the browser whether anyone is looking. Someone new starts with
// the last picture: a page that stands still sends no other.
func (h *Hands) watch(c chan *pb.Screen) {
	h.mu.Lock()
	on, up := len(h.watchers) > 0, h.conn != nil
	if c != nil && up && h.screen != nil {
		offer(c, h.screen)
	}
	h.mu.Unlock()
	if up {
		go (&Browser{h}).send(context.Background(), "watch", map[string]bool{"on": on}, nil)
	}
}

func offer(c chan *pb.Screen, s *pb.Screen) {
	select {
	case <-c:
	default:
	}
	select {
	case c <- s:
	default:
	}
}

func (b *Browser) StopIdle(d time.Duration) { b.h.StopIdle(d) }
func (b *Browser) Stop()                    { b.h.Stop() }

// browserGateway is all that the browser's VM can reach besides the sites. What
// a page asks for itself comes as a proxy request, with a whole address, and
// never gets to it.
func (h *Hands) browserGateway() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runner.mjs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(browserJS)
	})
	mux.HandleFunc("GET /runner", h.serveRunner)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.IsAbs() || r.Header.Get("Origin") != "" {
			http.Error(w, "orchy: only https sites the person allowed can be opened", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// IsSite reports whether s can be a site a room is allowed.
func IsSite(s string) bool { return hostname.MatchString(s) }

// Within reports whether host is one of the sites, or a name under one.
func Within(sites []string, host string) bool {
	return slices.ContainsFunc(sites, func(s string) bool { return host == s || strings.HasSuffix(host, "."+s) })
}
