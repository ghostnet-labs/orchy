package server

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RepoHere is a git repository on this Mac that a room could work on.
type RepoHere struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`   // with ~ for the home folder
	Branch   string   `json:"branch"` // where its finished work lands, as far as can be told
	Branches []string `json:"branches"`
	Last     int64    `json:"last"` // when its newest commit was made, in Unix seconds
}

// macOS asks the person before a program may look into most of these, and the
// rest hold no one's projects.
var notProjects = []string{"Applications", "Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures", "Public", "node_modules", "vendor"}

// reposDeep is how far below the home folder a repository is looked for, which
// reaches ~/dev/team/app.
const reposDeep = 3

// reposHere finds the repositories in the person's home folder, by name.
func reposHere(ctx context.Context) ([]RepoHere, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var dirs []string
	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil || !d.IsDir() {
			return nil // a folder that can't be read has nothing to offer
		}
		if path == home {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || slices.Contains(notProjects, d.Name()) {
			return fs.SkipDir
		}
		// In a worktree or a submodule .git is a file; the repository is elsewhere.
		if st, err := os.Stat(filepath.Join(path, ".git")); err == nil && st.IsDir() {
			dirs = append(dirs, path)
		}
		if rel, _ := filepath.Rel(home, path); strings.Count(rel, "/")+1 >= reposDeep {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	found := make([]RepoHere, len(dirs))
	var wg sync.WaitGroup
	few := make(chan struct{}, 8)
	for i, dir := range dirs {
		wg.Go(func() {
			few <- struct{}{}
			defer func() { <-few }()
			if branches, last := branchesOf(ctx, dir); len(branches) > 0 { // none before its first commit
				found[i] = RepoHere{Name: filepath.Base(dir), Path: "~" + strings.TrimPrefix(dir, home), Branch: baseOf(ctx, dir, branches), Branches: branches, Last: last}
			}
		})
	}
	wg.Wait()
	found = slices.DeleteFunc(found, func(r RepoHere) bool { return r.Path == "" })
	slices.SortFunc(found, func(a, b RepoHere) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Path, b.Path))
	})
	return found, nil
}

// branchesOf lists a clone's own branches, the last worked on first, and when
// that was.
func branchesOf(ctx context.Context, dir string) (names []string, last int64) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "for-each-ref", "--sort=-committerdate", "--count=100", "--format=%(committerdate:unix) %(refname:lstrip=2)", "refs/heads").Output()
	if err != nil {
		return nil, 0
	}
	for l := range strings.Lines(string(out)) {
		at, name, _ := strings.Cut(strings.TrimSpace(l), " ")
		if len(names) == 0 {
			last, _ = strconv.ParseInt(at, 10, 64)
		}
		names = append(names, name)
	}
	return names, last
}

// baseOf guesses the branch that finished work lands on: GitHub's default, or
// the usual names, or the one that is checked out.
func baseOf(ctx context.Context, dir string, branches []string) string {
	head := func(ref string) string {
		out, _ := exec.CommandContext(ctx, "git", "-C", dir, "symbolic-ref", "--quiet", "--short", ref).Output()
		return strings.TrimSpace(string(out))
	}
	for _, b := range []string{strings.TrimPrefix(head("refs/remotes/origin/HEAD"), "origin/"), "main", "master", head("HEAD")} {
		if slices.Contains(branches, b) {
			return b
		}
	}
	return branches[0]
}
