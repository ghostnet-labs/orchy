package hands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// repo is orchyd's own bare copy of a room's repository. The person's clone is
// only ever read. Code goes into the VM, and commits come back, as bundles:
// files orchyd checks, rather than a folder the VM could write to. Running git
// in a folder the VM controls would run the VM's hooks and config on this Mac.
type repo struct {
	dir, from, base string
}

func gitEnv() []string {
	return append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C")
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	c.Env = gitEnv()
	out, err := c.Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		for len(args) > 2 && args[0] == "-c" {
			args = args[2:]
		}
		return string(out), fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return string(out), err
}

// author is who commits are made as: the person, as the clone has them, since
// the commits are published as their work. Without one, it is the agent.
func (r *repo) author(ctx context.Context, agent string) (name, email string) {
	dir := r.dir
	if filepath.IsAbs(r.from) {
		dir = r.from
	}
	n, _ := git(ctx, dir, "config", "user.name")
	e, _ := git(ctx, dir, "config", "user.email")
	if name, email = strings.TrimSpace(n), strings.TrimSpace(e); name != "" && email != "" {
		return name, email
	}
	return agent, strings.ReplaceAll(strings.ToLower(agent), " ", "-") + "@orchy.invalid"
}

// copies has a lock for each room's copy, whose branches several workers move.
var copies sync.Map

func (r *repo) lock() func() {
	m, _ := copies.LoadOrStore(r.dir, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

// open makes the copy if there is none yet.
func (r *repo) open(ctx context.Context) error {
	if r.from == "" {
		return errors.New("this room has no repository")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "HEAD")); err != nil {
		if err := os.MkdirAll(r.dir, 0o700); err != nil {
			return err
		}
		if _, err := git(ctx, r.dir, "init", "--quiet", "--bare"); err != nil {
			return err
		}
	}
	return nil
}

// refresh brings the base branch up to date with the person's clone.
func (r *repo) refresh(ctx context.Context) error {
	defer r.lock()()
	if err := r.open(ctx); err != nil {
		return err
	}
	_, err := git(ctx, r.dir, "fetch", "--quiet", "--no-tags", "--", r.from, "+refs/heads/"+r.base+":refs/heads/"+r.base)
	return err
}

func (r *repo) has(ctx context.Context, branch string) bool {
	_, err := git(ctx, r.dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// pack writes a bundle of the branches for a VM to clone.
func (r *repo) pack(ctx context.Context, to string, branches ...string) error {
	args := []string{"bundle", "create", "--quiet", to}
	for _, b := range branches {
		args = append(args, "refs/heads/"+b)
	}
	_, err := git(ctx, r.dir, args...)
	return err
}

// unpack takes one branch out of a bundle a VM sent, checking every object.
// The name is orchyd's own, so a VM can move no branch but its task's.
func (r *repo) unpack(ctx context.Context, bundle, branch string) error {
	defer r.lock()()
	_, err := git(ctx, r.dir, "-c", "fetch.fsckObjects=true", "fetch", "--quiet", "--no-tags", "--", bundle, "+refs/heads/"+branch+":refs/heads/"+branch)
	return err
}

// Change is what a task's branch holds.
type Change struct {
	Commits        int
	Files          []string
	Each           []*pb.FileChange // the same files, with the lines in each
	Added, Removed int
	Dirty          bool // the VM has changes that aren't committed
}

func (r *repo) change(ctx context.Context, base, branch string) (c Change, err error) {
	span := "refs/heads/" + base + "...refs/heads/" + branch
	out, err := git(ctx, r.dir, "rev-list", "--count", "refs/heads/"+base+"..refs/heads/"+branch)
	if err != nil {
		return c, err
	}
	fmt.Sscan(out, &c.Commits)
	if out, err = git(ctx, r.dir, "diff", "--no-ext-diff", "--no-textconv", "--numstat", span, "--"); err != nil {
		return c, err
	}
	for l := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		var a, d int
		fmt.Sscan(f[0], &a) // "-" for a binary file counts as 0
		fmt.Sscan(f[1], &d)
		c.Added += a
		c.Removed += d
		c.Files = append(c.Files, f[2])
		c.Each = append(c.Each, &pb.FileChange{Path: f[2], Added: int32(a), Removed: int32(d)})
	}
	return c, nil
}

// save writes what a VM uploaded to a temporary file, up to a limit.
func save(dir string, from io.Reader) (string, error) {
	f, err := os.CreateTemp(dir, "from-vm-*.bundle")
	if err != nil {
		return "", err
	}
	const limit = 512 << 20
	n, err := io.Copy(f, io.LimitReader(from, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errors.New("the bundle is over 512 MB")
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
