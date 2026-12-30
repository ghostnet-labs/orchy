// Package setup gets a Mac ready to run orchy's rooms: the programs their VMs
// need, the images those start from, and the sign-ins. Each part says how it
// is by looking, so that it can be left and taken up again at any time.
package setup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ghostnet-labs/orchy/images"
)

// Part is one thing a Mac needs, as it is now.
type Part struct {
	Ready   bool   `json:"ready"`
	Busy    bool   `json:"busy"`
	Doing   string `json:"doing"`   // while busy: what it is at
	Problem string `json:"problem"` // why it last stopped
	Name    string `json:"name"`    // who is signed in, for a sign-in
	Code    string `json:"code"`    // to type in the browser, for a sign-in
	Link    string `json:"link"`    // where to type it
}

// Setup is one Mac's, and what is under way on it.
type Setup struct {
	ctx  context.Context
	home string

	mu   sync.Mutex
	jobs map[string]*Part

	ghMu   sync.Mutex // who is signed in is asked over the network, so not every time
	ghName string
	ghAt   time.Time
}

// New is for this Mac. What it starts ends with ctx.
func New(ctx context.Context) *Setup {
	home, _ := os.UserHomeDir()
	return &Setup{ctx: ctx, home: home, jobs: map[string]*Part{}}
}

// Busy says whether something is being set up.
func (s *Setup) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.Busy {
			return true
		}
	}
	return false
}

func (s *Setup) bin(name string) string { return filepath.Join(s.home, ".local", "bin", name) }

// find is a program on PATH or where orchy puts them, or "".
func (s *Setup) find(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	if _, err := os.Stat(s.bin(name)); err == nil {
		return s.bin(name)
	}
	return ""
}

// job is a part's last or present work, with whether it is ready filled in.
func (s *Setup) job(name string, ready bool) Part {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Part{}
	if j := s.jobs[name]; j != nil {
		p = *j
	}
	if p.Ready = ready && !p.Busy; p.Ready {
		p.Problem = ""
	}
	return p
}

// start does a part's work in the background, once at a time.
func (s *Setup) start(name string, do func(ctx context.Context, say func(func(*Part))) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[name]; j != nil && j.Busy {
		return
	}
	j := &Part{Busy: true, Doing: "starting"}
	s.jobs[name] = j
	say := func(change func(*Part)) {
		s.mu.Lock()
		defer s.mu.Unlock()
		change(j)
	}
	go func() {
		err := do(s.ctx, say)
		say(func(p *Part) {
			p.Busy, p.Doing, p.Code, p.Link = false, "", "", ""
			if err != nil {
				p.Problem = err.Error()
			}
		})
	}()
}

// ---- What VMs run on ----

// download is something orchy fetches, at the version it was tried with.
type download struct{ url, sum string }

var (
	tart    = download{"https://github.com/openai/tart/releases/download/2.43.0/tart.tar.gz", "5816bc7d7c292bea1255a0f6a394d3765b07fe776ed899cf8e8de4459a2c1411"}
	softnet = download{"https://github.com/openai/softnet/releases/download/0.26.0/softnet.tar.gz", "8469759f9cdfaaba52a150b629877985129308461702bc074c3ad7727837db82"}
	gh      = download{"https://github.com/cli/cli/releases/download/v2.108.0/gh_2.108.0_macOS_arm64.zip", "1d64e18a3b08c9c22109179b4c7e71efee59851afdcf36a67f0dbedbb77dc509"}
)

// softnetSum is of the program itself, checked again as it is given root.
const softnetSum = "2ea5572268f814317bc3944d1352032f1f4dafe00bfe453eefc64e9dc32627a3"

// MinVMs is the first macOS whose VMs can be kept off the network.
const MinVMs = 26

// MacOS is this Mac's major version.
func MacOS() int {
	out, _ := exec.Command("sw_vers", "-productVersion").Output()
	n, _ := strconv.Atoi(strings.Split(strings.TrimSpace(string(out)), ".")[0])
	return n
}

