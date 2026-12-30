package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/ghostnet-labs/orchy/internal/notify"
	"github.com/ghostnet-labs/orchy/internal/release"
	"github.com/ghostnet-labs/orchy/internal/server"
)

// keepNewest has orchy become each new release, unless this was built from a
// checkout.
func keepNewest(ctx context.Context, s *server.Server, dir, addr string) {
	u := &release.Updater{Running: version, Dir: dir, Quiet: s.Quiet, Copy: s.Backup,
		Swap: func(from, tag string) error {
			// In a session of its own, or launchd would end it with this orchyd.
			c := exec.Command(filepath.Join(s.Programs, "orchy"), "swap", from, tag)
			c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			c.Dir = dir
			out, err := os.Create(filepath.Join(dir, "swap.log"))
			if err != nil {
				return err
			}
			defer out.Close()
			c.Stdout, c.Stderr = out, out
			if err := c.Start(); err != nil {
				return err
			}
			go c.Wait()
			return nil
		},
		Settled: func() { s.Settled(ctx) },
		Tell: func(id, title, body string) {
			s.Show(server.Notice{ID: id, Title: title, Body: body})
			if err := s.Push(ctx, "", title, body); err != nil {
				log.Printf("the phone wasn't notified: %v", err)
			}
			if err := notify.Post(ctx, id, "", title, body, "http://"+addr+"/", false); err != nil {
				log.Print(err)
			}
		},
	}
	s.Release = u.Status
	if version != release.Checkout {
		go u.Run(ctx)
	}
}
