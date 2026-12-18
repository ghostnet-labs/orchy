package notify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Menu keeps orchy's menu bar item up while it is on.
type Menu struct {
	ctx  context.Context
	page string

	mu   sync.Mutex
	stop context.CancelFunc
}

// NewMenu makes an item that is about the page at an address. It ends with ctx.
func NewMenu(ctx context.Context, page string) *Menu { return &Menu{ctx: ctx, page: page} }

// Set turns it on or off. Without the app, nothing happens.
func (m *Menu) Set(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !on && m.stop != nil {
		m.stop()
		m.stop = nil
	}
	program := filepath.Join(App(), "Contents", "MacOS", "orchy-notify")
	if _, err := os.Stat(program); !on || m.stop != nil || err != nil {
		return
	}
	ctx, stop := context.WithCancel(m.ctx)
	m.stop = stop
	go func() {
		for ctx.Err() == nil {
			exec.CommandContext(ctx, program, "--menu", m.page).Run()
			select { // it shouldn't have ended; not in a tight loop, though
			case <-ctx.Done():
			case <-time.After(30 * time.Second):
			}
		}
	}()
}
