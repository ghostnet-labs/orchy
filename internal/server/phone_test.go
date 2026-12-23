package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

const (
	macName = "studio.tail1234.ts.net"
	owner   = "pat@example.com"
)

// ask sends a request the way it arrives: straight from this Mac, or through
// tailscale serve with who it is from.
func ask(t *testing.T, s *Server, method, host, login, origin, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	r.Host = host
	if login != "" {
		r.Header.Set("Tailscale-User-Login", login)
		r.Header.Set("X-Forwarded-For", "100.64.0.7")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func withPhone(t *testing.T) *Server {
	t.Helper()
	s, _ := start(t)
	s.lookOS = func(context.Context, string) (string, error) { return "macOS", nil } // another computer
	if code, out := ask(t, s, "POST", "127.0.0.1:7477", "", "", "/api/phone/on", `{"host":"`+macName+`","login":"`+owner+`"}`); code != 200 {
		t.Fatal(code, out)
	}
	return s
}

func TestOnlyTheOwnersDevicesGetIn(t *testing.T) {
	s, _ := start(t)
	if code, _ := ask(t, s, "GET", macName, owner, "", "/api/rooms", ""); code != 403 {
		t.Error("let in while phone access is off")
	}
	s = withPhone(t)
	for _, c := range []struct {
		what, method, host, login, origin, path string
		want                                    int
	}{
		{"the Mac", "GET", "127.0.0.1:7477", "", "", "/api/rooms", 200},
		{"another computer", "GET", macName, owner, "", "/api/rooms", 200},
		{"another computer, passed on as localhost", "GET", "127.0.0.1:7477", owner, "", "/api/rooms", 200},
		{"someone else on the network", "GET", macName, "eve@example.com", "", "/api/rooms", 403},
		{"someone else, passed on as localhost", "GET", "127.0.0.1:7477", "eve@example.com", "", "/api/rooms", 403},
		{"a device without a login", "GET", macName, "", "", "/api/rooms", 403},
		{"another name", "GET", "evil.example.com", "", "", "/api/rooms", 403},
		{"another name, claiming the owner", "GET", "evil.example.com", owner, "", "/api/rooms", 403},
		{"another site, through the Mac's browser", "POST", "127.0.0.1:7477", "", "https://evil.example.com", "/api/phone/code", 403},
		{"the phone making itself a code", "POST", macName, owner, "https://" + macName, "/api/phone/code", 403},
		{"the phone turning itself on", "POST", macName, owner, "https://" + macName, "/api/phone/on", 403},
		{"the Mac's own page", "POST", "127.0.0.1:7477", "", "http://127.0.0.1:7477", "/api/phone/code", 200},
	} {
		if got, out := ask(t, s, c.method, c.host, c.login, c.origin, c.path, "{}"); got != c.want {
			t.Errorf("%s: %d, want %d: %s", c.what, got, c.want, out)
		}
	}
}

func TestOnlyApprovingFromAwayTakesMore(t *testing.T) {
	approve := &pb.Command{Action: &pb.Command_AnswerApproval{AnswerApproval: &pb.AnswerApproval{Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE}}}
	choose := &pb.Command{Action: &pb.Command_AnswerApproval{AnswerApproval: &pb.AnswerApproval{Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION}}}
	hold := &pb.Command{Action: &pb.Command_AnswerApproval{AnswerApproval: &pb.AnswerApproval{Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD}}}
	repeat := func(x *pb.RepeatSet) *pb.Command {
		return &pb.Command{Action: &pb.Command_SetRepeat{SetRepeat: &pb.SetRepeat{Repeat: x}}}
	}
	ahead := func(off bool) *pb.Command {
		return &pb.Command{Action: &pb.Command_ApproveAhead{ApproveAhead: &pb.ApproveAhead{Off: off}}}
	}
	for _, no := range []*pb.Command{approve, choose, ahead(false), repeat(&pb.RepeatSet{OpenPr: true}), {Action: &pb.Command_AnswerApproval{}}} {
		if fromAway(no, "") == "" {
			t.Errorf("%v was allowed without a passkey", no)
		}
	}
	// A phone that Face ID opened may approve, though never in advance.
	for c, want := range map[*pb.Command]bool{approve: true, choose: true, ahead(false): false, repeat(&pb.RepeatSet{OpenPr: true}): false} {
		if got := fromAway(c, "open") == ""; got != want {
			t.Errorf("%v on an open phone: %v", c, got)
		}
	}
	for _, yes := range []*pb.Command{hold, ahead(true), repeat(&pb.RepeatSet{}), repeat(&pb.RepeatSet{OpenPr: true, Off: true}), say("hi").GetCommand(), {Action: &pb.Command_PauseAll{}}, {Action: &pb.Command_UpdateRoomSettings{}}, {Action: &pb.Command_SetDailyCap{}}} {
		if why := fromAway(yes, ""); why != "" {
			t.Errorf("%T: %s", yes.Action, why)
		}
	}
}

// key stands in for the phone's passkey.
type key struct {
	id       []byte
	priv     *ecdsa.PrivateKey
	verified byte // 4 once Face ID has said yes
}

var b64 = base64.RawURLEncoding.EncodeToString

func (k *key) authData(more []byte, flags byte) []byte {
	rp := sha256.Sum256([]byte(macName))
	return append(append(rp[:], flags|1|k.verified, 0, 0, 0, 0), more...)
}

func clientData(kind, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": "webauthn." + kind, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

func (k *key) make(challenge, origin string) string {
	pub := k.priv.PublicKey
	x, y := pub.X.FillBytes(make([]byte, 32)), pub.Y.FillBytes(make([]byte, 32))
	cose, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	more := append(make([]byte, 16), 0, 0)
	binary.BigEndian.PutUint16(more[16:], uint16(len(k.id)))
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(append(append(more, k.id...), cose...), 0x40)})
	b, _ := json.Marshal(map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64(clientData("create", challenge, origin)), "attestationObject": b64(att)}})
	return string(b)
}

