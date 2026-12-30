package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/notify"
	"github.com/ghostnet-labs/orchy/internal/programs"
	"github.com/ghostnet-labs/orchy/internal/release"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// setup is one installation: the person's, or a throwaway one in tests.
type setup struct {
	label   string // the login agent's
	addr    string
	bin     string   // where the programs go
	app     string   // the app that shows notifications
	plist   string   // the login agent's file
	log     string   // what orchyd prints
	args    []string // orchyd's, beyond the defaults
	home    string   // where the app reads which orchyd it is for, if not this Mac's
	of      *url.URL // the orchyd on another Mac this one follows, if it does
	out     io.Writer
	wizard  bool                    // the page sets the rest up
	release string                  // what this is built as, for others; "" from a checkout on this Mac
	watch   time.Duration           // how long an update is watched before it stays; 0 for a minute
	in      io.Reader               // where the person answers; nil for their terminal
	build   func(to string) error   // puts the programs in a folder
	open    func(page string) error // shows a page to the person, in the app if it is there; nil not to
}

func standard() (*setup, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	const label = "com.ghostnet.orchyd"
	s := &setup{label: label, addr: "127.0.0.1:7477", bin: filepath.Join(home, ".local", "bin"), app: notify.App(), out: os.Stdout,
		plist: filepath.Join(home, "Library", "LaunchAgents", label+".plist"), home: filepath.Join(home, "Library", "Application Support", "orchy", "home"), log: filepath.Join(home, "Library", "Logs", "orchy", "orchyd.log")}
	s.build = s.fromCheckout
	s.open = func(page string) error {
		if _, err := os.Stat(s.app); err == nil { // which shows that page itself
			page = s.app
		}
		return exec.Command("open", page).Run()
	}
	s.follows()
	return s, nil
}

func (s *setup) say(format string, args ...any) { fmt.Fprintf(s.out, format+"\n", args...) }

func (s *setup) domain() string  { return fmt.Sprintf("gui/%d", os.Getuid()) }
func (s *setup) service() string { return s.domain() + "/" + s.label }

// ---- Building ----

// checkout finds orchy's source: around the current folder, or where this
// program was built from.
func checkout() (string, error) {
	isOrchy := func(dir string) bool {
		mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		return err == nil && bytes.HasPrefix(mod, []byte("module github.com/ghostnet-labs/orchy\n"))
	}
	if dir, err := os.Getwd(); err == nil {
		for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if isOrchy(dir) {
				return dir, nil
			}
		}
	}
	if source != "" && isOrchy(source) {
		return source, nil
	}
	return "", errors.New("run this from orchy's checkout; it is built from there")
}

