// orchyd is orchy's daemon: it keeps every room's record, runs the crews and
// serves the web UI and API on this machine only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/crew"
	"github.com/ghostnet-labs/orchy/internal/demo"
	"github.com/ghostnet-labs/orchy/internal/follow"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/notify"
	"github.com/ghostnet-labs/orchy/internal/release"
	"github.com/ghostnet-labs/orchy/internal/room"
	"github.com/ghostnet-labs/orchy/internal/server"
	"github.com/ghostnet-labs/orchy/internal/setup"
	"github.com/ghostnet-labs/orchy/web"
)

// version is the release this was built as.
var version = release.Checkout

func main() {
	home, _ := os.UserHomeDir()
	addr := flag.String("addr", "127.0.0.1:7477", "address to serve on; orchyd answers only on this machine")
	dataDir := flag.String("data-dir", filepath.Join(home, "Library", "Application Support", "orchy"), "where room databases live")
	demoRooms := flag.Bool("demo", false, "play scripted crews in three demo rooms, for building and checking the UIs; unless told otherwise on 127.0.0.1:7482 and in a folder of its own, and no agent runs")
	of := flag.String("of", "", "follow the orchyd at this https address instead of running rooms: show its notifications and menu bar item here, and take commands to it")
	which := flag.Bool("version", false, "say which release this is, and stop")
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
	if *which {
		fmt.Println(version)
		return
	}
	if *demoRooms { // away from the person's own rooms, which may be running
		given := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if !given["addr"] {
			*addr = "127.0.0.1:7482"
		}
		if !given["data-dir"] {
			*dataDir = filepath.Join(os.TempDir(), "orchy-demo")
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if url, err := follow.Following(*dataDir, *of); err != nil {
		log.Fatal(err)
	} else if url != nil {
		ln, err := net.Listen("tcp", *addr)
		if err != nil {
			log.Fatal(err)
		}
		followAnother(ctx, url, ln, *dataDir)
		return
	}

	crew.Owner = firstName()

	// Both before any agent wakes: a second orchyd on the same rooms would run
	// every agent twice.
	if err := lock(*dataDir); err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	s, err := server.New(*dataDir, web.Dist())
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	s.Programs, s.App = installedIn(), notify.App()
	s.Moved, s.Restart = server.ReadMoved(*dataDir), stop
	if !*demoRooms { // it would set up this Mac, and change its key
		s.Setup = setup.New(ctx)
	}
	if web.Dist() == nil {
		log.Print("the web UI isn't built (cd web && npm run build); serving the API only")
	}
	working, stopWork := context.WithCancel(ctx)
	defer stopWork()
	crews := &sync.WaitGroup{}
	switch {
	case s.Moved != nil:
		log.Printf("the rooms are on %s now; nothing is worked on here", s.Moved.Mac)
	case !*demoRooms:
		crews = startCrews(working, s, *dataDir, *addr)
		go s.TellOld(ctx)
		if s.Programs != "" {
			keepNewest(ctx, s, filepath.Join(*dataDir, "update"), *addr)
		}
	}
	s.OnStop = func() { stopWork(); crews.Wait() }
	menu := notify.NewMenu(ctx, "http://"+*addr+"/")
	s.OnMenuBar = menu.Set
	menu.Set(s.MenuBar())
	defer crews.Wait() // runs before s.Close, so wakes end while rooms are open
	if *demoRooms {
		s.PlanReady = func(context.Context) error { return nil }
		s.PlanUsed = func() map[string]model.Window {
			return map[string]model.Window{model.FiveHours: {Used: 0.12, Resets: time.Now().Add(3 * time.Hour)}, model.Week: {Used: 0.21, Resets: time.Now().Add(40 * time.Hour)}}
		}
		s.Release = func() release.Status { return release.Status{Running: "v2026.12.30", State: "newest"} }
		s.Diff = func(_ context.Context, _, task string) (string, error) { return demo.Diff(task), nil }
		s.Pull = func(context.Context, string, string) (*hands.PullView, error) { return demo.Pull(), nil }
		s.PullLog = func(context.Context, string, string, int64) (string, error) { return demo.PullLog, nil }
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
	if err := s.Serve(ctx, ln); err != nil {
		log.Print(err)
		stop()
	}
}

// lock claims the data folder for this process, until it ends.
func lock(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fd, err := syscall.Open(filepath.Join(dir, "orchyd.lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another orchyd is already running the rooms in %s", dir)
	}
	return nil
}

// startCrews runs the agents of every real room, and of each room made later.
func startCrews(ctx context.Context, s *server.Server, dataDir, addr string) *sync.WaitGroup {
	var wg sync.WaitGroup
	now := time.Now()
	spent, err := s.SpentBy(ctx, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	if err != nil {
		log.Fatal(err)
	}
	shared := crew.NewGovernor(spent, s.DailyCap)
	shared.SetCap, s.CapToday = s.SetDailyCap, shared.Today
	plan := model.NewPlan()
	s.PlanReady, s.PlanUsed, shared.PlanUsed = plan.Ready, plan.Used, plan.Used
	shared.Plan = func() (int64, bool) {
		on, share, thenAPI := s.ClaudePlan()
		if !on {
			return 0, false
		}
		return share, thenAPI
	}
	providers := func(p pb.Provider) (model.Provider, error) {
		if p == pb.Provider_PROVIDER_ANTHROPIC && shared.OnPlan() {
			return plan, nil
		}
		return provider(p)
	}
	s.HasAdmin = func() bool { return keys.Present(keys.Admin) }
	s.AdminKey = func() (string, error) { return keys.Get(keys.Admin) }
	// A room's crew runs until orchyd stops or the room is archived.
	type running struct {
		crew *crew.Crew
		stop context.CancelFunc
		over chan struct{}
	}
	var mu sync.Mutex
	crews := map[string]running{}
	orchyd := ctx
	start := func(r *room.Room) {
		ctx, stop := context.WithCancel(orchyd)
		over := make(chan struct{})
		c := crew.New(r, providers)
		mu.Lock()
		crews[r.ID] = running{c, stop, over}
		mu.Unlock()
		wg.Go(func() {
			defer close(over)
			c.Governor = shared
			c.Elsewhere = s.Elsewhere
			c.Hands = func(office crew.Office, repo *pb.RepoBinding, kind pb.Isolation, worker string) crew.Hands {
				return hands.New(hands.InVM(hands.Config{
					Dir: filepath.Join(dataDir, "work", r.ID), Worker: worker, From: repo.Url, Base: repo.BaseBranch,
					Key: func() (string, error) { return keys.Get("anthropic") }, Registries: c.Registries,
					Setup: c.Setup, Say: func(text string) { c.Say(ctx, text) },
				}, r.ID, kind, func() {
					c.Say(ctx, "Waiting for a VM: as many are running as this Mac has room for.")
				}), office)
			}
			c.Web = func() crew.Web {
				return hands.NewBrowser(hands.InBrowserVM(hands.Config{Dir: filepath.Join(dataDir, "work", r.ID, "browser"), Sites: c.Sites}, r.ID, func() {
					c.Say(ctx, "Waiting for a VM: as many are running as this Mac has room for.")
				}))
			}
			c.Notify = func(id, title, body string) {
				card := !strings.HasPrefix(id, "near:")
				s.Show(server.Notice{ID: id, Room: r.ID, Title: title, Body: body, Card: card})
				go func() {
					if err := s.Push(ctx, r.ID, title, body); err != nil {
						log.Printf("room %s: the phone wasn't notified: %v", r.ID, err)
					}
				}()
				if err := notify.Post(ctx, id, r.ID, title, body, "http://"+addr+"/?room="+r.ID, card); err != nil {
					log.Printf("room %s: %v", r.ID, err)
				}
			}
			c.Settled = func(id string) {
				s.Show(server.Notice{ID: id, Gone: true})
				if err := notify.Remove(ctx, id); err != nil {
					log.Printf("room %s: %v", r.ID, err)
				}
			}
			if err := c.Run(ctx); err != nil && ctx.Err() == nil {
				log.Printf("room %s: its crew stopped: %v", r.ID, err)
			}
		})
	}
	s.OnRoom = start
	tell := func(id, title, body string) {
		s.Show(server.Notice{ID: id, Title: title, Body: body})
		if err := s.Push(orchyd, "", title, body); err != nil {
			log.Printf("the phone wasn't notified: %v", err)
		}
		if err := notify.Post(orchyd, id, "", title, body, "http://"+addr+"/", false); err != nil {
			log.Print(err)
		}
	}
	wg.Go(func() {
		var looked time.Time // for new models
		for {
			if err := s.WatchMonth(orchyd, time.Now(), tell); err != nil && orchyd.Err() == nil {
				log.Printf("this month's spend can't be read: %v", err)
			}
			if key, err := keys.Get("anthropic"); err == nil && time.Since(looked) > 24*time.Hour {
				looked = time.Now()
				names, err := model.NewAnthropic(key, nil).Unknown(orchyd)
				if err == nil {
					err = s.TellModels(names, tell)
				}
				if err != nil && orchyd.Err() == nil {
					log.Printf("can't tell whether there are new models: %v", err)
				}
			}
			select {
			case <-orchyd.Done():
				return
			case <-time.After(5 * time.Minute):
			}
		}
	})
	s.OnGone = func(id string) {
		mu.Lock()
		c, ok := crews[id]
		delete(crews, id)
		mu.Unlock()
		if ok {
			c.stop()
			<-c.over
		}
	}
	worked := func(id string) (*crew.Crew, error) {
		mu.Lock()
		defer mu.Unlock()
		if c, ok := crews[id]; ok {
			return c.crew, nil
		}
		return nil, errors.New("the room isn't being worked")
	}
	s.Diff = func(ctx context.Context, id, task string) (string, error) {
		c, err := worked(id)
		if err != nil {
			return "", err
		}
		return c.Diff(ctx, task)
	}
	s.Pull = func(ctx context.Context, id, task string) (*hands.PullView, error) {
		c, err := worked(id)
		if err != nil {
			return nil, err
		}
		return c.Pull(ctx, task)
	}
	s.PullLog = func(ctx context.Context, id, task string, job int64) (string, error) {
		c, err := worked(id)
		if err != nil {
			return "", err
		}
		return c.PullLog(ctx, task, job)
	}
	s.Browser = func(id string) (server.Browser, func() bool) {
		mu.Lock()
		c, ok := crews[id]
		mu.Unlock()
		if !ok {
			return nil, nil
		}
		b := c.crew.Browser()
		if b == nil {
			return nil, nil
		}
		return b, c.crew.Held
	}
	s.OnRepo = func(id string) error { return os.RemoveAll(filepath.Join(dataDir, "work", id, "repo.git")) }
	s.OnDelete = func(ctx context.Context, id string) error {
		if err := hands.DeleteVM(ctx, id); err != nil {
			return fmt.Errorf("its VM couldn't be deleted: %w", err)
		}
		return os.RemoveAll(filepath.Join(dataDir, "work", id))
	}
	ids, err := s.RoomIDs()
	if err != nil {
		log.Fatal(err)
	}
	for _, id := range ids {
		if strings.HasPrefix(id, server.DemoPrefix) {
			continue
		}
		r, err := s.Room(id)
		if err != nil {
			log.Printf("room %s: %v", id, err)
			continue
		}
		if sum, err := r.Summarize(ctx); err == nil && sum.Archived {
			continue
		}
		start(r)
	}
	return &wg
}

// provider connects to a member's model provider with orchy's key, read from
// the Keychain for each wake so a new key works at once.
func provider(p pb.Provider) (model.Provider, error) {
	switch p {
	case pb.Provider_PROVIDER_ANTHROPIC:
		key, err := keys.Get("anthropic")
		if err != nil {
			return nil, err
		}
		return model.NewAnthropic(key, nil), nil
	case pb.Provider_PROVIDER_OPENAI:
		key, err := keys.Get("openai")
		if err != nil {
			return nil, err
		}
		return model.NewOpenAI(key, nil), nil
	}
	return nil, errors.New("orchy connects only to Anthropic and OpenAI; choose one for this agent in Crew")
}

// firstName is the first name of whoever's account this is, or nothing if it
// has none.
func firstName() string {
	me, err := user.Current()
	if err != nil {
		return ""
	}
	name, _, _ := strings.Cut(strings.TrimSpace(me.Name), " ")
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !strings.ContainsRune("-'’.", r) }) {
		return ""
	}
	return name
}
