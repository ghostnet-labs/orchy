package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestApprovingInAnotherMacsTerminal(t *testing.T) {
	s := withPhone(t)
	ctx := context.Background()
	r, _ := s.Room("demo")
	for _, id := range []string{"a1", "a2"} {
		if _, err := r.Append(ctx, &pb.Event{ActorId: "morgan", Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{ApprovalId: id, Summary: "Ship " + id + "?", Options: []string{"Ship it", "Wait"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	mac := func(path string, body any) (int, map[string]string) {
		b, _ := json.Marshal(body)
		code, out := ask(t, s, "POST", macName, owner, "", path, string(b))
		x := map[string]string{}
		json.Unmarshal([]byte(out), &x)
		x["said"] = out
		return code, x
	}
	type m = map[string]any
	newKey := func() (*ecdsa.PrivateKey, []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		pub, _ := k.PublicKey.Bytes()
		return k, pub
	}
	k, pub := newKey()
	if code, _ := mac("/api/mac/key", m{"code": "000000", "public": pub}); code == 200 {
		t.Fatal("a key without a code from the Mac")
	}
	_, out := ask(t, s, "POST", "127.0.0.1:7477", "", "", "/api/phone/code", "")
	var made struct{ Code string }
	json.Unmarshal([]byte(out), &made)
	code, x := mac("/api/mac/key", m{"code": made.Code, "public": pub})
	if code != 200 {
		t.Fatal(x)
	}
	id := x["id"]
	answered := func() (got []string) {
		evs, _ := r.Since(ctx, 0, -1)
		for _, ev := range evs {
			if a := ev.GetApprovalAnswered(); a != nil {
				got = append(got, a.ApprovalId)
			}
		}
		return got
	}
	sign := func(k *ecdsa.PrivateKey, text string) []byte {
		sum := sha256.Sum256([]byte(text))
		sig, _ := ecdsa.SignASN1(rand.Reader, k, sum[:])
		return sig
	}
	other, _ := newKey()
	for _, c := range []struct {
		what, key, path string
		sig             func(challenge string) []byte
		ok              bool
	}{
		{"another key", id, "/api/mac/answer/done", func(c string) []byte { return sign(other, signedFor+c) }, false},
		{"a Mac that isn't linked", "x", "/api/mac/answer/done", func(c string) []byte { return sign(k, signedFor+c) }, false},
		{"an old signature", id, "/api/mac/answer/done", func(string) []byte { return sign(k, signedFor+"old") }, false},
		{"a signature for something else", id, "/api/mac/answer/done", func(c string) []byte { return sign(k, c) }, false},
		{"none, by the passkeys' way", id, "/api/phone/answer/done", func(string) []byte { return nil }, false},
		{"the owner", id, "/api/mac/answer/done", func(c string) []byte { return sign(k, signedFor+c) }, true},
	} {
		code, x := mac("/api/mac/answer", m{"room": "demo", "approval": "a1"})
		if code != 200 || !strings.Contains(x["what"], "Ship it") || !strings.Contains(x["what"], "Ship a1?") {
			t.Fatalf("%s: %d %v", c.what, code, x)
		}
		done := m{"key": c.key, "signature": c.sig(x["challenge"])}
		if code, y := mac(c.path+"?id="+x["id"], done); (code == 200) != c.ok || (len(answered()) == 1) != c.ok {
			t.Errorf("%s: %d %v, answered %v", c.what, code, y, answered())
		}
		if code, _ := mac(c.path+"?id="+x["id"], done); code == 200 {
			t.Errorf("%s: it worked twice", c.what)
		}
	}
	if got := answered(); len(got) != 1 || got[0] != "a1" {
		t.Errorf("answered %v", got)
	}
	if code, x := mac("/api/mac/answer", m{"room": "demo", "approval": "a1"}); code == 200 {
		t.Errorf("a card that was answered: %v", x)
	}
	_, x = mac("/api/mac/answer", m{"room": "demo", "approval": "a2", "option": 1, "choose": true})
	if !strings.Contains(x["what"], "Wait") {
		t.Errorf("the other option: %v", x)
	}
	ask(t, s, "POST", "127.0.0.1:7477", "", "", "/api/phone/forget", "")
	if code, _ := mac("/api/mac/answer/done?id="+x["id"], m{"key": id, "signature": sign(k, signedFor+x["challenge"])}); code == 200 {
		t.Error("a forgotten Mac can still approve")
	}
}
