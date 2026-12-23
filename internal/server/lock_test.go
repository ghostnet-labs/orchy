package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// aPhone is the person's, as tailscale serve passes it on.
type aPhone struct {
	t      *testing.T
	s      *Server
	k      *key
	cookie *http.Cookie
}

func newPhone(t *testing.T) *aPhone {
	s := withPhone(t)
	s.lookOS = func(context.Context, string) (string, error) { return "iOS", nil }
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return &aPhone{t: t, s: s, k: &key{id: []byte("a key of the phone"), priv: priv, verified: 4}}
}

func (p *aPhone) headers(h http.Header) {
	h.Set("Tailscale-User-Login", owner)
	h.Set("X-Forwarded-For", "100.64.0.7")
	// It says it is a Mac, as "Request Desktop Website" has it do.
	h.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")
	if p.cookie != nil {
		h.Set("Cookie", p.cookie.Name+"="+p.cookie.Value)
	}
}

func (p *aPhone) ask(method, path, body string) (int, string) {
	r := httptest.NewRequest(method, "https://"+macName+path, strings.NewReader(body))
	p.headers(r.Header)
	w := httptest.NewRecorder()
	p.s.Handler().ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if !c.HttpOnly || !c.Secure {
			p.t.Error("its cookie can be read, or sent in the clear")
		}
		p.cookie = c
	}
	return w.Code, w.Body.String()
}

func (p *aPhone) begin(path, body string) (id, challenge string) {
	p.t.Helper()
	code, out := p.ask("POST", path, body)
	var x struct {
		ID      string
		Options struct{ Challenge string }
	}
	if json.Unmarshal([]byte(out), &x); code != 200 || x.Options.Challenge == "" {
		p.t.Fatalf("%s: %d %s", path, code, out)
	}
	return x.ID, x.Options.Challenge
}

// setUp makes its passkey, with a code from the Mac.
func (p *aPhone) setUp() {
	p.t.Helper()
	_, out := ask(p.t, p.s, "POST", "127.0.0.1:7477", "", "", "/api/phone/code", "")
	var made struct{ Code string }
	json.Unmarshal([]byte(out), &made)
	id, challenge := p.begin("/api/phone/passkey", `{"code":"`+made.Code+`"}`)
	if code, out := p.ask("POST", "/api/phone/passkey/done?id="+id, p.k.make(challenge, "https://"+macName)); code != 200 {
		p.t.Fatal(code, out)
	}
}

func (p *aPhone) unlock(k *key, origin string) int {
	p.t.Helper()
	id, challenge := p.begin("/api/phone/unlock", "")
	code, _ := p.ask("POST", "/api/phone/unlock/done?id="+id, k.sign(challenge, origin))
	return code
}

func (p *aPhone) in() bool {
	code, out := p.ask("GET", "/api/rooms", "")
	if code != 200 && (code != 401 || strings.Contains(out, "demo")) {
		p.t.Errorf("locked, it got %d %s", code, out)
	}
	return code == 200
}

