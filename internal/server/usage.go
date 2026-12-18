package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/keys"
)

// KeyUsage is what orchy has spent on one provider's key this month, against
// the limit the person set with that provider.
//
// The provider's own figures can't be read with the key itself: that takes an
// admin key, which could manage the whole account, so orchy doesn't hold one.
// orchy prices every call it makes, and the key is its own, so its record is
// the key's spend; what else the account is used for isn't in it.
type KeyUsage struct {
	Provider  string    `json:"provider"`
	Installed bool      `json:"installed"`
	Spent     float64   `json:"spent"`  // dollars since the month began
	Limit     float64   `json:"limit"`  // dollars a month; 0 until the person sets it
	Resets    time.Time `json:"resets"` // when the month ends
}

var providers = []struct {
	id string
	pb pb.Provider
}{{"anthropic", pb.Provider_PROVIDER_ANTHROPIC}, {"openai", pb.Provider_PROVIDER_OPENAI}}

// month is the one now is in, as providers count it: in UTC, from the 1st.
func month(now time.Time) (from, to time.Time) {
	now = now.UTC()
	from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 1, 0)
}

// Usage adds up every real room's spend this month, by provider.
func (s *Server) Usage(ctx context.Context, now time.Time) ([]KeyUsage, error) {
	from, to := month(now)
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	spent := map[pb.Provider]int64{}
	for _, id := range ids {
		if strings.HasPrefix(id, DemoPrefix) {
			continue
		}
		r, err := s.Room(id)
		if err != nil {
			return nil, err
		}
		by, err := r.Spent(ctx, from)
		if err != nil {
			return nil, err
		}
		for p, micros := range by {
			spent[p] += micros
		}
	}
	limits, err := s.limits()
	if err != nil {
		return nil, err
	}
	var out []KeyUsage
	for _, p := range providers {
		out = append(out, KeyUsage{Provider: p.id, Installed: keys.Present(p.id), Resets: to,
			Spent: float64(spent[p.pb]) / 1e6, Limit: float64(limits[p.id]) / 1e6})
	}
	return out, nil
}

func (s *Server) limitsFile() string { return filepath.Join(s.dataDir, "limits.json") }

// limits are the monthly limits the person set, in micro-dollars by provider.
func (s *Server) limits() (map[string]int64, error) {
	out := map[string]int64{}
	b, err := os.ReadFile(s.limitsFile())
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(b, &out)
}

func (s *Server) setLimit(x *pb.SetMonthlyLimit) error {
	micros := x.GetLimit().GetMicros()
	if micros < 0 || micros > 1_000_000_000_000 {
		return errors.New("the monthly limit must be between $0 and $1,000,000")
	}
	for _, p := range providers {
		if p.pb != x.Provider {
			continue
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		all, err := s.limits()
		if err != nil {
			return err
		}
		all[p.id] = micros
		b, err := json.Marshal(all)
		if err != nil {
			return err
		}
		return os.WriteFile(s.limitsFile(), b, 0o600)
	}
	return fmt.Errorf("no provider %v", x.Provider)
}
