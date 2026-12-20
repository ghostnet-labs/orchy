package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// throwaway is an installation of its own: another label, port and folders.
func throwaway(t *testing.T) (*setup, *bytes.Buffer) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	var out bytes.Buffer
	return &setup{label: "com.ghostnet.orchyd.test-" + strconv.Itoa(os.Getpid()), addr: addr, bin: filepath.Join(dir, "it's a <bin>"), out: &out,
		app: filepath.Join(dir, "apps", "Orchy.app"), plist: filepath.Join(dir, "agent.plist"), home: filepath.Join(dir, "data", "home"), log: filepath.Join(dir, "logs", "orchyd.log"), args: []string{"--addr", addr, "--data-dir", filepath.Join(dir, "data")},
		build: func(string) error { return errors.New("no compiler") }}, &out
}

func TestTheAgentFileIsValid(t *testing.T) {
	s, _ := throwaway(t)
	if err := os.WriteFile(s.plist, s.agentFile(), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("plutil", "-extract", "ProgramArguments.0", "raw", s.plist).CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != filepath.Join(s.bin, "orchyd") {
		t.Errorf("%v: %s", err, got)
	}
}

func TestInstallingStopsBeforeItChangesAnything(t *testing.T) {
	s, _ := throwaway(t)
	if err := s.install(false); err == nil || !strings.Contains(err.Error(), "no compiler") {
		t.Errorf("a failed build: %v", err)
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := s.install(false); err == nil || !strings.Contains(err.Error(), "already using") {
		t.Errorf("over something on its port: %v", err)
	}
	left, _ := os.ReadDir(s.bin)
	if _, err := os.Stat(s.plist); err == nil || len(left) > 0 {
		t.Errorf("left behind: %v, plist %v", left, err)
	}
}
