package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"github.com/ghostnet-labs/orchy/internal/follow"
	"github.com/ghostnet-labs/orchy/internal/programs"
)

var ofArg = regexp.MustCompile(`<string>-of</string>\s*<string>([^<]+)</string>`)

// follows reads from the login agent whether this Mac follows another.
func (s *setup) follows() {
	b, err := os.ReadFile(s.plist)
	if err != nil {
		return
	}
	if m := ofArg.FindSubmatch(b); m != nil {
		s.of, _ = follow.Address(string(m[1]))
	}
}

// join puts orchy on this Mac to work with the rooms of an orchyd on another.
// from is a folder its programs are already in, as the installer leaves them;
// without one they are fetched.
func (s *setup) join(address, from string) error {
	of, err := follow.Address(address)
	if err != nil {
		return err
	}
	if _, err := os.Stat(s.plist); err == nil && s.of == nil {
		return errors.New("this Mac runs orchy's rooms itself, so there is nothing to join")
	}
	s.of, s.args = of, append(s.args, "-of", of.String())
	s.build = func(to string) error {
		if from == "" {
			resp, err := http.Get(of.String() + "/mac.tar.gz")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("%s answered %s", of.Host, resp.Status)
			}
			return programs.Unpack(resp.Body, to)
		}
		return os.CopyFS(to, os.DirFS(from))
	}
	if err := os.MkdirAll(filepath.Dir(s.home), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.home, []byte(of.String()+"\n"), 0o600); err != nil {
		return err
	}
	if err := s.install(true); err != nil {
		return err
	}
	s.say("orchy on this Mac now works with the rooms on %s, and keeps itself up to date.", of.Host)
	if p, err := exec.LookPath("orchy"); err != nil || p != filepath.Join(s.bin, "orchy") {
		s.say("  For the orchy command, add this to ~/.zprofile and open a new Terminal window: export PATH=\"$HOME/.local/bin:$PATH\"")
	}
	if s.open != nil {
		return s.open(follow.Page(of, ""))
	}
	return nil
}
