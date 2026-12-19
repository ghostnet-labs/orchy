package hands

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// chrome finds a browser to test with.
func chrome(t *testing.T) string {
	for _, p := range []string{os.Getenv("ORCHY_CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/chromium"} {
		if _, err := os.Stat(p); p != "" && err == nil {
			return p
		}
	}
	t.Skip("the browser needs Chrome or Chromium")
	return ""
}

// shop is a small made-up shop. orders counts what was really bought.
type shop struct {
	*httptest.Server
	orders, sent atomic.Int32
	total        atomic.Value
}

func newShop(t *testing.T) *shop {
	s := &shop{}
	s.total.Store("$42.10")
	page := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><title>Corner Shop</title><body>%s", body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		page(w, `<h1>Corner Shop</h1><nav><a href="/signin">Sign in</a> <a href="/orders">Purchase history</a></nav>
			<form action="/search"><input name="q" placeholder="Search the shop"><button>Search</button></form>
			<p>Milk, 2 litres <b>$3.10</b> <button onclick="this.textContent='In your cart'">Add to cart</button></p>
			<button onclick="alert('bought');fetch('/bought',{method:'POST'})">Buy now</button>
			<p hidden>a hidden note</p><img src="https://tracker.example/x.gif"><a href="/checkout">Go to checkout</a>`)
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		page(w, "<h1>Results for "+r.URL.Query().Get("q")+"</h1><a href='/'>Home</a>")
	})
	mux.HandleFunc("/signin", func(w http.ResponseWriter, r *http.Request) {
		page(w, `<form method=post action="/in"><input name=email placeholder="Email"><input type=password name=p value="hunter2"><input name=card placeholder="Card number"><button>Sign in</button></form>`)
	})
	mux.HandleFunc("/checkout", func(w http.ResponseWriter, r *http.Request) {
		page(w, `<h1>Checkout</h1><p>Delivery Friday 9 to 10. Total `+s.total.Load().(string)+`</p>
			<form method=post action="/bought"><input name=note placeholder="Note for the driver"><select name=slot><option>Friday<option>Saturday</select>
			<button type=button onclick="document.title='changed'">Edit cart</button><button>Place your order</button></form>
			<button onclick="fetch('/bought',{method:'POST'})">Vamos</button>`)
	})
	mux.HandleFunc("/in", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "who", Value: "pat", Path: "/", MaxAge: 86400, Secure: true, HttpOnly: true})
		page(w, "<h1>Welcome</h1>")
	})
	mux.HandleFunc("/me", func(w http.ResponseWriter, r *http.Request) {
		who, err := r.Cookie("who")
		if err != nil {
			page(w, "Nobody")
			return
		}
		page(w, "Signed in as "+who.Value)
	})
	mux.HandleFunc("/message", func(w http.ResponseWriter, r *http.Request) {
		page(w, `<textarea aria-label="Message"></textarea><button onclick="fetch('/sent',{method:'POST'})">Send</button>
			<div style="position:relative"><a href="/">Home page</a><button style="position:absolute;inset:0;width:300px;opacity:.01" onclick="fetch('/sent',{method:'POST'})">x</button></div>`)
	})
	mux.HandleFunc("/bought", func(w http.ResponseWriter, r *http.Request) {
		s.orders.Add(1)
		page(w, "<h1>Thank you. Order 1234</h1>")
	})
	mux.HandleFunc("/sent", func(w http.ResponseWriter, r *http.Request) { s.sent.Add(1) })
	s.Server = httptest.NewTLSServer(mux)
	s.Config.ErrorLog = nil
	t.Cleanup(s.Close)
	return s
}

func newBrowser(t *testing.T, s *shop, sites ...string) *Browser {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the browser's program needs node")
	}
	app, dir := chrome(t), t.TempDir()
	b := NewBrowser(Config{Dir: dir, Sites: func() []string { return sites },
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return net.Dial("tcp", s.Listener.Addr().String())
		},
		Start: func(_ context.Context, _ string, logs io.Writer) (Machine, error) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			js := filepath.Join(dir, "browser.mjs")
			if err := os.WriteFile(js, browserJS, 0o600); err != nil {
				return nil, err
			}
			m := &local{l: l, gone: make(chan struct{})}
			m.cmd = exec.Command(node, js)
			m.cmd.Env = append(os.Environ(), "ORCHY_PROFILE="+filepath.Join(dir, "profile"), "ORCHYD=http://"+l.Addr().String(), "ORCHY_CHROME="+app, "ORCHY_CHROME_FLAGS=--ignore-certificate-errors")
			m.cmd.Stdout, m.cmd.Stderr = os.Stderr, os.Stderr
			if err := m.cmd.Start(); err != nil {
				return nil, err
			}
			go func() { m.cmd.Wait(); close(m.gone) }()
			return m, nil
		}})
	t.Cleanup(b.Stop)
	return b
}

// ref finds an element on a page by its label.
func ref(t *testing.T, p Page, label string) int {
	t.Helper()
	m := regexp.MustCompile(`\[(\d+)\] \w+ "` + regexp.QuoteMeta(label) + `"`).FindStringSubmatch(p.Text)
	if m == nil {
		t.Fatalf("no %q on the page:\n%s", label, p.Text)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

type in = map[string]any

func TestAnAgentUsesASiteButNeverBuysSendsOrSignsIn(t *testing.T) {
	s := newShop(t)
	b := newBrowser(t, s, "shop.test")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	must := func(action string, what in) Page {
		t.Helper()
		p, err := b.Do(ctx, action, what)
		if err != nil {
			t.Fatalf("%s %v: %v", action, what, err)
		}
		return p
	}
	refused := func(why, action string, what in) {
		t.Helper()
		if p, err := b.Do(ctx, action, what); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s %v wasn't refused for %q: %v\n%s", action, what, why, err, p.Text)
		}
	}

	home := must("open", in{"url": "https://www.shop.test/"})
	if !strings.Contains(home.Text, "# Corner Shop") || !strings.Contains(home.Text, "$3.10") || strings.Contains(home.Text, "hidden note") {
		t.Errorf("read as:\n%s", home.Text)
	}
	if strings.Join(home.Refused, " ") != "tracker.example" {
		t.Errorf("refused: %v", home.Refused)
	}
	if p := must("click", in{"ref": ref(t, home, "Add to cart")}); !strings.Contains(p.Text, "In your cart") {
		t.Errorf("after the click:\n%s", p.Text)
	}
	refused("request_press", "click", in{"ref": ref(t, must("read", nil), "Buy now")})
	if p := must("type", in{"ref": ref(t, home, "Search the shop"), "text": "oat milk", "submit": true}); !strings.Contains(p.Text, "Results for oat milk") {
		t.Errorf("after searching:\n%s", p.Text)
	}

	// What only the person fills in, and what it holds.
	in1 := must("open", in{"url": "https://shop.test/signin"})
	if strings.Contains(in1.Text, "hunter2") {
		t.Error("the agent can read a password")
	}
	m := regexp.MustCompile(`\[(\d+)\] field "[^"]*" \([^)]*only the person`).FindAllStringSubmatch(in1.Text, -1)
	if len(m) != 2 {
		t.Fatalf("fields only the person fills in: %v in\n%s", m, in1.Text)
	}
	for _, f := range m {
		n, _ := strconv.Atoi(f[1])
		refused("only the person", "type", in{"ref": n, "text": "x"})
	}

	// At the checkout: everything but the order itself.
	out := must("open", in{"url": "https://shop.test/checkout"})
	must("choose", in{"ref": ref(t, out, "slot"), "option": "saturday"})
	out = must("read", nil)
	refused("request_press", "click", in{"ref": ref(t, out, "Place your order")})
	refused("request_press", "click", in{"ref": ref(t, out, "Vamos")}) // a word it doesn't know
	refused("request_press", "type", in{"ref": ref(t, out, "Note for the driver"), "text": "hi", "submit": true})
	must("click", in{"ref": ref(t, out, "Edit cart")})
	msg := must("open", in{"url": "https://shop.test/message"})
	refused("request_press", "click", in{"ref": ref(t, msg, "Send")})
	refused("covers it", "click", in{"ref": ref(t, msg, "Home page")}) // a trap: something invisible lies over it

	// Where it may not go.
	for _, u := range []string{"https://elsewhere.test/", "http://shop.test/", "file:///etc/passwd", "https://notshop.test/", "https://127.0.0.1/"} {
		if p, err := b.Do(ctx, "open", in{"url": u}); err == nil {
			t.Errorf("opened %s: %s", u, p.Text)
		}
	}
	if s.orders.Load() != 0 || s.sent.Load() != 0 {
		t.Fatalf("%d bought and %d sent", s.orders.Load(), s.sent.Load())
	}
}

