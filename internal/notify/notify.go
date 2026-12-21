// Package notify puts notifications on this Mac's screen, through the small
// app in mac/ that orchy --install builds. Without it, nothing is shown.
package notify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// App is where the app is installed.
func App() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Applications", "Orchy.app")
}

// Ask has macOS ask the person whether the app may show notifications, if it
// hasn't yet, and waits a minute for their answer. It opens the app as they
// would, since macOS can refuse one it sees for the first time in another way.
func Ask(ctx context.Context, app string) error {
	dir, err := os.MkdirTemp("", "orchy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	said := filepath.Join(dir, "said")
	if out, err := exec.CommandContext(ctx, "open", "-W", "-g", "-n", "--stderr", said, app, "--args", "--ask").CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), err)
	}
	if problem, _ := os.ReadFile(said); len(problem) > 0 {
		return errors.New(strings.TrimSpace(string(problem)))
	}
	return nil
}

func run(ctx context.Context, app string, args ...string) error {
	program := filepath.Join(app, "Contents", "MacOS", "orchy-notify")
	if _, err := os.Stat(program); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, program, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("the notification wasn't shown: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// Post shows a notification that opens link when clicked. A later one with the
// same id takes its place. One for a card, whose id is the notification's, can
// also hold it or ask why.
func Post(ctx context.Context, id, room, title, body, link string, card bool) error {
	args := []string{"--post", id, room, title, body, link}
	if card {
		args = append(args, "card")
	}
	return run(ctx, App(), args...)
}

// Remove takes one off the screen.
func Remove(ctx context.Context, id string) error { return run(ctx, App(), "--remove", id) }
