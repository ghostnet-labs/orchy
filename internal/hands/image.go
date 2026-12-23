package hands

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/vm"
)

// A Linux room's VMs are cloned from an image of its own: the golden one, with
// what its repository's lock files name and the room's setup commands already
// installed. It is built from the base branch alone, never from a VM an agent
// worked in, so no task can leave anything in it for the next goal.

// setupVersion goes up when the steps below change, so that images are rebuilt.
const setupVersion = "1"

// tryAgain is how soon an image that couldn't install something is built again.
const tryAgain = time.Hour

func imageName(room string) string { return "orchy-image-" + room }

// step is one thing an image installs.
type step struct{ name, script string }

// built is what orchyd remembers of a room's image.
type built struct {
	Key    string
	At     time.Time
	Failed bool // something in it couldn't be installed
}

// kinds are the lock files orchy knows, and how what they name is fetched into
// the caches that tasks install from. Each runs in the file's own folder.
var kinds = []struct {
	name, host string
	is         func(file string) bool
	first      string // once, before the others of its kind
	each       string
}{
	{"npm", "registry.npmjs.org", named("package-lock.json"), "", "npm ci --no-audit --no-fund"},
	// The build fills Go's cache too. It may need files that aren't in the
	// repository, so it is no failure if it can't finish.
	{"Go", goModules, named("go.mod"), "", "go mod download && { go build ./... >/dev/null 2>&1 || true; }"},
	{"Rust", "index.crates.io", named("Cargo.lock"), `if ! [ -x "$HOME/.cargo/bin/rustup" ]; then
	at=https://static.rust-lang.org/rustup/dist/$(uname -m)-unknown-linux-gnu/rustup-init
	cd "$(mktemp -d)"; curl -sSfO "$at"; curl -sSfO "$at.sha256"
	echo "$(cut -d' ' -f1 rustup-init.sha256)  rustup-init" | sha256sum -c -
	chmod +x rustup-init; ./rustup-init -y --no-modify-path --default-toolchain stable
fi`, "cargo fetch --locked"},
	{"Python", "pypi.org", func(f string) bool {
		return strings.HasPrefix(f, "requirements") && strings.HasSuffix(f, ".txt")
	}, "", `v=$(mktemp -d) && python3 -m venv "$v" && "$v/bin/pip" install -q -r "$FILE" && rm -rf "$v"`},
}

func named(want string) func(string) bool { return func(f string) bool { return f == want } }

// buildHosts are what an image may be built from besides the room's registries.
// The VMs agents work in can't reach them.
var buildHosts = []string{"static.rust-lang.org", "deb.debian.org"}

// notItsOwn are folders whose lock files belong to something else.
var notItsOwn = []string{"testdata", "test", "tests", "fixtures", "examples", "vendor", "node_modules"}

