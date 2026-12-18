// orchyd is orchy's daemon: it keeps every room's record, runs the crews and
// serves the web UI and API on this machine only.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/ghostnet-labs/orchy/internal/demo"
	"github.com/ghostnet-labs/orchy/internal/server"
	"github.com/ghostnet-labs/orchy/web"
)

func main() {
	home, _ := os.UserHomeDir()
	addr := flag.String("addr", "127.0.0.1:7477", "address to serve on; orchyd answers only on this machine")
	dataDir := flag.String("data-dir", filepath.Join(home, "Library", "Application Support", "orchy"), "where room databases live")
	demoRooms := flag.Bool("demo", false, "play scripted crews in three demo rooms, for building and checking the UIs")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), `Usage:
  orchyd [options]

Description:
  Run orchy's daemon: keep each room's record, run its crew, and serve the
  web UI and API at http://ADDR on this machine only.

Options:
`)
		flag.PrintDefaults()
	}
	flag.Parse()

	s, err := server.New(*dataDir, web.Dist())
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if web.Dist() == nil {
		log.Print("the web UI isn't built (cd web && npm run build); serving the API only")
	}
	if *demoRooms {
		for _, sc := range demo.Scenarios {
			r, err := s.CreateRoom(sc.ID)
			if err != nil {
				log.Fatal(err)
			}
			go func() {
				if err := demo.Play(ctx, r, sc, 1); err != nil && ctx.Err() == nil {
					log.Printf("demo %s: %v", sc.ID, err)
				}
			}()
		}
	}
	log.Printf("orchyd serving http://%s (data in %s)", *addr, *dataDir)
	if err := s.Serve(ctx, *addr); err != nil {
		log.Fatal(err)
	}
}
