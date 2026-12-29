package crew

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/model"
)

// Governor is what every room shares: the day's spending across them all, and
// each provider's rate limit, which belongs to the key and not to a room.
type Governor struct {
	// Cap is what all rooms may spend in a day, in micro-dollars; 0 for no cap.
	Cap func() int64
	// SetCap changes it for good, at the person's word; nil if nothing can.
	SetCap func(micros int64) error
	// Plan is what the person set for their Claude plan: the percent of each of
	// its limits that crews may use, 0 for not using it at all, and whether the
	// API key takes over from there. PlanUsed is how much of each is gone. Nil
	// for no plan.
	Plan     func() (share int64, thenAPI bool)
	PlanUsed func() map[string]model.Window

	mu     sync.Mutex
	raised lift            // what the person raised it to for one day
	said   map[string]bool // what one room has told the person for them all
	day    time.Time
	spent  map[string]int64 // today, by room
	until  map[pb.Provider]time.Time
	rooms  map[string]place
}

// place is a room's among the others.
type place struct {
	name     string
	priority int32 // 1 goes first, 0 is unset
}

// behind is how long a room lets each one before it go first.
const behind = 2 * time.Second

// topShare is the part of the cap across rooms that is kept for the first one.
const topShare = 0.3

// NewGovernor starts from what was already spent today.
func NewGovernor(spentToday map[string]int64, cap func() int64) *Governor {
	if spentToday == nil {
		spentToday = map[string]int64{}
	}
	return &Governor{Cap: cap, day: today0(time.Now()), spent: spentToday, until: map[pb.Provider]time.Time{}, rooms: map[string]place{}, said: map[string]bool{}}
}

// limit is the cap as it is today, raised or not; 0 for none.
func (g *Governor) limit() int64 {
	usual := g.Cap()
	g.mu.Lock()
	defer g.mu.Unlock()
	if usual > 0 && g.raised.day.Equal(today0(time.Now())) {
		return max(usual, g.raised.micros)
	}
	return usual
}

// Today is the cap as it is today, for showing.
func (g *Governor) Today() int64 { return g.limit() }

// OnPlan reports whether agents that don't code run on the Claude plan now.
func (g *Governor) OnPlan() bool {
	if g.Plan == nil {
		return false
	}
	share, api := g.Plan()
	_, full := g.planFull()
	return share > 0 && !(api && full)
}

// planFull reports whether crews have used their share of the plan, and until
// when: all the limits that are over it must start again first.
func (g *Governor) planFull() (until time.Time, full bool) {
	if g.Plan == nil || g.PlanUsed == nil {
		return until, false
	}
	share, _ := g.Plan()
	for _, w := range g.PlanUsed() {
		if share > 0 && w.Used*100 >= float64(share) {
			full = true
			if w.Resets.After(until) {
				until = w.Resets
			}
		}
	}
	return until, full
}

func (g *Governor) lift(day time.Time, micros int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if day.After(g.raised.day) || (day.Equal(g.raised.day) && micros > g.raised.micros) {
		g.raised = lift{day, micros}
	}
}

// first reports whether no room has said this yet, and that this one will.
func (g *Governor) first(what string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	was := g.said[what]
	g.said[what] = true
	return !was
}

// byRoom is what each room has spent today, most first.
func (g *Governor) byRoom() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := slices.SortedFunc(maps.Keys(g.spent), func(a, b string) int { return cmp.Or(cmp.Compare(g.spent[b], g.spent[a]), cmp.Compare(a, b)) })
	var out []string
	for _, id := range ids {
		name := g.rooms[id].name
		if name == "" {
			name = id
		}
		if id == "" {
			name = "rooms deleted since"
		}
		if g.spent[id] > 0 {
			out = append(out, name+" "+dollars(g.spent[id]))
		}
	}
	return strings.Join(out, ", ")
}

// set says where a room stands; gone, that it is no longer worked.
func (g *Governor) set(room, name string, priority int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rooms[room] = place{name, priority}
}

func (g *Governor) gone(room string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.rooms, room)
}

// rank is how many rooms go before this one; the caller holds g.mu. Only rooms
// the person put in order go before others.
func (g *Governor) rank(room string) (n int) {
	mine := g.rooms[room].priority
	for id, p := range g.rooms {
		if id != room && p.priority > 0 && (mine == 0 || p.priority < mine) {
			n++
		}
	}
	return n
}

func (g *Governor) add(room string, micros int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d := today0(time.Now()); d.After(g.day) {
		g.day, g.spent = d, map[string]int64{}
	}
	g.spent[room] += micros
}

// today is what this room must stop at, and what every room has spent toward
// it. Part of the cap is kept for the room the person put first. kept names it.
func (g *Governor) today(room string) (limit, spent int64, kept string) {
	g.add(room, 0)
	limit = g.limit()
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, n := range g.spent {
		spent += n
	}
	if limit == 0 || g.rank(room) == 0 {
		return limit, spent, ""
	}
	for id, p := range g.rooms {
		if p.priority > 0 && g.rank(id) == 0 {
			if left := int64(float64(limit)*topShare) - g.spent[id]; left > 0 {
				limit, kept = limit-left, p.name
			}
			break
		}
	}
	return limit, spent, kept
}

// hold keeps every room from calling a provider that asked to be left alone.
func (g *Governor) hold(p pb.Provider, d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := time.Now().Add(d); t.After(g.until[p]) {
		g.until[p] = t
	}
}

// wait returns once a provider may be called again: a little later for each
// room that goes first, so that what there is of the limit goes to them.
func (g *Governor) wait(ctx context.Context, p pb.Provider, room string) error {
	for {
		g.mu.Lock()
		d := time.Until(g.until[p])
		if d > 0 {
			d += time.Duration(g.rank(room)) * behind
		}
		g.mu.Unlock()
		if d <= 0 {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
}
