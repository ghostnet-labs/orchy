// Package backup is orchy's rooms as one file: written on the Mac that runs
// them, kept by the person's other Macs, and put back on a new one. It has the
// rooms' records, their settings and the commits agents made. Not in it: keys,
// which stay in the Keychain, VMs, which are made anew, and what lets other
// devices in, which belongs to one Mac's address.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// Manifest comes first in the file and says what is in it.
type Manifest struct {
	Format  int               `json:"format"`
	Host    string            `json:"host"`    // which orchyd it is of, by the id in its data folder
	Address string            `json:"address"` // where the person's other devices reached it, if they did
	Mac     string            `json:"mac"`     // what that Mac is called
	Home    string            `json:"home"`    // the person's home folder there
	At      time.Time         `json:"at"`
	Rooms   []string          `json:"rooms"` // their names
	Repos   map[string]string `json:"repos"` // each clone a room works from, and where it came from
}

const format = 1

const manifest = "manifest.json"

// settings are the files beside the rooms that go too, if they are there.
var settings = []string{"limits.json", "theme.json"}

// Write packs the data folder. The rooms are the open ones, so that each is
// copied whole while its crew works.
func Write(ctx context.Context, w io.Writer, data string, rooms []*room.Room, m Manifest) error {
	tmp, err := os.MkdirTemp("", "orchy-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	m.Format, m.At, m.Rooms, m.Repos = format, time.Now().UTC(), []string{}, map[string]string{}
	m.Home, _ = os.UserHomeDir()
	for _, r := range rooms {
		if err := r.Snapshot(ctx, filepath.Join(tmp, r.ID+".sqlite")); err != nil {
			return err
		}
		evs, err := r.Since(ctx, 0, -1)
		if err != nil {
			return err
		}
		name, repo := about(evs)
		m.Rooms = append(m.Rooms, name)
		if filepath.IsAbs(repo) {
			from, _ := exec.CommandContext(ctx, "git", "-C", repo, "remote", "get-url", "origin").Output()
			m.Repos[repo] = strings.TrimSpace(string(from))
		}
	}
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	head, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := t.WriteHeader(&tar.Header{Name: manifest, Mode: 0o600, Size: int64(len(head)), ModTime: m.At}); err != nil {
		return err
	}
	if _, err := t.Write(head); err != nil {
		return err
	}
	add := func(path, name string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
			return err
		}
		_, err = io.CopyN(t, f, info.Size())
		return err
	}
	for _, r := range rooms {
		if err := add(filepath.Join(tmp, r.ID+".sqlite"), "rooms/"+r.ID+".sqlite"); err != nil {
			return err
		}
		repo := filepath.Join(data, "work", r.ID, "repo.git")
		err := filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || strings.HasSuffix(path, ".lock") {
				return err
			}
			rel, err := filepath.Rel(data, path)
			if err != nil {
				return err
			}
			return add(path, filepath.ToSlash(rel))
		})
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range settings {
		if err := add(filepath.Join(data, name), name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return errors.Join(t.Close(), z.Close())
}

// about is a room's name and the repository it works on now.
func about(evs []*pb.Event) (name, repo string) {
	for _, ev := range evs {
		switch b := ev.Body.(type) {
		case *pb.Event_RoomCreated:
			name, repo = b.RoomCreated.Name, b.RoomCreated.GetRepo().GetUrl()
		case *pb.Event_RepoMoved:
			repo = b.RepoMoved.Url
		}
	}
	return name, repo
}

// Read says what is in a backup.
func Read(path string) (m Manifest, err error) {
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return m, errors.New("that isn't a backup of orchy")
	}
	return first(tar.NewReader(z))
}

func first(t *tar.Reader) (m Manifest, err error) {
	h, err := t.Next()
	if err != nil || h.Name != manifest {
		return m, errors.New("that isn't a backup of orchy")
	}
	if err := json.NewDecoder(io.LimitReader(t, 1<<20)).Decode(&m); err != nil {
		return m, err
	}
	if m.Format > format {
		return m, errors.New("that backup is from a newer orchy; update this one first")
	}
	return m, nil
}

var inside = regexp.MustCompile(`^(limits\.json|theme\.json|rooms/[a-z0-9][a-z0-9-]{0,62}\.sqlite|work/[a-z0-9][a-z0-9-]{0,62}/repo\.git/.+)$`)

