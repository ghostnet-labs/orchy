// Package release keeps orchy at its newest release on the Mac that runs the
// rooms; the person's other Macs then get it from there (internal/follow).
//
// orchyd finds and fetches a release, and waits until no agent works. The
// orchy command of the version that runs then puts it in place, from outside,
// and goes back if it doesn't hold (swap, in cmd/orchy): nothing of the new
// one has to work for that.
package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ghostnet-labs/orchy/internal/programs"
)

const latest = "https://api.github.com/repos/ghostnet-labs/orchy/releases/latest"

// Checkout is what orchyd says it is when it was built from a checkout: whoever
// did that decides what runs.
const Checkout = "checkout"

// Last is how the last update went, kept in the updates' folder.
type Last struct {
	Tag   string    `json:"tag"`
	State string    `json:"state"` // Trying, Held or Back
	Why   string    `json:"why"`   // it went back
	At    time.Time `json:"at"`
}

const (
	Trying = "trying"
	Held   = "held"
	Back   = "back"
)

// trial is longer than any update is watched for. One that is still said to be
// tried after that was cut off, by the Mac turning off, and runs.
const trial = 5 * time.Minute

func file(dir string) string { return filepath.Join(dir, "last.json") }

// Read is how the last update went, if there was one.
func Read(dir string) (l Last) {
	if b, err := os.ReadFile(file(dir)); err == nil {
		json.Unmarshal(b, &l)
	}
	if l.State == Trying && time.Since(l.At) > trial {
		l.State = Held
	}
	return l
}

// Note keeps how an update goes.
func Note(dir string, l Last) error {
	l.At = time.Now().UTC()
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	tmp := file(dir) + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file(dir))
}

// newer says whether one release, named by its date and a number, came after
// another.
func newer(a, b string) bool {
	parts := func(tag string) (out []int) {
		for _, p := range strings.Split(strings.TrimPrefix(tag, "v"), ".") {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil
			}
			out = append(out, n)
		}
		return out
	}
	x, y := parts(a), parts(b)
	return x != nil && y != nil && slices.Compare(x, y) > 0
}

// Updater is orchyd's part. Its functions are orchyd's own.
type Updater struct {
	Running string                                       // the release this is
	Dir     string                                       // where updates are fetched to
	Quiet   func(ctx context.Context) bool               // no agent works
	Copy    func(ctx context.Context, path string) error // keep the rooms as they are, in a file
	Swap    func(from, tag string) error                 // start what puts a release in place
	Tell    func(id, title, body string)                 // the person
	Settled func()                                       // the version that runs now is here to stay
	from    string                                       // where releases are listed; "" for GitHub
	every   time.Duration                                // how often to look; 0 for the usual
}

// source lets a test have releases of its own, on this Mac only.
func (u *Updater) source() {
	u.from, u.every = latest, 15*time.Minute
	if own := os.Getenv("ORCHY_RELEASES"); strings.HasPrefix(own, "http://127.0.0.1:") {
		u.from, u.every = own, 5*time.Second
	}
}

// Status is what a page shows of it.
type Status struct {
	Running string    `json:"running"`
	State   string    `json:"state"` // checkout, newest, waiting, trying or back
	Tag     string    `json:"tag"`   // the release that waits, is tried or was gone back from
	Why     string    `json:"why"`
	At      time.Time `json:"at"`
}

// Status says how things are.
func (u *Updater) Status() Status {
	if u.Running == Checkout {
		return Status{Running: Checkout, State: Checkout}
	}
	st := Status{Running: u.Running, State: "newest"}
	switch l := Read(u.Dir); {
	case l.State == Trying:
		st.State, st.Tag, st.At = Trying, l.Tag, l.At
	case u.ready() != "":
		st.State, st.Tag = "waiting", u.ready()
	case l.State == Back && newer(l.Tag, u.Running):
		st.State, st.Tag, st.Why, st.At = Back, l.Tag, l.Why, l.At
	}
	return st
}

func (u *Updater) next() string { return filepath.Join(u.Dir, "next") }

// ready is the release that was fetched and isn't in place yet, or "".
func (u *Updater) ready() string {
	b, _ := os.ReadFile(filepath.Join(u.Dir, "next.tag"))
	if tag := string(b); newer(tag, u.Running) && tag != u.bad() {
		return tag
	}
	return ""
}

// bad is the release that didn't hold here. It isn't tried again.
func (u *Updater) bad() string {
	if l := Read(u.Dir); l.State == Back {
		return l.Tag
	}
	return ""
}