func TestAPhoneIsLockedUntilFaceID(t *testing.T) {
	p := newPhone(t)
	origin := "https://" + macName
	if p.in() {
		t.Error("a phone that was never set up got in")
	}
	if p.setUp(); !p.in() {
		t.Error("setting it up took Face ID, and it is still locked")
	}
	was := p.cookie
	p.s.lockAll()
	if p.in() {
		t.Error("locked, it got in")
	}

	// Everything but what unlocking takes.
	for _, x := range []string{"GET /ws", "GET /api/browser?room=demo", "GET /api/rooms", "GET //api/rooms", "GET /api/../api/rooms", "GET /api/output?room=demo&run=x", "GET /api/files/x", "GET /api/notices", "GET /api/backup",
		"GET /mac", "GET /mac.tar.gz", "POST /api/files", "POST /api/phone/answer", "POST /api/phone/push", "POST /api/phone/forget", "POST /api/phone/here", "POST /api/mac/key", "POST /api/mac/answer", "POST /api/handover", "POST /api/restore"} {
		method, path, _ := strings.Cut(x, " ")
		if code, out := p.ask(method, path, "{}"); code != 401 && code != 307 && code != 301 {
			t.Errorf("locked, %s answered %d %s", x, code, out)
		}
	}
	if code, out := p.ask("GET", "/api/phone", ""); code != 200 || !strings.Contains(out, `"lock":"locked"`) || strings.Contains(out, `"push":"B`) {
		t.Errorf("%d %s", code, out)
	}

	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for what, bad := range map[string]func() int{
		"another key":  func() int { return p.unlock(&key{p.k.id, other, 4}, origin) },
		"no Face ID":   func() int { return p.unlock(&key{p.k.id, p.k.priv, 0}, origin) },
		"another site": func() int { return p.unlock(p.k, "https://evil.example.com") },
		// Unlocking asks for no code, so it must not let a new passkey in.
		"unlocking used to add a passkey": func() int {
			id, challenge := p.begin("/api/phone/unlock", "")
			code, _ := p.ask("POST", "/api/phone/passkey/done?id="+id, (&key{[]byte("a stranger's"), other, 4}).make(challenge, origin))
			return code
		},
	} {
		if code := bad(); code == 200 || p.in() {
			t.Errorf("%s: it opened", what)
		}
	}
	if code := p.unlock(p.k, origin); code != 200 || !p.in() {
		t.Error("Face ID didn't open it", code)
	}
	now := p.cookie
	if p.cookie = was; p.in() {
		t.Error("what it had from before it locked still opens it")
	}

	// A phone that was lost is forgotten on the Mac: that locks it at once.
	p.cookie = now
	ask(t, p.s, "POST", "127.0.0.1:7477", "", "", "/api/phone/forget", "")
	if p.in() {
		t.Error("a forgotten phone is still in")
	}
	if code, _ := p.ask("POST", "/api/phone/unlock", ""); code == 200 {
		t.Error("a forgotten phone can unlock")
	}
}

func TestWhatIsLockedGoesByWhatTailscaleSays(t *testing.T) {
	p := newPhone(t)
	for _, x := range []struct {
		os   string
		err  error
		want bool
	}{{"iOS", nil, false}, {"android", nil, false}, {"", errors.New("no answer"), false}, {"macOS", nil, true}, {"windows", nil, true}, {"linux", nil, true}} {
		p.s.osOf = nil
		p.s.lookOS = func(context.Context, string) (string, error) { return x.os, x.err }
		if got := p.in(); got != x.want {
			t.Errorf("%q %v: in is %v", x.os, x.err, got)
		}
	}
	// A computer doesn't lock because Tailscale is briefly silent.
	p.s.osOf = map[string]deviceOS{"100.64.0.7": {"macOS", time.Now().Add(-time.Hour)}}
	p.s.lookOS = func(context.Context, string) (string, error) { return "", errors.New("no answer") }
	if !p.in() {
		t.Error("a known computer was locked")
	}
}

func TestAPhoneLocksOnceItIsAway(t *testing.T) {
	p := newPhone(t)
	p.s.relock = 400 * time.Millisecond
	ts := httptest.NewServer(p.s.Handler())
	defer ts.Close()
	p.setUp()

	h := http.Header{}
	p.headers(h)
	h.Set("Origin", "https://"+macName)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?json=1", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := p.s.Room("demo")
	if _, err := r.Append(ctx, &pb.Event{ActorId: "morgan", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: "a1", Summary: "Ship?"}}}); err != nil {
		t.Fatal(err)
	}
	// Open, it approves with a tap.
	yes, _ := protojson.Marshal(&pb.ClientFrame{RequestId: "1", Frame: &pb.ClientFrame_Command{Command: approve("demo", "a1", 0, false)}})
	if err := ws.Write(ctx, websocket.MessageText, yes); err != nil {
		t.Fatal(err)
	}
	if _, out, err := ws.Read(ctx); err != nil || !strings.Contains(string(out), `"ok":true`) {
		t.Fatalf("an open phone couldn't approve: %s %v", out, err)
	}

	// On the screen it stays open for longer than that. Only the page saying so
	// counts, as others of its requests go on when it is out of sight.
	for range 8 {
		time.Sleep(100 * time.Millisecond)
		if code, _ := p.ask("POST", "/api/phone/here", ""); code != 200 {
			t.Fatal("it locked while it was on the screen")
		}
	}
	for end := time.Now().Add(3 * time.Second); p.in(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it never locked")
		}
	}
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Error("what it had open stayed open")
	}
	if code, _ := p.ask("POST", "/api/phone/here", ""); code != 401 {
		t.Error("it opened again by saying it is there")
	}
}
