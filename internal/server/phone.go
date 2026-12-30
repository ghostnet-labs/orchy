package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// The person's phone and other computers. They reach orchyd through `tailscale
// serve`, which runs on this Mac, takes connections from the person's own
// network only, and says who each is from. They may do what can be done here,
// but approving on another computer takes Touch ID, and a phone takes Face ID to
// open at all (lock.go), with a passkey that was made with a code shown on this Mac.

// phone is what is kept of it, in phone.json.
type phone struct {
	Host     string                 `json:"host"`  // the Mac's name on the network; "" while it is off
	Login    string                 `json:"login"` // whose devices may come in
	Public   string                 `json:"push_public"`
	Private  string                 `json:"push_private"`
	Subs     []webpush.Subscription `json:"push_to"`
	Passkeys []webauthn.Credential  `json:"passkeys"`
	Macs     []macKey               `json:"macs"`
}

func (phone) WebAuthnID() []byte                           { return []byte("orchy-person") }
func (phone) WebAuthnName() string                         { return "orchy" }
func (phone) WebAuthnDisplayName() string                  { return "orchy" }
func (p phone) WebAuthnCredentials() []webauthn.Credential { return p.Passkeys }

// ceremony is a passkey being made or used.
type ceremony struct {
	kind      string // what it is for; it is no good for anything else
	session   webauthn.SessionData
	challenge string      // what a Mac's own key signs instead of a passkey
	answer    *pb.Command // what it approves, if it is being used
	until     time.Time
}

const (
	codeFor   = 5 * time.Minute
	codeTries = 5
)

func (s *Server) phoneFile() string { return filepath.Join(s.dataDir, "phone.json") }

// loadPhone reads it; the caller holds phoneMu.
func (s *Server) loadPhone() (p phone, err error) {
	b, err := os.ReadFile(s.phoneFile())
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

// changePhone edits what is kept.
func (s *Server) changePhone(edit func(*phone) error) error {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	p, err := s.loadPhone()
	if err != nil {
		return err
	}
	if err := edit(&p); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.phoneFile() + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.phoneFile())
}

func (s *Server) phone() (phone, error) {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	return s.loadPhone()
}

type fromPhone struct{}

// away is a request from another of the person's devices: lock is "locked" or
// "open" on a phone, and "" on a computer, which has none.
type away struct{ lock string }

func isPhone(ctx context.Context) bool { return ctx.Value(fromPhone{}) != nil }

func lockOf(ctx context.Context) string {
	a, _ := ctx.Value(fromPhone{}).(away)
	return a.lock
}

