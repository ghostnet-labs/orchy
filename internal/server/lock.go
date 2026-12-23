package server

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// The person's phone is locked until Face ID says it is them, and again once
// orchy hasn't been on its screen for a while. Locked, it gets the page itself
// and what unlocking takes, and nothing of the rooms. While it is open it may
// do what this Mac may, approving included. Their other computers aren't locked;
// approving there takes Touch ID each time, as more runs on them that could
// make use of an open one.

const (
	relockAfter = 15 * time.Minute
	openCookie  = "orchy_open"
	askAgain    = 10 * time.Minute // what kind of device an address is
)

// openPhone is one that Face ID opened. ctx ends when it locks, and with it
// whatever it still has open.
type openPhone struct {
	until time.Time
	ctx   context.Context
	lock  context.CancelFunc
	timer *time.Timer
}

// unlocked is an answer that also opens the phone it goes to.
type unlocked struct{ cookie *http.Cookie }

// whileLocked is all that a locked phone can reach, by the mux's patterns.
var whileLocked = []string{"GET /", "GET /api/theme", "GET /api/phone",
	"POST /api/phone/unlock", "POST /api/phone/unlock/done", "POST /api/phone/passkey", "POST /api/phone/passkey/done"}

type deviceOS struct {
	name string
	at   time.Time
}

// locks reports whether the device a request is from is a phone or tablet, as
// Tailscale has it: a browser can say it is anything. One it doesn't know is
// taken for a phone.
func (s *Server) locks(r *http.Request) bool {
	ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if h, _, err := net.SplitHostPort(ip); err == nil {
		ip = h
	}
	s.osMu.Lock()
	defer s.osMu.Unlock()
	d, known := s.osOf[ip]
	if !known || time.Since(d.at) > askAgain {
		name, err := s.lookOS(r.Context(), ip)
		if err == nil {
			d = deviceOS{name, time.Now()}
		} else { // what it was, or nothing, until it is asked again soon
			d.at = time.Now().Add(10*time.Second - askAgain)
			if !known {
				log.Printf("phone: it isn't known what kind of device asks, so it is locked like a phone: %v", err)
			}
		}
		if s.osOf == nil {
			s.osOf = map[string]deviceOS{}
		}
		s.osOf[ip] = d
	}
	return !slices.Contains([]string{"macOS", "windows", "linux"}, d.name)
}

// opened finds the open phone a request is from, or nil.
func (s *Server) opened(r *http.Request) *openPhone {
	c, err := r.Cookie(openCookie)
	if err != nil {
		return nil
	}
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	o := s.unlockedPhones[c.Value]
	if o == nil || !time.Now().Before(o.until) {
		return nil
	}
	return o
}

// stay keeps a phone open for as long again.
func (s *Server) stay(o *openPhone) {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	if o.ctx.Err() == nil {
		o.until = time.Now().Round(0).Add(s.relock) // by the clock, which goes on while the Mac sleeps
		o.timer.Reset(s.relock)
	}
}

// unlock opens the phone that is being answered.
func (s *Server) unlock(host string) unlocked {
	token := rand.Text()
	o := &openPhone{until: time.Now().Round(0).Add(s.relock)}
	o.ctx, o.lock = context.WithCancel(context.Background())
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	if s.unlockedPhones == nil {
		s.unlockedPhones = map[string]*openPhone{}
	}
	s.unlockedPhones[token] = o
	o.timer = time.AfterFunc(s.relock, func() {
		o.lock()
		s.phoneMu.Lock()
		defer s.phoneMu.Unlock()
		delete(s.unlockedPhones, token)
	})
	// How long it is good for is decided here, not by the cookie. It has an age
	// only so that iOS keeps it when it ends the app.
	return unlocked{&http.Cookie{Name: openCookie, Value: token, Path: "/", MaxAge: 30 * 86400, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: !strings.HasPrefix(host, "localhost:")}}
}

// lockAll locks every phone.
func (s *Server) lockAll() {
	s.phoneMu.Lock()
	defer s.phoneMu.Unlock()
	for token, o := range s.unlockedPhones {
		o.timer.Stop()
		o.lock()
		delete(s.unlockedPhones, token)
	}
}

func (s *Server) lockRoutes(post func(path, where string, do func(r *http.Request, body []byte) (any, error))) {
	post("/api/phone/unlock", "phone", func(*http.Request, []byte) (any, error) {
		options, session, err := s.askFaceID()
		if err != nil {
			return nil, err
		}
		return map[string]any{"options": options.Response, "id": s.keep(ceremony{kind: "unlock", session: *session})}, nil
	})
	post("/api/phone/unlock/done", "phone", func(r *http.Request, body []byte) (any, error) {
		c, err := s.take(r.URL.Query().Get("id"), "unlock")
		if err != nil {
			return nil, err
		}
		if err := s.checkFaceID(c, body); err != nil {
			return nil, err
		}
		p, err := s.phone()
		if err != nil {
			return nil, err
		}
		return s.unlock(p.Host), nil
	})
	// The page says so once a minute while it is on the screen.
	post("/api/phone/here", "phone", func(r *http.Request, _ []byte) (any, error) {
		if o := s.opened(r); o != nil {
			s.stay(o)
		}
		return true, nil
	})
}

// askFaceID starts what a passkey signs.
func (s *Server) askFaceID() (*protocol.CredentialAssertion, *webauthn.SessionData, error) {
	p, err := s.phone()
	if err != nil {
		return nil, nil, err
	}
	if len(p.Passkeys) == 0 {
		return nil, nil, errors.New("no device has a passkey yet; add one first")
	}
	wa, err := webAuthnFor(p)
	if err != nil {
		return nil, nil, err
	}
	return wa.BeginLogin(p, webauthn.WithUserVerification(protocol.VerificationRequired))
}

// checkFaceID checks what a passkey signed for a ceremony.
func (s *Server) checkFaceID(c ceremony, body []byte) error {
	signed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		return err
	}
	return s.changePhone(func(p *phone) error {
		wa, err := webAuthnFor(*p)
		if err != nil {
			return err
		}
		key, err := wa.ValidateLogin(*p, c.session, signed)
		if err != nil {
			return err
		}
		if key.Authenticator.CloneWarning {
			return errors.New("that passkey may have been copied; remove it in orchy settings on the Mac orchy runs on")
		}
		for i := range p.Passkeys {
			if slices.Equal(p.Passkeys[i].ID, key.ID) {
				p.Passkeys[i] = *key
			}
		}
		return nil
	})
}