// Restore puts a backup in a data folder that has no rooms yet: all of it, or
// nothing. No orchyd may have the rooms open.
func Restore(ctx context.Context, r io.Reader, data string) (m Manifest, err error) {
	if have, _ := filepath.Glob(filepath.Join(data, "rooms", "*.sqlite")); len(have) > 0 {
		return m, errors.New("this Mac has rooms already, so nothing was put back")
	}
	z, err := gzip.NewReader(r)
	if err != nil {
		return m, errors.New("that isn't a backup of orchy")
	}
	t := tar.NewReader(z)
	if m, err = first(t); err != nil {
		return m, err
	}
	fresh, err := os.MkdirTemp(data, ".restore-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(fresh)
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return m, fmt.Errorf("the backup is cut short: %w", err)
		}
		if h.Typeflag != tar.TypeReg || !filepath.IsLocal(h.Name) || !inside.MatchString(h.Name) || hooky(h.Name) {
			return m, fmt.Errorf("%q isn't part of a backup", h.Name)
		}
		path := filepath.Join(fresh, h.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return m, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return m, err
		}
		_, err = io.Copy(f, t)
		if err = errors.Join(err, f.Close()); err != nil {
			return m, fmt.Errorf("the backup is cut short: %w", err)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return m, err
	}
	files, _ := filepath.Glob(filepath.Join(fresh, "rooms", "*.sqlite"))
	if len(files) != len(m.Rooms) {
		return m, errors.New("the backup doesn't have all of its rooms")
	}
	repos := map[string]string{}
	for _, path := range files {
		if err := moveRepo(ctx, path, m.Home, home, m.Repos, repos); err != nil {
			return m, err
		}
	}
	m.Repos = repos
	for _, repo := range must(filepath.Glob(filepath.Join(fresh, "work", "*", "repo.git"))) {
		for _, dir := range []string{"refs/heads", "objects"} { // empty ones aren't packed, and git wants them
			if err := os.MkdirAll(filepath.Join(repo, dir), 0o700); err != nil {
				return m, err
			}
		}
	}
	for _, name := range append([]string{"work"}, settings...) {
		if _, err := os.Stat(filepath.Join(fresh, name)); err != nil {
			continue
		}
		if err := os.RemoveAll(filepath.Join(data, name)); err != nil {
			return m, err
		}
		if err := os.Rename(filepath.Join(fresh, name), filepath.Join(data, name)); err != nil {
			return m, err
		}
	}
	// The rooms last: with them, it is done.
	if err := os.Remove(filepath.Join(data, "rooms")); err != nil && !os.IsNotExist(err) {
		return m, err
	}
	return m, os.Rename(filepath.Join(fresh, "rooms"), filepath.Join(data, "rooms"))
}

func must(x []string, _ error) []string { return x }

// hooky reports whether a file in a repository is one git would run or be told
// by. orchyd's copies have none of their own.
func hooky(name string) bool {
	return strings.Contains(name, "/repo.git/hooks/") && !strings.HasSuffix(name, ".sample")
}

// moveRepo has a room whose clone was in the person's home folder look for it
// in the one here, and notes where it came from.
func moveRepo(ctx context.Context, path, was, home string, from, to map[string]string) error {
	r, err := room.Open(path, strings.TrimSuffix(filepath.Base(path), ".sqlite"))
	if err != nil {
		return err
	}
	defer r.Close()
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return err
	}
	_, repo := about(evs)
	if !filepath.IsAbs(repo) {
		return nil
	}
	now := repo
	if rest, ok := strings.CutPrefix(repo, was+"/"); ok && was != "" && was != home {
		now = filepath.Join(home, rest)
		if _, err := r.Append(ctx, &pb.Event{ActorId: "you", Body: &pb.Event_RepoMoved{RepoMoved: &pb.RepoMoved{Url: now}}}); err != nil {
			return err
		}
	}
	to[now] = from[repo]
	return nil
}

// Kept is a backup a Mac keeps of another.
type Kept struct {
	Path string
	Manifest
}

// Keep writes what comes to a folder as that moment's backup, checks that it is
// one, and lets old ones go: it keeps the last three, and one for each of the
// last seven days.
func Keep(dir string, r io.Reader) (k Kept, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return k, err
	}
	f, err := os.CreateTemp(dir, ".incoming-")
	if err != nil {
		return k, err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, r)
	if err = errors.Join(err, f.Close()); err != nil {
		return k, err
	}
	if err := whole(f.Name()); err != nil {
		return k, err
	}
	if k.Manifest, err = Read(f.Name()); err != nil {
		return k, err
	}
	k.Path = filepath.Join(dir, k.At.UTC().Format("2006-01-02T150405Z")+".tar.gz")
	if err := os.Rename(f.Name(), k.Path); err != nil {
		return k, err
	}
	all := must(filepath.Glob(filepath.Join(dir, "*.tar.gz")))
	slices.Sort(all)
	slices.Reverse(all)
	days := map[string]bool{}
	for i, path := range all {
		day := filepath.Base(path)[:10]
		if i >= 3 && (days[day] || len(days) >= 7) {
			os.Remove(path)
			continue
		}
		days[day] = true
	}
	return k, nil
}

// whole reads a file to its end, so that one that was cut off isn't kept.
func whole(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("that isn't a backup of orchy")
	}
	for t := tar.NewReader(z); ; {
		if _, err := t.Next(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// Newest is the latest backup in a folder, or nil.
func Newest(dir string) *Kept {
	all := must(filepath.Glob(filepath.Join(dir, "*.tar.gz")))
	slices.Sort(all)
	for _, path := range slices.Backward(all) {
		if m, err := Read(path); err == nil {
			return &Kept{path, m}
		}
	}
	return nil
}