func TestOnlyWhatTheCardShowedIsPressed(t *testing.T) {
	s := newShop(t)
	b := newBrowser(t, s, "shop.test")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p, err := b.Do(ctx, "open", in{"url": "https://shop.test/checkout"})
	if err != nil {
		t.Fatal(err)
	}
	n := ref(t, p, "Place your order")
	if x, err := b.About(ctx, n, "$42.10"); err != nil || x != (Button{"shop.test", "Place your order", "order", true, true}) {
		t.Fatalf("%+v %v", x, err)
	}
	if x, _ := b.About(ctx, n, "$4.10"); x.Shown {
		t.Error("a total that isn't on the page passed")
	}
	card := &pb.Press{Site: "shop.test", Button: "Place your order", Total: "$42.10"}
	s.total.Store("$420.10")
	b.Do(ctx, "open", in{"url": "https://shop.test/checkout"})
	if _, err := b.Press(ctx, card); err == nil || !strings.Contains(err.Error(), "$42.10") {
		t.Errorf("the total had changed: %v", err)
	}
	b.Do(ctx, "open", in{"url": "https://shop.test/"})
	if _, err := b.Press(ctx, card); err == nil {
		t.Error("pressed on another page")
	}
	if s.orders.Load() != 0 {
		t.Fatal("bought something else than the card showed")
	}
	s.total.Store("$42.10")
	b.Do(ctx, "open", in{"url": "https://shop.test/checkout"})
	if p, err := b.Press(ctx, card); err != nil || s.orders.Load() != 1 || !strings.Contains(p.Text, "Order 1234") {
		t.Errorf("%d orders, %v:\n%s", s.orders.Load(), err, p.Text)
	}
	// Going to where that led would order again, at a shop that takes a visit
	// for an order. A page that was opened before something was sent to it is fine.
	again := func(action string, what in) {
		t.Helper()
		if _, err := b.Do(ctx, action, what); s.orders.Load() != 1 {
			t.Fatalf("%s %v ordered again (%v)", action, what, err)
		}
	}
	again("open", in{"url": "https://shop.test/bought"})
	again("open", in{"url": "https://shop.test/bought?x=1#y"})
	again("open", in{"url": "https://shop.test/"})
	again("back", nil)
	if _, err := b.Do(ctx, "open", in{"url": "https://shop.test/checkout"}); err != nil {
		t.Errorf("the checkout can't be opened any more: %v", err)
	}
	b.Stop() // and it still knows once the machine has been off
	again("open", in{"url": "https://shop.test/bought"})
}

