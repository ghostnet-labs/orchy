package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/ghostnet-labs/orchy/internal/follow"
	"github.com/ghostnet-labs/orchy/internal/notify"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/server"
)

// followAnother is orchyd where the rooms are on another Mac. It has no rooms,
// keys or agents of its own.
func followAnother(ctx context.Context, of *url.URL, ln net.Listener, dataDir string) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	web := &http.Server{Handler: follow.Relay(of)}
	go func() {
		if err := web.Serve(ln); err != http.ErrServerClosed {
			log.Print(err)
			stop()
		}
	}()
	defer web.Close()
	menu := notify.NewMenu(ctx, of.String()+"/")
	bin, version := installedIn(), ""
	if bin != "" {
		var err error
		if version, err = programs.Version(filepath.Join(bin, "orchyd")); err != nil {
			log.Print(err)
		}
	}
	log.Printf("orchyd at http://%s follows %s", ln.Addr(), of)
	(&follow.Mac{Of: of, Version: version, Menu: menu.Set,
		Post: func(n server.Notice) error {
			return notify.Post(ctx, n.ID, n.Room, n.Title, n.Body, follow.Page(of, n.Room), n.Card)
		},
		Remove: func(id string) error { return notify.Remove(ctx, id) },
		Update: func(ctx context.Context, version string) error {
			if err := follow.Update(ctx, of, version, bin, notify.App()); err != nil {
				return err
			}
			log.Print("updated; starting again")
			stop() // launchd starts the new one
			return nil
		},
		Move: func(address string) {
			if _, err := follow.Address(address); err != nil {
				log.Print(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dataDir, follow.Home), []byte(address+"\n"), 0o600); err != nil {
				log.Print(err)
				return
			}
			log.Printf("the rooms went to %s; following it", address)
			stop()
		},
		Backups: filepath.Join(dataDir, "backups"),
	}).Run(ctx)
}

// installedIn is the folder this orchyd is installed in, or "" when it was
// built or started some other way.
func installedIn() string {
	self, err := os.Executable()
	if err != nil || filepath.Base(self) != "orchyd" {
		return ""
	}
	bin := filepath.Dir(self)
	if _, err := os.Stat(filepath.Join(bin, "orchy")); err != nil {
		return ""
	}
	return bin
}
