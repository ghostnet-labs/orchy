package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/backup"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/release"
	"github.com/ghostnet-labs/orchy/internal/room"
	"github.com/ghostnet-labs/orchy/internal/server"
)

// With ORCHY_LAUNCHD=1, a real login agent under a label, port and folders of
// its own, beside the person's, with no rooms in it. It is removed at the end.
func TestARealLoginAgent(t *testing.T) {
	if os.Getenv("ORCHY_LAUNCHD") == "" {
		t.Skip("set ORCHY_LAUNCHD=1 to run a real login agent")
	}
	s, out := throwaway(t)
	broken := s.build
	build := func(to string) error {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(to, "orchyd"), "../orchyd").CombinedOutput(); err != nil {
			return fmt.Errorf("%v\n%s", err, out)
		}
		return nil
	}
	s.build = build
	t.Cleanup(func() { s.stop() })
	if err := s.install(false); err != nil {
		log, _ := os.ReadFile(s.log)
		t.Fatalf("%v\n%s", err, log)
	}
	_, first, _ := s.loaded()
	pid, err := strconv.Atoi(first)
	if err != nil {
		t.Fatal(err)
	}

	// It comes back after a crash.
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	again := ""
	err = errors.New("not yet")
	for i := 0; i < 60 && (err != nil || again == "" || again == first); i++ {
		time.Sleep(500 * time.Millisecond)
		_, again, _ = s.loaded()
		_, err = s.rooms()
	}
	if err != nil || again == first {
		t.Fatalf("it didn't come back: %v, process %q then %q", err, first, again)
	}

	// A build that fails leaves it running; one that works replaces it.
	s.build = broken
	if err := s.install(false); err == nil {
		t.Error("a failed build passed")
	}
	if _, now, _ := s.loaded(); now != again {
		t.Error("a failed build stopped it")
	}
	s.build = build
	if err := s.install(false); err != nil {
		t.Fatal(err)
	}
	if _, now, _ := s.loaded(); now == again {
		t.Error("an update left the old one running")
	}
	out.Reset()
	if err := s.status(); err != nil || !strings.Contains(out.String(), "is running at http://"+s.addr) {
		t.Errorf("%v: %s", err, out)
	}

	if err := s.uninstall(); err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := s.loaded(); ok {
		t.Error("the agent is still loaded")
	}
	left, _ := os.ReadDir(s.bin)
	if _, err := os.Stat(s.plist); err == nil || len(left) > 0 {
		t.Errorf("left behind: %v, plist %v", left, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.plist), "data")); err != nil {
		t.Error("the rooms are gone")
	}
}

// A release takes the place of the one that runs, and one that doesn't hold is
// gone back from, however broken it is.
func TestAReleaseThatDoesNotHoldIsGoneBackFrom(t *testing.T) {
	if os.Getenv("ORCHY_LAUNCHD") == "" {
		t.Skip("set ORCHY_LAUNCHD=1 to run a real login agent")
	}
	s, _ := throwaway(t)
	s.watch = 5 * time.Second
	build := func(tag string) func(to string) error {
		return func(to string) error {
			if out, err := exec.Command("go", "build", "-ldflags", "-X main.version="+tag, "-o", filepath.Join(to, "orchyd"), "../orchyd").CombinedOutput(); err != nil {
				return fmt.Errorf("%v\n%s", err, out)
			}
			return nil
		}
	}
	s.build = build("v1.0")
	t.Cleanup(func() { s.stop() })
	if err := s.install(false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(s.home), "update")
	next := func(fill func(to string) error) string {
		to := filepath.Join(dir, "next")
		os.RemoveAll(to)
		if err := errors.Join(os.MkdirAll(to, 0o700), fill(to)); err != nil {
			t.Fatal(err)
		}
		return to
	}
	script := func(text string) func(string) error {
		return func(to string) error {
			return os.WriteFile(filepath.Join(to, "orchyd"), []byte("#!/bin/sh\n"+text), 0o755)
		}
	}
	for _, x := range []struct {
		tag, runs, state, why string
		fill                  func(string) error
	}{
		{"v2.0", "v2.0", release.Held, "", build("v2.0")},
		{"v3.0", "v2.0", release.Back, "the rooms are gone", script("echo the rooms are gone; exit 1")},
		{"v4.0", "v2.0", release.Back, "", script("sleep 600")},
	} {
		if err := s.swap(next(x.fill), x.tag); err != nil {
			t.Errorf("%s: %v", x.tag, err)
		}
		is, err := programs.Release(t.Context(), filepath.Join(s.bin, "orchyd"))
		if err != nil || is != x.runs {
			t.Errorf("after %s it is %q, %v", x.tag, is, err)
		}
		if _, err := s.rooms(); err != nil {
			t.Errorf("after %s it doesn't answer: %v", x.tag, err)
		}
		if l := release.Read(dir); l.State != x.state || l.Tag != x.tag || !strings.Contains(l.Why, x.why) {
			t.Errorf("after %s: %+v", x.tag, l)
		}
	}
}

