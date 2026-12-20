package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Approving in the terminal view of another Mac. A terminal can't use a
// passkey, so the app there has a key of its own in the Mac's Secure Enclave,
// which signs only after Touch ID or the Mac's password. Like a passkey, it is
// let in with a code from this Mac, and signs fresh for each one answer.

// macKey is the public half of one.
type macKey struct {
	ID     string `json:"id"`
	Public []byte `json:"public"` // uncompressed P-256
}

// signedFor starts what is signed, so that it can't pass for anything else.
const signedFor = "orchy approval\n"

func (k macKey) signed(challenge string, sig []byte) bool {
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), k.Public)
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(signedFor + challenge))
	return ecdsa.VerifyASN1(pub, sum[:], sig)
}

// asks says what an answer would approve, for the Touch ID prompt, as the room
// has it now. It comes from here so that no program there can word it.
func (s *Server) asks(ctx context.Context, room, approval string, option int32, choose bool) (string, error) {
	r, err := s.Room(room)
	if err != nil {
		return "", err
	}
	sum, err := r.Summarize(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range sum.Waiting {
		if c.ID != approval {
			continue
		}
		what := strings.Join(strings.Fields(c.Summary), " ")
		if t := []rune(what); len(t) > 160 {
			what = string(t[:159]) + "…"
		}
		if !choose {
			option = c.Recommended
		}
		if option >= 0 && int(option) < len(c.Options) {
			return fmt.Sprintf("answer “%s” to “%s” in %s", c.Options[option], what, sum.Name), nil
		}
		if choose {
			return "", errors.New("the card has no such option")
		}
		return fmt.Sprintf("approve “%s” in %s", what, sum.Name), nil
	}
	return "", errors.New("that card isn't waiting any more")
}

func (s *Server) touchIDRoutes(post func(path, where string, do func(r *http.Request, body []byte) (any, error))) {
	post("/api/mac/key", "phone", func(_ *http.Request, body []byte) (any, error) {
		var x struct {
			Code   string
			Public []byte
		}
		if err := json.Unmarshal(body, &x); err != nil {
			return nil, err
		}
		if _, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), x.Public); err != nil {
			return nil, errors.New("that isn't a key")
		}
		if err := s.useCode(x.Code); err != nil {
			return nil, err
		}
		k := macKey{ID: ulid.Make().String(), Public: x.Public}
		return map[string]string{"id": k.ID}, s.changePhone(func(p *phone) error {
			p.Macs = append(p.Macs, k)
			return nil
		})
	})
	post("/api/mac/answer", "phone", func(r *http.Request, body []byte) (any, error) {
		var x struct {
			Room, Approval string
			Option         int32
			Choose         bool
		}
		if err := json.Unmarshal(body, &x); err != nil {
			return nil, err
		}
		what, err := s.asks(r.Context(), x.Room, x.Approval, x.Option, x.Choose)
		if err != nil {
			return nil, err
		}
		b := make([]byte, 32)
		rand.Read(b)
		challenge := base64.RawURLEncoding.EncodeToString(b)
		id := s.keep(ceremony{challenge: challenge, answer: approve(x.Room, x.Approval, x.Option, x.Choose)})
		return map[string]string{"id": id, "challenge": challenge, "what": what}, nil
	})
	post("/api/mac/answer/done", "phone", func(r *http.Request, body []byte) (any, error) {
		c, err := s.take(r.URL.Query().Get("id"))
		if err != nil || c.answer == nil || c.challenge == "" {
			return nil, errors.Join(errors.New("start again"), err)
		}
		var x struct {
			Key       string
			Signature []byte
		}
		if err := json.Unmarshal(body, &x); err != nil {
			return nil, err
		}
		p, err := s.phone()
		if err != nil {
			return nil, err
		}
		for _, k := range p.Macs {
			if k.ID != x.Key {
				continue
			}
			if !k.signed(c.challenge, x.Signature) {
				return nil, errors.New("that signature isn't this Mac's, so nothing was approved")
			}
			if res := s.command(r.Context(), c.answer); !res.Ok {
				return nil, errors.New(res.Message)
			}
			return true, nil
		}
		return nil, errNotLinked
	})
}

// errNotLinked is for a Mac whose key was never let in, or was forgotten. The
// app tells it from others by its words.
var errNotLinked = errors.New("this Mac isn't linked")

// approve is the person's yes to a card, or their pick of its options.
func approve(room, approval string, option int32, choose bool) *pb.Command {
	answer := &pb.AnswerApproval{ApprovalId: approval, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE, ChosenOption: option}
	if choose {
		answer.Answer = pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION
	}
	return &pb.Command{RoomId: room, Action: &pb.Command_AnswerApproval{AnswerApproval: answer}}
}