// Run keeps orchy up to date until ctx ends.
func (u *Updater) Run(ctx context.Context) {
	if u.from == "" {
		u.source()
	}
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	if err := os.MkdirAll(u.Dir, 0o700); err != nil {
		log.Printf("orchy won't update itself: %v", err)
		return
	}
	for was := Read(u.Dir).State; was == Trying; {
		if !wait(time.Second) {
			return
		}
		was = Read(u.Dir).State
	}
	u.Settled()
	said := ""
	for {
		err := u.look(ctx)
		if ctx.Err() != nil {
			return
		}
		if text := fmt.Sprint(err); err != nil && text != said {
			log.Printf("orchy couldn't look for its newest release: %v", err)
			said = text
		}
		for until := time.Now().Add(u.every); time.Now().Before(until); {
			if tag := u.ready(); tag != "" && u.Quiet(ctx) {
				if err := u.apply(ctx, tag); err != nil && ctx.Err() == nil {
					Note(u.Dir, Last{Tag: tag, State: Back, Why: err.Error()})
				}
			}
			u.tell()
			if !wait(min(u.every, 20*time.Second)) {
				return
			}
		}
	}
}

// tell has the person know, once, that a release didn't work here.
func (u *Updater) tell() {
	l, path := Read(u.Dir), filepath.Join(u.Dir, "told")
	if was, _ := os.ReadFile(path); l.State != Back || string(was) == l.Tag {
		return
	}
	log.Printf("orchy %s doesn't work here, so this stays %s: %s", l.Tag, u.Running, l.Why)
	u.Tell("update:"+l.Tag, "orchy stays on "+u.Running, l.Tag+" doesn't work here: "+l.Why+". The next release is tried by itself.")
	if err := os.WriteFile(path, []byte(l.Tag), 0o600); err != nil {
		log.Print(err)
	}
}

// look fetches the newest release, if this isn't it.
func (u *Updater) look(ctx context.Context) error {
	var r struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	brief, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := get(brief, u.from, func(b io.Reader) error { return json.NewDecoder(io.LimitReader(b, 1<<20)).Decode(&r) })
	if err != nil || !newer(r.Tag, u.Running) || r.Tag == u.ready() || r.Tag == u.bad() {
		return err
	}
	for _, a := range r.Assets {
		if a.Name == "orchy.tar.gz" {
			return u.fetch(ctx, r.Tag, a.URL, a.Digest)
		}
	}
	return nil // it was only just made; its file comes a moment later
}

func get(ctx context.Context, url string, take func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(req.URL.Host + " answered " + resp.Status)
	}
	return take(resp.Body)
}

// fetch gathers a release in a folder of its own, and makes sure that it is
// what GitHub has, that it starts on this Mac, and that it is what it says.
func (u *Updater) fetch(ctx context.Context, tag, url, digest string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	os.Remove(filepath.Join(u.Dir, "next.tag"))
	if err := os.RemoveAll(u.next()); err != nil {
		return err
	}
	if err := os.MkdirAll(u.next(), 0o700); err != nil {
		return err
	}
	sum := sha256.New()
	if err := get(ctx, url, func(b io.Reader) error {
		b = io.TeeReader(b, sum)
		if err := programs.Unpack(b, u.next()); err != nil {
			return err
		}
		_, err := io.Copy(io.Discard, b) // what pads the end counts too
		return err
	}); err != nil {
		return err
	}
	if got := "sha256:" + hex.EncodeToString(sum.Sum(nil)); got != digest {
		return fmt.Errorf("%s didn't arrive whole", tag)
	}
	if is, err := programs.Release(ctx, filepath.Join(u.next(), "orchyd")); err != nil || is != tag {
		why := fmt.Sprintf("it says that it is %q", is)
		if err != nil {
			why = "it doesn't start: " + err.Error()
		}
		return Note(u.Dir, Last{Tag: tag, State: Back, Why: why})
	}
	return os.WriteFile(filepath.Join(u.Dir, "next.tag"), []byte(tag), 0o600)
}

// apply has a release put in place, which ends this orchyd.
func (u *Updater) apply(ctx context.Context, tag string) error {
	if err := u.Copy(ctx, filepath.Join(u.Dir, "rooms.tar.gz")); err != nil {
		return fmt.Errorf("the rooms couldn't be copied first: %w", err)
	}
	if !u.Quiet(ctx) {
		return nil // someone began in the meantime
	}
	log.Printf("no agent works, so orchy becomes %s", tag)
	if err := u.Swap(u.next(), tag); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(3 * time.Minute):
		return errors.New("it was never put in place")
	}
}