func (s *setup) fromCheckout(to string) error {
	src, err := checkout()
	if err != nil && source == "" { // it came from a release, not a checkout
		return s.fromRelease(to)
	}
	if err != nil {
		return err
	}
	run := func(dir, name string, args ...string) error {
		c := exec.Command(name, args...)
		c.Dir = filepath.Join(src, dir)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("%s %s failed: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, out)
		}
		return nil
	}
	// Homebrew's rustup doesn't put cargo on PATH.
	os.Setenv("PATH", os.Getenv("PATH")+":/opt/homebrew/opt/rustup/bin")
	s.say("Building from %s", src)
	if _, err := os.Stat(filepath.Join(src, "web", "node_modules")); err != nil {
		if err := run("web", "npm", "ci"); err != nil {
			return err
		}
	}
	if err := run("web", "npm", "run", "build"); err != nil {
		return err
	}
	if err := run("", "go", "build", "-trimpath", "-ldflags", "-X 'main.version="+cmp.Or(s.release, release.Checkout)+"'", "-o", filepath.Join(to, "orchyd"), "./cmd/orchyd"); err != nil {
		return err
	}
	from := src
	if s.release != "" {
		from = ""
	}
	if err := run("", "go", "build", "-trimpath", "-ldflags", "-X 'main.source="+from+"'", "-o", filepath.Join(to, "orchy"), "./cmd/orchy"); err != nil {
		return err
	}
	if _, err := exec.LookPath("swiftc"); err != nil {
		s.say("  Skipped the notifications: they need Apple's Command Line Tools (xcode-select --install).")
	} else {
		app := filepath.Join(to, "app")
		for _, dir := range []string{"MacOS", "Resources"} {
			if err := os.MkdirAll(filepath.Join(app, "Contents", dir), 0o755); err != nil {
				return err
			}
		}
		// Listed as they are now: an installed orchy builds a newer checkout.
		files, err := filepath.Glob(filepath.Join(src, "mac", "*.swift"))
		if err != nil {
			return err
		}
		files = slices.DeleteFunc(files, func(f string) bool { return filepath.Base(f) == "icon.swift" }) // a tool of its own
		if err := run("mac", "swiftc", append([]string{"-O", "-swift-version", "5", "-target", "arm64-apple-macos14.0", "-o", filepath.Join(app, "Contents", "MacOS", "orchy-notify")}, files...)...); err != nil {
			return err
		}
		if err := run("mac", "cp", "Info.plist", filepath.Join(app, "Contents")); err != nil {
			return err
		}
		if err := run("mac", "cp", "orchy.icns", filepath.Join(app, "Contents", "Resources")); err != nil {
			return err
		}
		if s.release != "" { // what it is built with asks for its licences to go along
			if err := run("", "scripts/notices.py", filepath.Join(app, "Contents", "Resources", "Licenses.txt")); err != nil {
				return err
			}
		}
		if err := run("mac", "codesign", "--force", "--sign", "-", app); err != nil {
			return err
		}
	}
	if _, err := exec.LookPath("cargo"); err != nil {
		s.say("  Skipped orchy-tui, the terminal app: it needs Rust (brew install rustup).")
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil { // or it names this Mac's folders
		os.Setenv("RUSTFLAGS", "--remap-path-prefix="+home+"=~")
	}
	if err := run("tui", "cargo", "build", "--release", "--quiet"); err != nil {
		return err
	}
	built, err := os.ReadFile(filepath.Join(src, "tui", "target", "release", "orchy-tui"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(to, "orchy-tui"), built, 0o755)
}

// ---- The login agent ----

func (s *setup) agentFile() []byte {
	home, _ := os.UserHomeDir()
	esc := func(t string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(t))
		return b.String()
	}
	var args strings.Builder
	for _, a := range append([]string{filepath.Join(s.bin, "orchyd")}, s.args...) {
		args.WriteString("\n\t\t<string>" + esc(a) + "</string>")
	}
	// launchd's own PATH lacks Homebrew, where gh is, and ~/.local/bin, where
	// Tart and Softnet are. Interactive keeps it from slowing the rooms' VMs. A
	// room's VM is shut down from inside, which takes longer than the 20 seconds
	// launchd allows by default.
	path := filepath.Join(home, ".local", "bin") + ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + esc(s.label) + `</string>
	<key>ProgramArguments</key>
	<array>` + args.String() + `
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>` + esc(path) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>ExitTimeOut</key>
	<integer>60</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>` + esc(s.log) + `</string>
	<key>StandardErrorPath</key>
	<string>` + esc(s.log) + `</string>
</dict>
</plist>
`)
}

func launchctl(args ...string) (string, error) {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("launchctl %s: %s", args[0], strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

var (
	pidLine  = regexp.MustCompile(`(?m)^\tpid = (\d+)`)
	exitLine = regexp.MustCompile(`(?m)^\tlast exit code = (.+)`)
)

// loaded says whether launchd has the agent, and its process if it runs.
func (s *setup) loaded() (ok bool, pid, lastExit string) {
	out, err := launchctl("print", s.service())
	if err != nil {
		return false, "", ""
	}
	if m := pidLine.FindStringSubmatch(out); m != nil {
		pid = m[1]
	}
	if m := exitLine.FindStringSubmatch(out); m != nil {
		lastExit = m[1]
	}
	return true, pid, lastExit
}

// stop unloads the agent and waits until it is gone: launchctl returns before.
func (s *setup) stop() error {
	if ok, _, _ := s.loaded(); !ok {
		return nil
	}
	launchctl("bootout", s.service())
	for range 140 {
		if ok, _, _ := s.loaded(); !ok {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("orchyd didn't stop; see launchctl print " + s.service())
}

// rooms asks the running orchyd how its rooms are.
func (s *setup) rooms() ([]room.Summary, error) {
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get("http://" + s.addr + "/api/rooms")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { // following, and it can't be reached
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return nil, errors.New(strings.TrimSpace(string(msg)))
	}
	var out []room.Summary
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func (s *setup) install(now bool) error {
	ours, pid, _ := s.loaded()
	if ours && pid != "" && !now {
		if rooms, err := s.rooms(); err == nil {
			for _, r := range rooms {
				if r.Busy > 0 {
					return fmt.Errorf("agents are working in %s, and an update would cut them off. Run this again when they're done, or with --now", r.Name)
				}
			}
		}
	}
	if !ours { // something else there would make orchyd fail, again and again
		if c, err := net.DialTimeout("tcp", s.addr, time.Second); err == nil {
			c.Close()
			return fmt.Errorf("something is already using %s, perhaps an orchyd started by hand. Stop it first: lsof -nP -iTCP:%s -sTCP:LISTEN", s.addr, s.addr[strings.LastIndex(s.addr, ":")+1:])
		}
	}
	for _, dir := range []string{s.bin, filepath.Dir(s.app), filepath.Dir(s.plist), filepath.Dir(s.log)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// Built beside where it goes, so that putting it in place is one rename and
	// a failed build leaves what was there.
	fresh, err := os.MkdirTemp(s.bin, ".orchy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(fresh)
	if err := s.build(fresh); err != nil {
		return err
	}
	if err := s.stop(); err != nil {
		return err
	}
	if err := programs.Place(fresh, s.bin, s.app); err != nil {
		return err
	}
	if err := os.WriteFile(s.plist, s.agentFile(), 0o644); err != nil {
		return err
	}
	if err := s.start(); err != nil {
		return err
	}
	if s.wizard {
		return nil // its page goes through the rest
	}
	if s.of == nil {
		s.say("orchyd is running at http://%s, and starts when you log in.", s.addr)
		s.missing()
	}
	s.allowNotifications()
	return nil
}

// start has launchd run the agent, and waits until it answers.
func (s *setup) start() error {
	if _, err := launchctl("bootstrap", s.domain(), s.plist); err != nil {
		return err
	}
	for range 60 {
		if _, err := s.rooms(); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("orchyd was installed but doesn't answer at %s. What it printed is in %s", s.addr, s.log)
}

// allowNotifications has macOS ask the person, which it does only once.
func (s *setup) allowNotifications() {
	if _, err := os.Stat(s.app); err != nil {
		return
	}
	s.say("Decisions waiting on you show as notifications. If macOS asks whether orchy may send them, choose Allow.")
	if err := notify.Ask(context.Background(), s.app); err != nil {
		s.say("  They aren't on yet. Choose Allow on that request if it is still there, or turn them on in System Settings, Notifications, orchy.")
	}
}

// missing names what rooms need and this Mac lacks. orchyd runs without them.
func (s *setup) missing() {
	if !keys.Present("anthropic") {
		s.say("  No Anthropic key yet, so agents can't think. Add it with: %s\n  Where it asks for \"password data\", paste the key, not your Mac's password.", keys.Add("anthropic"))
	}
	for tool, why := range map[string]string{"tart": "rooms that work on code can't start their VM", "softnet": "rooms that work on code can't start their VM", "gh": "pull requests can't be opened"} {
		if _, err := exec.LookPath(tool); err != nil {
			if _, err := os.Stat(filepath.Join(s.bin, tool)); err != nil {
				s.say("  %s isn't installed, so %s.", tool, why)
			}
		}
	}
}

func (s *setup) uninstall() error {
	if err := s.stop(); err != nil {
		return err
	}
	for _, name := range programs.Names {
		if err := os.Remove(filepath.Join(s.bin, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.RemoveAll(s.app); err != nil {
		return err
	}
	if err := os.Remove(s.plist); err != nil && !os.IsNotExist(err) {
		return err
	}
	if s.of != nil {
		for _, path := range []string{s.home, filepath.Join(filepath.Dir(s.home), "touchid")} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		s.say("orchy is removed from this Mac. Your rooms carry on, on %s.", s.of.Host)
		return nil
	}
	s.say("orchyd is stopped and removed. Your rooms are still in ~/Library/Application Support/orchy, their VMs in Tart (tart list), and your keys in the Keychain.")
	return nil
}

func (s *setup) status() error {
	ok, pid, lastExit := s.loaded()
	rooms, err := s.rooms()
	switch {
	case !ok && err == nil:
		s.say("orchyd answers at http://%s, but isn't installed: it stops when whatever started it does. Install it with orchy --install.", s.addr)
	case !ok:
		return errors.New("orchyd isn't installed; install it with orchy --install")
	case err != nil && s.of != nil:
		return fmt.Errorf("orchy on %s doesn't answer. Is that Mac awake, and Tailscale on here? What was printed is in %s", s.of.Host, s.log)
	case err != nil:
		return fmt.Errorf("orchyd is installed but doesn't answer (last exit: %s). What it printed is in %s", lastExit, s.log)
	case s.of != nil:
		s.say("This Mac follows orchy on %s.", s.of.Host)
	default:
		s.say("orchyd is running at http://%s (process %s).", s.addr, pid)
	}
	for _, r := range rooms {
		if r.Archived {
			continue
		}
		l := fmt.Sprintf("  %s: ", r.Name)
		switch {
		case r.Paused:
			l += "paused"
		case r.Busy > 0:
			l += fmt.Sprintf("%d working", r.Busy)
		default:
			l += "idle"
		}
		if r.Needs > 0 {
			l += fmt.Sprintf(", %d waiting on you", r.Needs)
		}
		if r.Goal != "" {
			l += ", goal: " + r.Goal
		}
		s.say("%s", l)
	}
	return nil
}