// Tools are Tart, which runs the VMs, and Softnet, which keeps them off the
// network and needs root to make its network interface.
func (s *Setup) Tools() Part {
	soft := s.find("softnet")
	root := false
	if info, err := os.Stat(soft); err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		root = ok && st.Uid == 0 && info.Mode()&os.ModeSetuid != 0
	}
	p := s.job("tools", s.find("tart") != "" && root)
	if v := MacOS(); v < MinVMs && !p.Ready {
		p.Problem = fmt.Sprintf("Rooms that work on code need macOS %d or later, and this is %d. Update macOS first.", MinVMs, v)
	}
	return p
}

// GetTools installs what is missing of them. macOS asks the person for their
// password, in its own window, to let Softnet have root.
func (s *Setup) GetTools() {
	s.start("tools", func(ctx context.Context, say func(func(*Part))) error {
		doing := func(text string) { say(func(p *Part) { p.Doing = text }) }
		if MacOS() < MinVMs {
			return nil // Tools says so
		}
		tmp, err := os.MkdirTemp("", "orchy-tools-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if err := os.MkdirAll(filepath.Dir(s.bin("")), 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(s.bin(""), 0o755); err != nil {
			return err
		}
		if s.find("tart") == "" {
			doing("downloading Tart")
			if err := tart.untar(ctx, tmp, "tart.app"); err != nil {
				return err
			}
			apps := filepath.Join(s.home, "Applications")
			if err := os.MkdirAll(apps, 0o755); err != nil {
				return err
			}
			app := filepath.Join(apps, "tart.app")
			if err := errors.Join(os.RemoveAll(app), exec.CommandContext(ctx, "mv", filepath.Join(tmp, "tart.app"), app).Run()); err != nil {
				return err
			}
			os.Remove(s.bin("tart"))
			if err := os.Symlink(filepath.Join(app, "Contents", "MacOS", "tart"), s.bin("tart")); err != nil {
				return err
			}
		}
		if s.toolsReady() {
			return nil
		}
		doing("downloading Softnet")
		if err := softnet.untar(ctx, tmp, "softnet"); err != nil {
			return err
		}
		doing("waiting for your Mac password, in the window macOS shows")
		// What gets root is checked by root, in a folder only root can change: a
		// program of the person's could swap it otherwise.
		script := fmt.Sprintf(`set -e; d=$(mktemp -d); trap 'rm -rf "$d"' EXIT; cp %[1]s "$d/softnet"; echo "%[2]s  $d/softnet" | shasum -a 256 -c - >/dev/null; chown root:staff "$d/softnet"; chmod 4755 "$d/softnet"; mv -f "$d/softnet" %[3]s`,
			quote(filepath.Join(tmp, "softnet")), softnetSum, quote(s.bin("softnet")))
		out, err := exec.CommandContext(ctx, "osascript", "-e", "on run argv", "-e",
			`do shell script (item 1 of argv) with prompt "orchy needs your password once, to install the program that keeps its virtual machines off your network." with administrator privileges`,
			"-e", "end run", "--", script).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "-128") || len(out) == 0 {
				return errors.New("The password window was closed, so Softnet isn't installed. Try again when you're ready.")
			}
			return fmt.Errorf("Softnet couldn't be installed: %s", strings.TrimSpace(string(out)))
		}
		return nil
	})
}

func (s *Setup) toolsReady() bool {
	info, err := os.Stat(s.find("softnet"))
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && info.Mode()&os.ModeSetuid != 0
}

func quote(x string) string { return "'" + strings.ReplaceAll(x, "'", `'\''`) + "'" }

