package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/backup"
	"github.com/ghostnet-labs/orchy/internal/follow"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/server"
)

var ofArg = regexp.MustCompile(`<string>-of</string>\s*<string>([^<]+)</string>`)

// follows works out whether this Mac follows another: its login agent or its
// data folder says so.
func (s *setup) follows() {
	given := ""
	if b, err := os.ReadFile(s.plist); err == nil {
		if m := ofArg.FindSubmatch(b); m != nil {
			given = string(m[1])
		}
	}
	s.of, _ = follow.Following(filepath.Dir(s.home), given)
}

// place installs the programs in a folder, as bootstrap.sh leaves them, and
// opens orchy's own page, where the rest is set up.
func (s *setup) place(from string) error {
	s.build = func(to string) error { return os.CopyFS(to, os.DirFS(from)) }
	s.wizard = s.of == nil
	if err := s.install(true); err != nil {
		return err
	}
	s.say("orchy is installed, and starts when you log in.")
	s.pathHint()
	if s.of != nil || s.open == nil {
		return nil
	}
	s.say("Opening http://%s in your browser. Everything else is set up there.", s.addr)
	return s.open("http://" + s.addr + "/")
}

func (s *setup) pathHint() {
	if p, err := exec.LookPath("orchy"); err != nil || p != filepath.Join(s.bin, "orchy") {
		s.say("  For the orchy command, add this to ~/.zprofile and open a new Terminal window: export PATH=\"$HOME/.local/bin:$PATH\"")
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
	data := filepath.Dir(s.home)
	if rooms, _ := filepath.Glob(filepath.Join(data, "rooms", "*.sqlite")); len(rooms) > 0 && s.of == nil {
		return errors.New("this Mac runs orchy's rooms itself, so there is nothing to join")
	}
	if from == "" {
		s.build = func(to string) error {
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
	} else {
		s.build = func(to string) error { return os.CopyFS(to, os.DirFS(from)) }
	}
	s.of = of
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.home, []byte(of.String()+"\n"), 0o600); err != nil {
		return err
	}
	if err := s.install(true); err != nil {
		return err
	}
	s.say("orchy on this Mac now works with the rooms on %s, and keeps itself up to date.", of.Host)
	s.pathHint()
	if err := s.offer(of, filepath.Join(data, "backups")); err != nil {
		s.say("  The copy of your rooms wasn't put there: %v", err)
	}
	if s.open != nil {
		return s.open(follow.Page(of, ""))
	}
	return nil
}

// offer has a Mac that kept a copy of the rooms put them on a new one that has
// none, if the person says so.
func (s *setup) offer(of *url.URL, kept string) error {
	k := backup.Newest(kept)
	if k == nil {
		return nil
	}
	resp, err := http.Get(of.String() + "/api/host")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var h server.Host
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&h) != nil || len(h.Rooms) > 0 {
		return nil
	}
	s.say("\n%s has no rooms yet. This Mac has a copy of %s from %s: %s.", h.Mac, k.Mac, k.At.Local().Format("January 2 at 3:04 PM"), strings.Join(k.Rooms, ", "))
	if !s.yes("Put them there? Type yes: ") {
		s.say("Left alone. To do it later, run this again.")
		return nil
	}
	if err := s.putBack(k.Path); err != nil {
		return err
	}
	s.say("Done. %s works on them from now on, and if %s comes back, it stops.", h.Mac, k.Mac)
	return nil
}

// yes asks the person, who may have piped this program's installer into sh.
func (s *setup) yes(question string) bool {
	in := s.in
	if in == nil {
		tty, err := os.Open("/dev/tty")
		if err != nil {
			return false
		}
		defer tty.Close()
		in = tty
	}
	fmt.Fprint(s.out, question)
	said, _ := bufio.NewReader(in).ReadString('\n')
	return strings.TrimSpace(strings.ToLower(said)) == "yes"
}

// putBack gives a backup to the orchyd this Mac has or follows, which must have
// no rooms, and waits until it is back with them.
func (s *setup) putBack(path string) error {
	m, err := backup.Read(path)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	resp, err := http.Post("http://"+s.addr+"/api/restore", "application/gzip", f)
	if err != nil {
		return fmt.Errorf("orchyd doesn't answer at http://%s; see orchy --status", s.addr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	for range 60 {
		time.Sleep(time.Second)
		if rooms, err := s.rooms(); err == nil && len(rooms) >= len(m.Rooms) {
			return nil
		}
	}
	return errors.New("it took them, but hasn't started again yet; see orchy --status")
}

// save writes the rooms as they are now to a file.
func (s *setup) save(path string) error {
	resp, err := http.Get("http://" + s.addr + "/api/backup")
	if err != nil {
		return fmt.Errorf("orchyd doesn't answer at http://%s; see orchy --status", s.addr)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body)
	if err = errors.Join(err, f.Close()); err == nil {
		var m backup.Manifest
		if m, err = backup.Read(path); err == nil {
			s.say("Saved %s to %s. Keys aren't in it.", strings.Join(m.Rooms, ", "), path)
			return nil
		}
	}
	os.Remove(path)
	return err
}

// fromRelease gets the newest release, for a Mac that has no checkout.
func (s *setup) fromRelease(to string) error {
	const repo = "ghostnet-labs/orchy"
	s.say("Getting the newest orchy from github.com/%s", repo)
	path := filepath.Join(to, "orchy.tar.gz")
	defer os.Remove(path)
	if exec.Command("curl", "-fsSL", "-o", path, "https://github.com/"+repo+"/releases/latest/download/orchy.tar.gz").Run() != nil {
		gh, err := exec.LookPath("gh")
		if err != nil {
			gh = filepath.Join(s.bin, "gh")
		}
		if out, err := exec.Command(gh, "release", "download", "--repo", repo, "--pattern", "orchy.tar.gz", "--dir", to, "--clobber").CombinedOutput(); err != nil {
			return fmt.Errorf("it can't be downloaded: %s", strings.TrimSpace(string(out)+" "+err.Error()))
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return programs.Unpack(f, to)
}