// plan works out what an image needs from the files on the base branch, as `git
// ls-tree -r` lists them, and the room's own commands. key changes when any of
// it does; it is "" if the golden image will do.
func plan(tree string, setup, registries []string, golden string) (key string, steps []step) {
	sum := sha256.New()
	fmt.Fprintln(sum, setupVersion, golden, registries)
	for _, k := range kinds {
		if !slices.Contains(registries, k.host) {
			continue
		}
		script := k.first
		for l := range strings.SplitSeq(tree, "\n") {
			about, file, _ := strings.Cut(l, "\t")
			if k.name == "Rust" && strings.HasPrefix(path.Base(file), "rust-toolchain") { // which compiler it wants
				fmt.Fprintln(sum, about, file)
			}
			if !k.is(path.Base(file)) || slices.ContainsFunc(strings.Split(path.Dir(file), "/"), func(d string) bool { return slices.Contains(notItsOwn, d) }) {
				continue
			}
			fmt.Fprintln(sum, about, file)
			script += fmt.Sprintf("\n( cd \"$CODE\"/%s && FILE=%s && %s ) || bad=1", quote(path.Dir(file)), quote(path.Base(file)), k.each)
		}
		if script != k.first {
			steps = append(steps, step{k.name, script + "\n[ -z \"$bad\" ]"})
		}
	}
	for _, c := range setup {
		fmt.Fprintln(sum, c)
		steps = append(steps, step{c, "cd \"$CODE\"\n" + c})
	}
	if len(steps) == 0 {
		return "", nil
	}
	return hex.EncodeToString(sum.Sum(nil))[:16], steps
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// building has a lock for each room: its VMs wait for the one build.
var building sync.Map

// image is the VM a room's new machines are cloned from. It builds the room's
// own if there is none for what the repository needs now, and falls back on the
// one before, or on the golden one, rather than keep the crew from working.
func (c Config) image(ctx context.Context, slots chan struct{}, waiting func()) string {
	m, _ := building.LoadOrStore(c.room, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	defer m.(*sync.Mutex).Unlock()

	golden, own := Golden[pb.Isolation_ISOLATION_LINUX_VM], imageName(c.room)
	var registries, setup []string
	if c.Registries != nil {
		registries = slices.Sorted(slices.Values(c.Registries()))
	}
	if c.Setup != nil {
		setup = c.Setup()
	}
	h := New(c, nil)
	if err := h.Refresh(ctx); err != nil { // a VM may be made ready before any work has begun
		return golden
	}
	r := h.repo
	tree, err := git(ctx, r.dir, "ls-tree", "-r", "refs/heads/"+r.base)
	if err != nil {
		return golden
	}
	key, steps := plan(tree, setup, registries, vm.Stamp(golden))
	if key == "" {
		return golden
	}
	note := filepath.Join(c.Dir, "image.json")
	var was built
	if b, err := os.ReadFile(note); err == nil {
		json.Unmarshal(b, &was)
	}
	all, _, err := vm.Named(ctx, own)
	have := err == nil && slices.Contains(all, own)
	if have && was.Key == key && (!was.Failed || time.Since(was.At) < tryAgain) {
		return own
	}

	say := func(format string, a ...any) {
		if c.Say != nil {
			c.Say(fmt.Sprintf(format, a...))
		}
	}
	var names []string
	for _, s := range steps {
		names = append(names, s.name)
	}
	say("Making this room's VM ready with what the repository needs: %s. That takes a few minutes, and happens again only when that changes.", strings.Join(names, ", "))
	began := time.Now()
	failed, err := c.build(ctx, own, golden, registries, steps, slots, waiting)
	if ctx.Err() != nil {
		return golden
	}
	if err != nil {
		say("The room's VM image couldn't be built, so its VMs start without those: %s", clipped(err.Error()))
		if have {
			return own
		}
		return golden
	}
	b, _ := json.Marshal(built{key, time.Now(), len(failed) > 0})
	if err := os.WriteFile(note, b, 0o600); err != nil {
		say("The room's VM image is built, but orchy couldn't note that down, so it will be built again: %s", err)
	}
	took := time.Since(began).Round(time.Second)
	if len(failed) == 0 {
		say("The room's VM is ready, in %s.", took)
	} else {
		say("The room's VM is ready, in %s, but without some of it. The setup commands are in Room settings.\n%s", took, strings.Join(failed, "\n"))
	}
	return own
}

// build installs the steps in a clone of the golden image, and puts it in the
// place of the image before. It returns what couldn't be installed.
func (c Config) build(ctx context.Context, own, golden string, registries []string, steps []step, slots chan struct{}, waiting func()) (failed []string, err error) {
	fresh := own + ".new"
	if err := vm.Reset(ctx, fresh); err != nil {
		return nil, err
	}
	c.Worker, c.PerTask = "-image", false
	c.Registries = func() []string { return append(slices.Clone(registries), buildHosts...) }
	c.Start = func(ctx context.Context, _ string, logs io.Writer) (Machine, error) {
		return boot(ctx, fresh, golden, logs, slots, waiting)
	}
	h := New(c, nil)
	defer func() {
		h.Stop()
		if err == nil {
			err = errors.Join(vm.Reset(ctx, own), vm.Rename(ctx, fresh, own))
		}
		if err != nil {
			vm.Reset(context.WithoutCancel(ctx), fresh)
		}
	}()
	if err := h.repo.pack(ctx, filepath.Join(c.Dir, "code"+c.Worker+".bundle"), h.repo.base); err != nil {
		return nil, err
	}
	if err := h.up(ctx); err != nil {
		return nil, err
	}
	// Debian's packages come the same way as the others: over HTTPS, through orchyd.
	if _, err := h.must(ctx, "getting the code", `
		curl -sf "$ORCHYD/code.bundle" -o /tmp/setup.bundle
		git clone -q -b "$1" /tmp/setup.bundle "$HOME/setup"; rm /tmp/setup.bundle
		echo "Acquire::https::Proxy \"$https_proxy\";" | sudo tee /etc/apt/apt.conf.d/90orchy >/dev/null
		sudo sed -i -E 's#http://(deb|security)\.debian\.org#https://deb.debian.org#' $(sudo grep -rlE 'http://(deb|security)\.debian\.org' /etc/apt || true) /dev/null 2>/dev/null || true`, h.repo.base); err != nil {
		return nil, err
	}
	for _, s := range steps {
		script := s.script
		if strings.Contains(script, "apt-get install") || strings.Contains(script, "apt install") {
			script = "sudo apt-get update -qq\n" + script
		}
		out, code, err := h.exec(ctx, "", "set -eo pipefail\nexport CODE=\"$HOME/setup\" DEBIAN_FRONTEND=noninteractive\n"+script, 15*time.Minute)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			failed = append(failed, fmt.Sprintf("- %s: %s", s.name, clipped(cmp.Or(strings.TrimSpace(out), fmt.Sprintf("it ended with %d", code)))))
		}
	}
	_, err = h.must(ctx, "tidying up", `rm -rf "$HOME/setup" /tmp/* 2>/dev/null || true; sudo apt-get clean; sync`)
	return failed, err
}

// clipped is the end of a long message, where a command says what went wrong.
func clipped(s string) string {
	if r := []rune(s); len(r) > 300 {
		return "…" + string(r[len(r)-300:])
	}
	return s
}
