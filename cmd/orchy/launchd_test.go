package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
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
