package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"math"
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
	Provider  string  `json:"provider"`
	Installed bool    `json:"installed"`
	Spent     float64 `json:"spent"` // dollars since the month began, by orchy
	// Anthropic's own count for the whole account, with an admin key; and why
	// there is none, or an old one.
	Admin   bool    `json:"admin"`
	Report  *Report `json:"report"`
	Problem string  `json:"problem"`
	// Without that: what was used outside orchy by the time the person last looked up what is
	// left, and when that was; nil if they haven't this month. Without it nobody
	// can say what is left.
	Elsewhere float64    `json:"elsewhere"`
	Checked   *time.Time `json:"checked"`
	Limit     float64    `json:"limit"`  // dollars a month; 0 until the person sets it
	Day       int        `json:"day"`    // of the month it starts over on
	Resets    time.Time  `json:"resets"` // when the month ends
}

var providers = []struct {
	id string
	pb pb.Provider
}{{"anthropic", pb.Provider_PROVIDER_ANTHROPIC}, {"openai", pb.Provider_PROVIDER_OPENAI}}

// month is the one now is in, in UTC, as providers count it: from the 1st for a
// spend limit, or from another day for credits that come with a plan. A month
// too short for that day starts over on its last.
func month(now time.Time, day int) (from, to time.Time) {
	now = now.UTC()
	start := func(m time.Month) time.Time {
		last := time.Date(now.Year(), m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		return time.Date(now.Year(), m, min(max(day, 1), last), 0, 0, 0, 0, time.UTC)
	}
	if from = start(now.Month()); now.Before(from) {
		return start(now.Month() - 1), from
	}
	return from, start(now.Month() + 1)
}

// resetDay is the key in limits.json of the day a provider's month starts on.
func resetDay(provider string) string { return provider + ":day" }

// Usage adds up every real room's spend this month, by provider.
func (s *Server) Usage(ctx context.Context, now time.Time) ([]KeyUsage, error) {
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	limits, err := s.limits()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// since adds up what orchy's rooms have spent with a provider.
	since := func(p pb.Provider, from time.Time) (micros int64, err error) {
		for _, id := range ids {
			if strings.HasPrefix(id, DemoPrefix) {
				continue
			}
			r, err := s.Room(id)
			if err != nil {
				return 0, err
			}
			by, err := r.Spent(ctx, from)
			if err != nil {
				return 0, err
			}
			micros += by[p]
		}
		return micros, nil
	}
	var out []KeyUsage
	for _, p := range providers {
		day := max(int(limits[resetDay(p.id)]), 1)
		from, to := month(now, day)
		spent, err := since(p.pb, from)
		if err != nil {
			return nil, err
		}
		spent += limits[goneMonth(from, p.id)]
		u := KeyUsage{Provider: p.id, Installed: keys.Present(p.id), Day: day, Resets: to,
			Spent: float64(spent) / 1e6, Limit: float64(limits[p.id]) / 1e6}
		if at := limits[checkedAt(from, p.id)]; at > 0 {
			t := time.Unix(at, 0)
			u.Checked, u.Elsewhere = &t, float64(limits[elsewhere(from, p.id)])/1e6
		}
		if p.pb == pb.Provider_PROVIDER_ANTHROPIC && s.AdminKey != nil && s.HasAdmin() {
			u.Admin = true
			var r *Report
			if r, u.Problem = s.accountReport(ctx, from, now); r != nil {
				live, err := since(p.pb, r.At)
				if err != nil {
					return nil, err
				}
				copied := *r
				copied.Live, u.Report = float64(live)/1e6, &copied
			}
		}
		out = append(out, u)
	}
	return out, nil
}

// What the person saw is left belongs to one month, so it goes by itself when
// the next begins.
func checkedAt(from time.Time, provider string) string {
	return "checked:" + from.Format(time.DateOnly) + ":" + provider
}
func elsewhere(from time.Time, provider string) string {
	return "elsewhere:" + from.Format(time.DateOnly) + ":" + provider
}

// setBalance works out what was used outside orchy from what is left.
func (s *Server) setBalance(ctx context.Context, x *pb.SetBalance, now time.Time) error {
	all, err := s.Usage(ctx, now)
	if err != nil {
		return err
	}
	for i, p := range providers {
		u, left := all[i], x.GetLeft().GetMicros()
		switch {
		case p.pb != x.Provider:
			continue
		case u.Limit == 0:
			return errors.New("set the monthly limit first")
		case left < 0 || left > int64(u.Limit*1e6):
			return fmt.Errorf("what is left is between $0 and the $%.2f you get a month", u.Limit)
		}
		from, _ := month(now, u.Day)
		// Below zero if the provider charged less than orchy reckoned.
		used := int64(math.Round((u.Limit-u.Spent)*1e6)) - left
		return s.saveLimits(map[string]int64{elsewhere(from, p.id): used, checkedAt(from, p.id): now.Unix()})
	}
	return fmt.Errorf("no provider %v", x.Provider)
}

// WatchMonth tells the person, once each a month, when most of what they have
// with a provider is spent, and when all of it is: its calls may fail then.
func (s *Server) WatchMonth(ctx context.Context, now time.Time, tell func(id, title, body string)) error {
	all, err := s.Usage(ctx, now)
	if err != nil {
		return err
	}
	for _, u := range all {
		used := u.Spent + u.Elsewhere
		if u.Report != nil {
			used = u.Report.Total + u.Report.Live
		}
		if u.Limit == 0 || used < u.Limit*0.8 {
			continue
		}
		name := map[string]string{"anthropic": "Anthropic", "openai": "OpenAI"}[u.Provider]
		level, title := int64(80), name+" is close to your monthly limit"
		body := fmt.Sprintf("About $%.2f of $%.2f is used, $%.2f of it by orchy. It starts over on %s.", used, u.Limit, u.Spent, u.Resets.Format("2 January"))
		if u.Checked == nil && u.Report == nil {
			body = fmt.Sprintf("orchy alone has used $%.2f of $%.2f. It starts over on %s.", u.Spent, u.Limit, u.Resets.Format("2 January"))
		}
		if used >= u.Limit {
			level, title = 100, "Your monthly "+name+" limit is used up"
			body += " Until then, agents may stop working."
		}
		key := fmt.Sprintf("told:%s:%s:%g", u.Resets.Format(time.DateOnly), u.Provider, u.Limit)
		s.mu.Lock()
		limits, err := s.limits()
		s.mu.Unlock()
		if err != nil || limits[key] >= level {
			continue
		}
		if err := s.saveLimit(key, level); err != nil {
			return err
		}
		tell(key, title, body)
	}
	return nil
}

// TellModels says, once for each, that a model has come out which this orchy
// can't run yet.
func (s *Server) TellModels(names []string, tell func(id, title, body string)) error {
	for _, name := range names {
		key := "model:" + name
		s.mu.Lock()
		limits, err := s.limits()
		s.mu.Unlock()
		if err != nil {
			return err
		}
		if limits[key] != 0 {
			continue
		}
		if err := s.saveLimit(key, 1); err != nil {
			return err
		}
		tell(key, name+" is out", "This orchy doesn't know what it costs, so it can't use it yet. It needs an update first.")
	}
	return nil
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

// dailyCap is the key in limits.json of what all rooms may spend in a day.
const dailyCap = "daily"

// menuBar is the key in the same file of whether orchy is in the menu bar.
const menuBar = "menubar"

// MenuBar reports whether the person wants orchy in the menu bar.
func (s *Server) MenuBar() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.limits()
	return err == nil && all[menuBar] == 1
}

// DailyCap is what all rooms together may spend in a day, 0 for no cap.
func (s *Server) DailyCap() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.limits()
	if err != nil {
		log.Printf("the daily cap can't be read, so nothing may be spent: %v", err)
		return 1
	}
	return all[dailyCap]
}