func (k *key) sign(challenge, origin string) string {
	auth, cd := k.authData(nil, 0), clientData("get", challenge, origin)
	hash := sha256.Sum256(cd)
	all := sha256.Sum256(append(append([]byte{}, auth...), hash[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, k.priv, all[:])
	b, _ := json.Marshal(map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64(cd), "authenticatorData": b64(auth), "signature": b64(sig), "userHandle": b64([]byte("orchy-person"))}})
	return string(b)
}

func TestApprovingFromAnotherComputerTakesItsKey(t *testing.T) {
	s := withPhone(t)
	ctx := context.Background()
	r, _ := s.Room("demo")
	for _, id := range []string{"a1", "a2"} {
		if _, err := r.Append(ctx, &pb.Event{ActorId: "morgan", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: id, Summary: "Ship?"}}}); err != nil {
			t.Fatal(err)
		}
	}
	origin := "https://" + macName
	phone := func(path, body string) (int, string) { return ask(t, s, "POST", macName, owner, origin, path, body) }
	begin := func(path, body string) (id, challenge string) {
		t.Helper()
		code, out := phone(path, body)
		var x struct {
			ID      string
			Options struct{ Challenge string }
		}
		if json.Unmarshal([]byte(out), &x); code != 200 || x.Options.Challenge == "" {
			t.Fatalf("%s: %d %s", path, code, out)
		}
		return x.ID, x.Options.Challenge
	}
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	k := &key{id: []byte("a key of the phone"), priv: priv, verified: 4}

	if code, _ := phone("/api/phone/passkey", `{"code":"000000"}`); code == 200 {
		t.Fatal("a passkey without a code from the Mac")
	}
	_, out := ask(t, s, "POST", "127.0.0.1:7477", "", "", "/api/phone/code", "")
	var made struct{ Code string }
	json.Unmarshal([]byte(out), &made)
	id, challenge := begin("/api/phone/passkey", `{"code":"`+made.Code+`"}`)
	if code, out := phone("/api/phone/passkey/done?id="+id, k.make(challenge, origin)); code != 200 {
		t.Fatal(code, out)
	}
	if code, _ := phone("/api/phone/passkey", `{"code":"`+made.Code+`"}`); code == 200 {
		t.Error("the code worked twice")
	}

	answered := func(id string) bool {
		evs, _ := r.Since(ctx, 0, -1)
		for _, ev := range evs {
			if ev.GetApprovalAnswered().GetApprovalId() == id {
				return true
			}
		}
		return false
	}
	try := func(what, approval string, sign func(challenge string) string, want bool) {
		t.Helper()
		id, challenge := begin("/api/phone/answer", `{"room":"demo","approval":"`+approval+`"}`)
		code, out := phone("/api/phone/answer/done?id="+id, sign(challenge))
		if (code == 200) != want || answered(approval) != want {
			t.Errorf("%s: %d %s, answered %v", what, code, out, answered(approval))
		}
		if again, _ := phone("/api/phone/answer/done?id="+id, sign(challenge)); again == 200 {
			t.Errorf("%s: it worked twice", what)
		}
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	try("another key", "a1", func(c string) string { return (&key{k.id, other, 4}).sign(c, origin) }, false)
	try("no Face ID", "a1", func(c string) string { return (&key{k.id, priv, 0}).sign(c, origin) }, false)
	try("another site", "a1", func(c string) string { return k.sign(c, "https://evil.example.com") }, false)
	try("an old signature", "a1", func(string) string { return k.sign(b64([]byte("not this one at all, not this one")), origin) }, false)
	try("the owner", "a1", func(c string) string { return k.sign(c, origin) }, true)
	if answered("a2") {
		t.Error("it answered the other one too")
	}
	if code, _ := ask(t, s, "POST", "127.0.0.1:7477", "", "", "/api/phone/forget", ""); code != 200 {
		t.Error("the phone couldn't be forgotten")
	}
	if code, _ := phone("/api/phone/answer", `{"room":"demo","approval":"a2"}`); code == 200 {
		t.Error("a forgotten phone can still approve")
	}
}