// onlyMine lets in this machine, and the person's own devices on their network.
// Any other Host is refused, so a web page can't reach orchyd through DNS
// rebinding, and so is a page of another site that sends something.
func (s *Server) onlyMine(next *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		local := host == "localhost" || (ip != nil && ip.IsLoopback())
		// serve sets these and drops any a device sent, so they tell the two apart
		// even if it passes another Host on.
		login := r.Header.Get("Tailscale-User-Login")
		if !local || login != "" || r.Header.Get("X-Forwarded-For") != "" {
			p, err := s.phone()
			if err != nil || p.Host == "" || login == "" || !strings.EqualFold(login, p.Login) || (!local && !strings.EqualFold(r.Host, p.Host)) {
				http.Error(w, "orchyd answers only on this machine, and to its owner's devices", http.StatusForbidden)
				return
			}
			from, ctx := away{}, r.Context()
			if s.locks(r) {
				from.lock = "locked"
				if o := s.opened(r); o != nil {
					from.lock = "open"
					// What it has open ends when it locks.
					c, cancel := context.WithCancel(ctx)
					defer cancel()
					defer context.AfterFunc(o.ctx, cancel)()
					ctx = c
				} else if _, pattern := next.Handler(r); !slices.Contains(whileLocked, pattern) {
					http.Error(w, "orchy is locked on this phone", http.StatusUnauthorized)
					return
				}
			}
			r = r.WithContext(context.WithValue(ctx, fromPhone{}, from))
		}
		if o := r.Header.Get("Origin"); r.Method != http.MethodGet && o != "" && o != "http://"+r.Host && o != "https://"+r.Host {
			http.Error(w, "another site can't do that", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromAway reports why a command can't be given from another device, or "". The
// person's devices may all do the same, but approving takes a passkey: each time
// on a computer, and once to open a phone.
func fromAway(c *pb.Command, lock string) string {
	if x := c.GetSetRepeat().GetRepeat(); (x.GetOpenPr() && !x.GetOff()) || (c.GetApproveAhead() != nil && !c.GetApproveAhead().Off) {
		return "pull requests can be approved in advance only on the Mac orchy runs on"
	}
	if a, ok := c.Action.(*pb.Command_AnswerApproval); ok && lock != "open" {
		if x := a.AnswerApproval.GetAnswer(); x != pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD && x != pb.ApprovalAnswer_APPROVAL_ANSWER_ASK_WHY {
			return "approving from another computer takes Touch ID or a passkey"
		}
	}
	return ""
}

// webAuthn is set up for the name the phone knows the Mac by.
func webAuthnFor(p phone) (*webauthn.WebAuthn, error) {
	if p.Host == "" {
		return nil, errors.New("phone access is off")
	}
	name, _, err := net.SplitHostPort(p.Host)
	origin := "https://" + p.Host
	if err != nil {
		name = p.Host
	}
	if name == "localhost" { // in tests
		origin = "http://" + p.Host
	}
	return webauthn.New(&webauthn.Config{RPID: name, RPDisplayName: "orchy", RPOrigins: []string{origin}})
}

// keep remembers a ceremony until the phone comes back with its answer.
func (s *Server) keep(c ceremony) string {
	id := ulid.Make().String()
	c.until = time.Now().Add(2 * time.Minute)
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	if s.ceremonies == nil {
		s.ceremonies = map[string]ceremony{}
	}
	for k, x := range s.ceremonies {
		if time.Now().After(x.until) {
			delete(s.ceremonies, k)
		}
	}
	s.ceremonies[id] = c
	return id
}

// take gives a ceremony back, once, for what it was started for.
func (s *Server) take(id, kind string) (ceremony, error) {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	c, ok := s.ceremonies[id]
	delete(s.ceremonies, id)
	if !ok || time.Now().After(c.until) {
		return c, errors.New("that took too long; try again")
	}
	if c.kind != kind {
		return ceremony{}, errors.New("start again")
	}
	return c, nil
}

// newCode makes the code that lets one phone add its passkey.
func (s *Server) newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	s.code, s.codeUntil, s.codeLeft = fmt.Sprintf("%06d", n), time.Now().Add(codeFor), codeTries
	return s.code, nil
}

func (s *Server) useCode(code string) error {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	if s.code == "" || time.Now().After(s.codeUntil) || s.codeLeft <= 0 {
		return errors.New("there is no code to use; make one in orchy settings on the Mac orchy runs on")
	}
	s.codeLeft--
	if strings.ReplaceAll(code, " ", "") != s.code {
		return errors.New("that isn't the code")
	}
	s.code = ""
	return nil
}

// letIn opens orchy to the devices of one login on the person's network, where
// this Mac has a name.
func (s *Server) letIn(host, login string) error {
	return s.changePhone(func(p *phone) (err error) {
		if p.Host != host { // a passkey belongs to one name
			p.Passkeys, p.Subs, p.Macs = nil, nil, nil
		}
		p.Host, p.Login = host, login
		if p.Private == "" {
			p.Private, p.Public, err = webpush.GenerateVAPIDKeys()
		}
		return err
	})
}

func (s *Server) phoneRoutes(mux *http.ServeMux) {
	// post registers a handler that reads a JSON body and answers with one.
	// where says who may call it: the Mac, the phone, or both.
	post := func(path, where string, do func(r *http.Request, body []byte) (any, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if (where == "mac") == isPhone(r.Context()) && where != "both" {
				http.Error(w, "that is done on the other device", http.StatusForbidden)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err == nil {
				var out any
				if out, err = do(r, body); err == nil {
					if u, ok := out.(unlocked); ok {
						http.SetCookie(w, u.cookie)
						out = true
					}
					writeJSON(w, out)
					return
				}
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
		})
	}
	s.touchIDRoutes(post)
	s.lockRoutes(post)
	s.hostRoutes(mux, post)
	s.setupRoutes(mux, post)
	mux.HandleFunc("GET /api/phone", func(w http.ResponseWriter, r *http.Request) {
		p, err := s.phone()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if lockOf(r.Context()) == "locked" { // only what unlocking takes
			writeJSON(w, map[string]any{"here": true, "lock": "locked", "host": p.Host, "passkeys": len(p.Passkeys), "notified": 0, "macs": 0, "touchid": 0, "copies": map[string]string{}, "current": nil, "push": ""})
			return
		}
		writeJSON(w, map[string]any{"here": isPhone(r.Context()), "lock": lockOf(r.Context()), "host": p.Host, "passkeys": len(p.Passkeys), "notified": len(p.Subs), "macs": s.following(), "touchid": len(p.Macs), "copies": s.copies(), "current": s.current(), "push": p.Public})
	})
	post("/api/phone/on", "mac", func(_ *http.Request, body []byte) (any, error) {
		var x struct{ Host, Login string }
		if err := json.Unmarshal(body, &x); err != nil || x.Host == "" || x.Login == "" {
			return nil, errors.New("it needs the Mac's name on your network and your login there")
		}
		return true, s.letIn(x.Host, x.Login)
	})
	post("/api/phone/off", "mac", func(*http.Request, []byte) (any, error) {
		return true, s.changePhone(func(p *phone) error { p.Host = ""; return nil })
	})
	post("/api/phone/forget", "both", func(*http.Request, []byte) (any, error) {
		err := s.changePhone(func(p *phone) error { p.Passkeys, p.Subs, p.Macs = nil, nil, nil; return nil })
		s.lockAll()
		return true, err
	})
	post("/api/phone/code", "mac", func(*http.Request, []byte) (any, error) {
		if p, err := s.phone(); err != nil || p.Host == "" {
			return nil, errors.Join(errors.New("turn phone access on first"), err)
		}
		code, err := s.newCode()
		return map[string]any{"code": code, "minutes": int(codeFor.Minutes())}, err
	})

	post("/api/phone/passkey", "phone", func(_ *http.Request, body []byte) (any, error) {
		var x struct{ Code string }
		json.Unmarshal(body, &x)
		if err := s.useCode(x.Code); err != nil {
			return nil, err
		}
		p, err := s.phone()
		if err != nil {
			return nil, err
		}
		wa, err := webAuthnFor(p)
		if err != nil {
			return nil, err
		}
		options, session, err := wa.BeginRegistration(p,
			webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired, ResidentKey: protocol.ResidentKeyRequirementPreferred}),
			webauthn.WithExclusions(webauthn.Credentials(p.Passkeys).CredentialDescriptors()))
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": s.keep(ceremony{kind: "new", session: *session}), "options": options.Response}, nil
	})
	post("/api/phone/passkey/done", "phone", func(r *http.Request, body []byte) (any, error) {
		c, err := s.take(r.URL.Query().Get("id"), "new")
		if err != nil {
			return nil, err
		}
		made, err := protocol.ParseCredentialCreationResponseBytes(body)
		if err != nil {
			return nil, err
		}
		var host string
		if err := s.changePhone(func(p *phone) error {
			host = p.Host
			wa, err := webAuthnFor(*p)
			if err != nil {
				return err
			}
			key, err := wa.CreateCredential(*p, c.session, made)
			if err != nil {
				return err
			}
			p.Passkeys = append(p.Passkeys, *key)
			return nil
		}); err != nil {
			return nil, err
		}
		return s.unlock(host), nil // Face ID was just asked for it
	})

	// Approving: the challenge the phone signs belongs to this one answer.
	post("/api/phone/answer", "phone", func(_ *http.Request, body []byte) (any, error) {
		var x struct {
			Room, Approval string
			Option         int32
			Choose         bool
		}
		if err := json.Unmarshal(body, &x); err != nil {
			return nil, err
		}
		options, session, err := s.askFaceID()
		if err != nil {
			return nil, err
		}
		return map[string]any{"options": options.Response,
			"id": s.keep(ceremony{kind: "answer", session: *session, answer: approve(x.Room, x.Approval, x.Option, x.Choose)})}, nil
	})
	post("/api/phone/answer/done", "phone", func(r *http.Request, body []byte) (any, error) {
		c, err := s.take(r.URL.Query().Get("id"), "answer")
		if err != nil {
			return nil, err
		}
		if err := s.checkFaceID(c, body); err != nil {
			return nil, err
		}
		if res := s.command(r.Context(), c.answer); !res.Ok {
			return nil, errors.New(res.Message)
		}
		return true, nil
	})

	post("/api/phone/push", "phone", func(_ *http.Request, body []byte) (any, error) {
		var sub webpush.Subscription
		if err := json.Unmarshal(body, &sub); err != nil || !strings.HasPrefix(sub.Endpoint, "https://") || sub.Keys.Auth == "" || sub.Keys.P256dh == "" {
			return nil, errors.New("that isn't somewhere notifications can go")
		}
		return true, s.changePhone(func(p *phone) error {
			p.Subs = slices.DeleteFunc(p.Subs, func(x webpush.Subscription) bool { return x.Endpoint == sub.Endpoint })
			p.Subs = append(p.Subs, sub)
			return nil
		})
	})
	post("/api/phone/push/try", "both", func(r *http.Request, _ []byte) (any, error) {
		const title, body = "orchy can reach you", "This is what a decision waiting on you looks like."
		s.Show(Notice{ID: "try", Title: title, Body: body})
		return true, s.Push(r.Context(), "", title, body)
	})
}

// Push sends a notification to the person's phone, if it asked for them. What
// it says is encrypted for the phone; the maker's push service carries it.
func (s *Server) Push(ctx context.Context, room, title, body string) error {
	p, err := s.phone()
	if err != nil || p.Host == "" {
		return err
	}
	st, err := s.state(ctx) // for the count on its icon
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{"title": title, "body": body, "room": room, "waiting": len(st.Waiting)})
	if err != nil {
		return err
	}
	var gone []string
	for _, sub := range p.Subs {
		resp, e := webpush.SendNotificationWithContext(ctx, data, &sub, &webpush.Options{
			HTTPClient: s.pushClient, Subscriber: "orchy@example.com", VAPIDPublicKey: p.Public, VAPIDPrivateKey: p.Private, TTL: 6 * 3600, Urgency: webpush.UrgencyHigh})
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound:
			gone = append(gone, sub.Endpoint)
		case resp.StatusCode >= 300:
			err = errors.Join(err, fmt.Errorf("the push service answered %d: %s", resp.StatusCode, msg))
		}
	}
	if len(gone) > 0 { // the phone turned them off, or was reset
		if e := s.changePhone(func(p *phone) error {
			p.Subs = slices.DeleteFunc(p.Subs, func(x webpush.Subscription) bool { return slices.Contains(gone, x.Endpoint) })
			return nil
		}); e != nil {
			log.Printf("phone: %v", e)
		}
	}
	return err
}
