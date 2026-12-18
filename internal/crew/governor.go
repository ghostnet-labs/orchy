package crew

import (
	"context"
	"sync"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Governor is what every room shares: the day's spending across them all, and
// each provider's rate limit, which belongs to the key and not to a room.
type Governor struct {
	// Cap is what all rooms may spend in a day, in micro-dollars; 0 for no cap.
	Cap func() int64

	mu    sync.Mutex
	day   time.Time
	spent int64
	until map[pb.Provider]time.Time
}

// NewGovernor starts from what was already spent today.
func NewGovernor(spentToday int64, cap func() int64) *Governor {
	return &Governor{Cap: cap, day: today0(time.Now()), spent: spentToday, until: map[pb.Provider]time.Time{}}
}

func (g *Governor) add(micros int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d := today0(time.Now()); d.After(g.day) {
		g.day, g.spent = d, 0
	}
	g.spent += micros
}

// today is the cap, and what has been spent toward it.
func (g *Governor) today() (limit, spent int64) {
	g.add(0)
	limit = g.Cap()
	g.mu.Lock()
	defer g.mu.Unlock()
	return limit, g.spent
}

// hold keeps every room from calling a provider that asked to be left alone.
func (g *Governor) hold(p pb.Provider, d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := time.Now().Add(d); t.After(g.until[p]) {
		g.until[p] = t
	}
}

// wait returns once a provider may be called again.
func (g *Governor) wait(ctx context.Context, p pb.Provider) error {
	for {
		g.mu.Lock()
		d := time.Until(g.until[p])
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