// studioOf is an orchyd on another Mac, with the rooms in a data folder.
func studioOf(t *testing.T, data string, ln net.Listener, from string) (stop func()) {
	srv, err := server.New(data, nil)
	if err != nil {
		t.Error(err)
		return func() {}
	}
	srv.Programs = from
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { srv.Serve(ctx, ln); srv.Close(); close(over) }()
	stop = func() { cancel(); <-over }
	t.Cleanup(stop)
	return stop
}

// Another Mac joins, works with the rooms there, and becomes each new version.
func TestAMacThatFollows(t *testing.T) {
	if os.Getenv("ORCHY_LAUNCHD") == "" {
		t.Skip("set ORCHY_LAUNCHD=1 to run a real login agent")
	}
	version := func(flags string) string {
		t.Helper()
		dir := t.TempDir()
		for _, name := range []string{"orchyd", "orchy"} {
			if out, err := exec.Command("go", "build", "-ldflags", flags, "-o", filepath.Join(dir, name), "../"+name).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		return dir
	}
	data, first, second := t.TempDir(), version(""), version("-s")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := ln.Addr().String()
	studio := func(ln net.Listener, from string) func() { return studioOf(t, data, ln, from) }
	if r, err := room.Open(filepath.Join(data, "nova.sqlite"), "nova"); err != nil {
		t.Fatal(err)
	} else {
		r.Append(t.Context(), &pb.Event{ActorId: "you", Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: "Nova"}}})
		r.Close()
		os.MkdirAll(filepath.Join(data, "rooms"), 0o700)
		os.Rename(filepath.Join(data, "nova.sqlite"), filepath.Join(data, "rooms", "nova.sqlite"))
	}
	stop := studio(ln, first)

	s, out := throwaway(t)
	t.Cleanup(func() { s.stop() })
	if err := s.join("http://"+at, ""); err != nil {
		log, _ := os.ReadFile(s.log)
		t.Fatalf("%v\n%s", err, log)
	}
	_, was, _ := s.loaded()
	if err := s.send("", &pb.Command{Action: &pb.Command_PauseAll{PauseAll: &pb.PauseAll{}}}); err != nil {
		t.Errorf("a command there: %v", err)
	}
	again := *s
	again.of = nil
	again.follows()
	if again.of == nil || again.of.Host != at {
		t.Error("it doesn't know that it follows")
	}

	stop()
	if _, err := s.rooms(); err == nil || !strings.Contains(err.Error(), "can't be reached") {
		t.Errorf("with the other Mac away: %v", err)
	}
	if ln, err = net.Listen("tcp", at); err != nil {
		t.Fatal(err)
	}
	defer studio(ln, second)()
	want, _ := programs.Version(filepath.Join(second, "orchyd"))
	got, now := "", was
	for i := 0; i < 120 && (got != want || now == was || now == "" || err != nil); i++ {
		time.Sleep(500 * time.Millisecond)
		got, _ = programs.Version(filepath.Join(s.bin, "orchyd"))
		_, now, _ = s.loaded()
		_, err = s.rooms()
	}
	if got != want || now == was || err != nil {
		log, _ := os.ReadFile(s.log)
		t.Fatalf("it wasn't updated: process %s then %s, %v\n%s", was, now, err, log)
	}

	// The other Mac breaks. This one kept a copy, and puts it on a new one.
	backups := filepath.Join(filepath.Dir(s.home), "backups")
	for i := 0; i < 60 && backup.Newest(backups) == nil; i++ {
		time.Sleep(time.Second)
	}
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	newest := t.TempDir()
	fresh, err := server.New(newest, nil)
	if err != nil {
		t.Fatal(err)
	}
	// It starts again with the rooms, as launchd would have it.
	ctx, over := context.WithCancel(context.Background())
	fresh.Restart = over
	up := make(chan struct{})
	go func() {
		fresh.Serve(ctx, ln2)
		fresh.Close()
		ln, err := net.Listen("tcp", ln2.Addr().String())
		if err == nil {
			studioOf(t, newest, ln, "")
		}
		close(up)
	}()
	s.in = strings.NewReader("yes\n")
	out.Reset()
	if err := s.join("http://"+ln2.Addr().String(), second); err != nil || !strings.Contains(out.String(), "has a copy of") || !strings.Contains(out.String(), "Done.") {
		t.Fatalf("%v: %s", err, out)
	}
	<-up
	if rooms, err := s.rooms(); err != nil || len(rooms) != 1 || rooms[0].Name != "Nova" {
		t.Errorf("the new Mac has %+v, %v", rooms, err)
	}

	out.Reset()
	if err := s.uninstall(); err != nil || !strings.Contains(out.String(), "carry on") {
		t.Errorf("%v: %s", err, out)
	}
	if _, err := os.Stat(s.home); err == nil {
		t.Error("the app would still look for the other Mac")
	}
}