// get fetches a download whole and checks that it is the one it was.
func (d download) get(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s can't be downloaded: is this Mac online?", filepath.Base(d.url))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s can't be downloaded: %s", filepath.Base(d.url), resp.Status)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != d.sum {
		return nil, fmt.Errorf("%s isn't the file it should be, so it wasn't used", filepath.Base(d.url))
	}
	return b, nil
}

func (d download) untar(ctx context.Context, to, what string) error {
	b, err := d.get(ctx)
	if err != nil {
		return err
	}
	c := exec.CommandContext(ctx, "tar", "-xzf", "-", "-C", to, what)
	c.Stdin = bytes.NewReader(b)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s can't be unpacked: %s", what, out)
	}
	return nil
}

// ---- Images ----

// golden are the images' names, as internal/hands clones them.
var golden = map[string]string{"linux": "orchy-linux", "macos": "orchy-macos-golden"}

// Image is the one Linux or macOS rooms start from.
func (s *Setup) Image(kind string) Part {
	ready := false
	if t := s.find("tart"); t != "" {
		ready = exec.Command(t, "get", golden[kind]).Run() == nil
	}
	return s.job(kind, ready)
}

var lineOfStep = regexp.MustCompile(`^== (.+?)(?: \(\d\d:\d\d:\d\d\))?$`)

// BuildImage makes one, once the tools are there. It takes a few minutes for
// Linux; macOS is a download of 35 GB first.
func (s *Setup) BuildImage(kind string) {
	if golden[kind] == "" {
		return
	}
	s.start(kind, func(ctx context.Context, say func(func(*Part))) error {
		for !(s.find("tart") != "") {
			if p := s.Tools(); !p.Busy {
				return errors.New("Tart isn't installed yet")
			}
			say(func(p *Part) { p.Doing = "waiting for the tools" })
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		dir, err := os.MkdirTemp("", "orchy-images-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := images.Unpack(dir); err != nil {
			return err
		}
		c := exec.CommandContext(ctx, "/bin/bash", filepath.Join(dir, "build.sh"), kind)
		c.Env = append(os.Environ(), "PATH="+s.bin("")+":"+os.Getenv("PATH"))
		out, in, err := os.Pipe()
		if err != nil {
			return err
		}
		defer out.Close()
		c.Stdout, c.Stderr = in, in
		if err := c.Start(); err != nil {
			in.Close()
			return err
		}
		in.Close()
		step, last := "downloading the base image", ""
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 1<<20)
		lines.Split(anyLine)
		over := make(chan struct{})
		go func() {
			defer close(over)
			for lines.Scan() {
				text := strings.TrimSpace(lines.Text())
				if text == "" {
					continue
				}
				last = text
				if m := lineOfStep.FindStringSubmatch(text); m != nil {
					step, text = m[1], ""
				}
				if r := []rune(text); len(r) > 90 {
					text = string(r[:90]) + "…"
				}
				say(func(p *Part) { p.Doing = strings.TrimSuffix(step+": "+text, ": ") })
			}
		}()
		err = c.Wait()
		select { // a VM left running may hold the pipe open
		case <-over:
		case <-time.After(2 * time.Second):
		}
		if err != nil {
			return fmt.Errorf("it stopped at %q: %s", step, last)
		}
		return nil
	})
}

// anyLine splits where progress bars start over, too.
func anyLine(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// ---- GitHub ----

// GitHub is who is signed in, for pull requests and private repositories.
func (s *Setup) GitHub() Part {
	s.ghMu.Lock()
	defer s.ghMu.Unlock()
	if s.ghName == "" || time.Since(s.ghAt) > 10*time.Minute {
		s.ghName = ""
		if p := s.find("gh"); p != "" {
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, p, "api", "user", "--jq", ".login").Output()
			if err == nil {
				s.ghName, s.ghAt = strings.TrimSpace(string(out)), time.Now()
			}
		}
	}
	p := s.job("github", s.ghName != "")
	p.Name = s.ghName
	return p
}