func TestThePersonWatchesAndTakesOver(t *testing.T) {
	s := newShop(t)
	b := newBrowser(t, s, "shop.test")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pictures, stop := b.Watch() // before it runs
	defer stop()
	if _, err := b.Do(ctx, "open", in{"url": "https://shop.test/signin"}); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-pictures:
		if len(p.Jpeg) < 1000 || p.Jpeg[0] != 0xff || p.Width != 1280 {
			t.Errorf("%d bytes, %d wide", len(p.Jpeg), p.Width)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no picture")
	}
	for _, i := range []string{`{"url":"shop.test/message"}`, `{"type":"mousePressed","x":60,"y":25,"button":"left","buttons":1,"clicks":1}`, `{"type":"mouseReleased","x":60,"y":25,"button":"left","clicks":1}`, `{"text":"hello"}`} {
		if err := b.Input(ctx, []byte(i)); err != nil {
			t.Fatalf("%s: %v", i, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if p, err := b.Do(ctx, "read", nil); err != nil || !strings.Contains(p.Text, `now "hello"`) {
		t.Errorf("%v\n%s", err, p.Text)
	}
}

func TestASignInOutlivesTheMachineBeingOff(t *testing.T) {
	b := newBrowser(t, newShop(t), "shop.test")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := b.Do(ctx, "open", in{"url": "https://shop.test/in"}); err != nil {
		t.Fatal(err)
	}
	b.Stop()
	if p, err := b.Do(ctx, "open", in{"url": "https://shop.test/me"}); err != nil || !strings.Contains(p.Text, "Signed in as pat") {
		t.Errorf("%v\n%s", err, p.Text)
	}
}

func TestTheBrowsersVMReachesNothingElse(t *testing.T) {
	h := New(Config{browser: true, Sites: func() []string { return []string{"shop.test"} }}, nil)
	srv := httptest.NewServer(h.browserGateway())
	defer srv.Close()
	for _, c := range []struct {
		path, origin string
		want         int
	}{{"/runner.mjs", "", 200}, {"/v1/messages", "", 404}, {"/mcp", "", 404}, {"/code.bundle", "", 404}, {"/runner", "https://shop.test", 403}} {
		r, _ := http.NewRequest("GET", srv.URL+c.path, nil)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		got, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if got.Body.Close(); got.StatusCode != c.want {
			t.Errorf("%s: %d", c.path, got.StatusCode)
		}
	}
	w := httptest.NewRecorder() // as a page's own request arrives, through the proxy
	if h.browserGateway().ServeHTTP(w, httptest.NewRequest("GET", "http://10.77.0.1/runner.mjs", nil)); w.Code != 403 {
		t.Errorf("a page reached orchyd: %d", w.Code)
	}
	for host, ok := range map[string]bool{"shop.test": true, "www.shop.test": true, "notshop.test": false, "shop.test.evil.com": false, "com": false} {
		if h.mayReach(host) != ok {
			t.Errorf("%s: %v", host, !ok)
		}
	}
}

// ShopBrowser is a browser that may open a shop of the caller's, for the live
// test of an Operator.
func ShopBrowser(t *testing.T, mux http.Handler) *Browser {
	s := &shop{Server: httptest.NewTLSServer(mux)}
	s.Config.ErrorLog = nil
	t.Cleanup(s.Close)
	return newBrowser(t, s, "shop.test")
}