type pushes struct {
	status int
	sent   []*http.Request
}

func (p *pushes) Do(r *http.Request) (*http.Response, error) {
	p.sent = append(p.sent, r)
	return &http.Response{StatusCode: p.status, Body: io.NopCloser(bytes.NewReader(nil))}, nil
}

func TestNotificationsGoToThePhoneUntilItTurnsThemOff(t *testing.T) {
	s := withPhone(t)
	p := &pushes{status: 201}
	s.pushClient = p
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := priv.PublicKey.ECDH()
	sub := `{"endpoint":"https://web.push.apple.com/abc","keys":{"auth":"` + b64(make([]byte, 16)) + `","p256dh":"` + b64(pub.Bytes()) + `"}}`
	for range 2 { // subscribing again is the same phone
		if code, out := ask(t, s, "POST", macName, owner, "https://"+macName, "/api/phone/push", sub); code != 200 {
			t.Fatal(code, out)
		}
	}
	if err := s.Push(t.Context(), "demo", "demo needs you", "Open the pull request?"); err != nil || len(p.sent) != 1 || p.sent[0].URL.Host != "web.push.apple.com" {
		t.Fatalf("%d sent, %v", len(p.sent), err)
	}
	if b, _ := io.ReadAll(p.sent[0].Body); bytes.Contains(b, []byte("pull request")) {
		t.Error("it went out readable")
	}
	p.status = 410
	s.Push(t.Context(), "demo", "x", "y")
	s.Push(t.Context(), "demo", "x", "y")
	if len(p.sent) != 2 {
		t.Errorf("%d sent after the phone turned them off", len(p.sent))
	}
}