// SetDailyCap changes it.
func (s *Server) SetDailyCap(micros int64) error { return s.saveLimit(dailyCap, micros) }

// The keys in the same file of what the person set for their Claude plan.
const (
	planOn    = "plan"
	planShare = "planshare" // percent
	planAPI   = "planapi"
)

const usualShare = 70

// ClaudePlan is what they set: whether crews use the plan, the percent of each
// of its limits they may use, and whether the API key takes over after that.
func (s *Server) ClaudePlan() (on bool, share int64, thenAPI bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.limits()
	if share = all[planShare]; share == 0 {
		share = usualShare
	}
	return err == nil && all[planOn] == 1, share, all[planAPI] == 1
}

func (s *Server) setClaudePlan(ctx context.Context, x *pb.SetClaudePlan) error {
	if x.Share < 0 || x.Share > 100 {
		return errors.New("the share must be from 1 to 100 percent")
	}
	if was, _, _ := s.ClaudePlan(); x.On && !was {
		if s.PlanReady == nil {
			return errors.New("there is no Claude plan to use here")
		}
		if err := s.PlanReady(ctx); err != nil {
			return err
		}
	}
	yes := map[bool]int64{true: 1}
	set := map[string]int64{planOn: yes[x.On], planAPI: yes[x.ThenApi]}
	if x.Share > 0 {
		set[planShare] = int64(x.Share)
	}
	return s.saveLimits(set)
}

// SpentBy adds up what every real room has spent since a day began, by
// room, with rooms deleted since then together as "".
func (s *Server) SpentBy(ctx context.Context, since time.Time) (map[string]int64, error) {
	out := map[string]int64{}
	ids, err := s.RoomIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if strings.HasPrefix(id, DemoPrefix) {
			continue
		}
		r, err := s.Room(id)
		if err != nil {
			return nil, err
		}
		by, err := r.Spent(ctx, since)
		if err != nil {
			return nil, err
		}
		for _, n := range by {
			out[id] += n
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.limits()
	if n := all[goneDay(since)]; n > 0 {
		out[""] = n
	}
	return out, err
}

// saveLimit changes one entry of limits.json.
func (s *Server) saveLimit(key string, micros int64) error {
	if micros < 0 || micros > 1_000_000_000_000 {
		return errors.New("the limit must be between $0 and $1,000,000")
	}
	return s.saveLimits(map[string]int64{key: micros})
}

func (s *Server) saveLimits(entries map[string]int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.limits()
	if err != nil {
		return err
	}
	maps.Copy(all, entries)
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return os.WriteFile(s.limitsFile(), b, 0o600)
}

func (s *Server) setLimit(x *pb.SetMonthlyLimit) error {
	for _, p := range providers {
		if p.pb == x.Provider {
			if x.Day < 0 || x.Day > 31 {
				return errors.New("the day must be from 1 to 31")
			}
			if x.Day > 0 {
				if err := s.saveLimit(resetDay(p.id), int64(x.Day)); err != nil {
					return err
				}
			}
			return s.saveLimit(p.id, x.GetLimit().GetMicros())
		}
	}
	return fmt.Errorf("no provider %v", x.Provider)
}