var (
	ghCode = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
	ghLink = regexp.MustCompile(`https://github\.com/login/device\S*`)
)

// SignIn gets GitHub's command if this Mac lacks it, and has the person type a
// code on GitHub's own page.
func (s *Setup) SignIn() {
	s.start("github", func(ctx context.Context, say func(func(*Part))) error {
		if s.find("gh") == "" {
			say(func(p *Part) { p.Doing = "downloading GitHub's command" })
			b, err := gh.get(ctx)
			if err != nil {
				return err
			}
			if err := unzip(b, "/bin/gh", s.bin("gh")); err != nil {
				return err
			}
		}
		program := s.find("gh")
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, program, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web", "--scopes", "workflow")
		out, err := c.StderrPipe()
		if err != nil {
			return err
		}
		if err := c.Start(); err != nil {
			return err
		}
		last := ""
		for lines := bufio.NewScanner(out); lines.Scan(); {
			last = lines.Text()
			say(func(p *Part) {
				if x := ghCode.FindString(last); x != "" {
					p.Code, p.Doing = x, "waiting for you on GitHub"
				}
				if x := ghLink.FindString(last); x != "" {
					p.Link = x
				}
			})
		}
		if err := c.Wait(); err != nil {
			return fmt.Errorf("GitHub didn't sign you in: %s", last)
		}
		return exec.CommandContext(ctx, program, "auth", "setup-git").Run()
	})
}

// unzip takes the one file whose name ends so out of an archive.
func unzip(b []byte, ending, to string) error {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ending) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		w, err := os.OpenFile(to+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			w.Close()
			return err
		}
		return errors.Join(w.Close(), os.Rename(to+".new", to))
	}
	return fmt.Errorf("there is no %s in it", ending)
}

// Author is whose name the crew's commits are made under.
func (s *Setup) Author() (name, email string) {
	get := func(key string) string {
		out, _ := exec.Command("git", "config", "--global", key).Output()
		return strings.TrimSpace(string(out))
	}
	return get("user.name"), get("user.email")
}

// SetAuthor sets it for git on this Mac.
func (s *Setup) SetAuthor(name, email string) error {
	if name = strings.TrimSpace(name); name == "" || !strings.Contains(email, "@") {
		return errors.New("give a name and an email address")
	}
	return errors.Join(exec.Command("git", "config", "--global", "user.name", name).Run(), exec.Command("git", "config", "--global", "user.email", strings.TrimSpace(email)).Run())
}

// ---- Repositories ----

var onGitHub = regexp.MustCompile(`github\.com[:/]([\w.-]+/[\w.-]+?)(?:\.git)?/?$`)

// Repo is the clone a room that came from another Mac looks for here.
func (s *Setup) Repo(path string) Part {
	_, err := os.Stat(filepath.Join(path, ".git"))
	return s.job("repo "+path, err == nil)
}

// Clone puts it there, from where the other Mac's came from.
func (s *Setup) Clone(path, from string) {
	s.start("repo "+path, func(ctx context.Context, say func(func(*Part))) error {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s is there already, and isn't a repository", path)
		}
		if from == "" {
			return errors.New("the other Mac's clone had no origin. Put the repository there yourself")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		say(func(p *Part) { p.Doing = "cloning" })
		c := exec.CommandContext(ctx, "git", "clone", "--quiet", "--", from, path)
		if m := onGitHub.FindStringSubmatch(from); m != nil && s.GitHub().Ready { // with their sign-in, whatever the address was
			c = exec.CommandContext(ctx, s.find("gh"), "repo", "clone", m[1], path, "--", "--quiet")
		} else if m != nil { // a public one needs none, nor an SSH key this Mac lacks
			c = exec.CommandContext(ctx, "git", "clone", "--quiet", "--", "https://github.com/"+m[1]+".git", path)
		}
		c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("it couldn't be cloned: %s", strings.TrimSpace(string(out)))
		}
		return nil
	})
}
