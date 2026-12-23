package hands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// Pull requests are opened here, on the Mac, with the person's own GitHub
// sign-in (the gh command's). No VM and no agent ever has it: an agent can
// only propose, and Open is called with what the person approved.

// asHelper makes git sign in to GitHub as gh does, and no other way.
var asHelper = []string{"-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential"}

var slug = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// GitHub is the room's repository there, as owner/name, or "" if it has none.
func (h *Hands) GitHub(ctx context.Context) string {
	from := h.cfg.From
	if filepath.IsAbs(from) {
		out, err := git(ctx, from, "remote", "get-url", "origin")
		if err != nil {
			return ""
		}
		from = strings.TrimSpace(out)
	}
	for _, host := range []string{h.cfg.GitHub + "/", "git@github.com:", "ssh://git@github.com/"} {
		if name, ok := strings.CutPrefix(from, host); ok {
			if name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git"); slug.MatchString(name) {
				return name
			}
		}
	}
	return ""
}

// Propose works out the pull request a branch would make, and tries it as far
// as it can without changing anything, so that the person is only asked about
// one that can be opened. With was, it is a fix to that one, still open.
func (h *Hands) Propose(ctx context.Context, branch string, was *pb.PullRequest) (*pb.PullRequest, error) {
	pr := &pb.PullRequest{Repo: h.GitHub(ctx), Base: h.repo.base, Head: branch}
	if pr.Repo == "" {
		return nil, errors.New("this room's repository isn't on GitHub, so there is nowhere to open a pull request")
	}
	tip, err := git(ctx, h.repo.dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("orchyd has no branch %s yet", branch)
	}
	pr.Commit = strings.TrimSpace(tip)
	if was != nil {
		pr.Url, pr.Replaces = was.Url, was.Commit
	} else if open, err := h.openPR(ctx, pr); err != nil {
		return nil, err
	} else if open != nil {
		return nil, fmt.Errorf("%s already has an open pull request: %s", branch, open.URL)
	}
	// Commits of the person's that aren't on GitHub would go out with the
	// branch. That isn't what they'd be agreeing to.
	const theirs = "refs/orchy/github-base"
	if _, err := git(ctx, h.repo.dir, append(asHelper, "fetch", "--quiet", "--no-tags", "--", h.address(pr.Repo), "+refs/heads/"+pr.Base+":"+theirs)...); err != nil {
		return nil, err
	}
	fork, err := git(ctx, h.repo.dir, "merge-base", "refs/heads/"+pr.Base, pr.Commit)
	if err != nil {
		return nil, err
	}
	unpushed, err := git(ctx, h.repo.dir, "log", "--format=%h %s", strings.TrimSpace(fork), "--not", theirs)
	if err != nil {
		return nil, err
	}
	if unpushed = strings.TrimSpace(unpushed); unpushed != "" {
		return nil, fmt.Errorf("the branch starts from commits on the person's own %s that aren't on GitHub, and a pull request would publish them too. They need to push or drop these first:\n%s", pr.Base, unpushed)
	}
	return pr, h.push(ctx, pr, true)
}

// Open pushes the approved commit and opens its pull request, which merges by
// itself once its checks pass if merge is set. Doing it twice opens one. The
// note says what didn't go as asked, though the pull request is open. A fix to
// one already open replaces its commit, title and description instead.
func (h *Hands) Open(ctx context.Context, pr *pb.PullRequest, merge bool) (link, note string, err error) {
	if pr.Url != "" {
		at, err := pullPath(pr.Url)
		if err != nil {
			return "", "", err
		}
		if err := h.push(ctx, pr, false); err != nil {
			return "", "", err
		}
		if err := h.gh(ctx, "PATCH", at, map[string]any{"title": pr.Title, "body": pr.Body}, nil); err != nil {
			note = "its title and description are still the old ones: " + err.Error()
		}
		return pr.Url, note, nil
	}
	open, err := h.openPR(ctx, pr)
	if err != nil {
		return "", "", err
	}
	if open == nil {
		if err := h.push(ctx, pr, false); err != nil {
			return "", "", err
		}
		open = &opened{}
		if err := h.gh(ctx, "POST", "repos/"+pr.Repo+"/pulls", map[string]any{"title": pr.Title, "body": pr.Body, "head": pr.Head, "base": pr.Base}, open); err != nil {
			return "", "", fmt.Errorf("the branch is pushed, but the pull request didn't open: %w", err)
		}
	}
	if merge {
		// Not `gh pr merge --auto`: with no check to wait for, that merges at once.
		err := h.gh(ctx, "POST", "graphql", map[string]any{
			"query":     `mutation($id:ID!,$commit:GitObjectID!){enablePullRequestAutoMerge(input:{pullRequestId:$id,mergeMethod:REBASE,expectedHeadOid:$commit}){clientMutationId}}`,
			"variables": map[string]any{"id": open.ID, "commit": pr.Commit}}, nil)
		if err != nil {
			note = "it won't merge by itself: " + err.Error()
		}
	}
	return open.URL, note, nil
}

// Merge puts the pull request's commits on its base, if it still stands as the
// person was shown: open, at that commit, with every check passed. Doing it
// twice merges it once.
func (h *Hands) Merge(ctx context.Context, pr *pb.PullRequest) error {
	at, err := pullPath(pr.Url)
	if err != nil {
		return err
	}
	p, err := h.Follow(ctx, pr.Url)
	switch {
	case err != nil:
		return err
	case p.State == "MERGED":
		return nil
	case p.State != "OPEN":
		return errors.New("it was closed on GitHub")
	case p.Commit != pr.Commit:
		return errors.New("its commits have changed since you were asked")
	case p.Conflict:
		return fmt.Errorf("it conflicts with %s now", pr.Base)
	case len(p.Failed) > 0:
		return fmt.Errorf("“%s” failed since you were asked", p.Failed[0].Name)
	case p.Pending > 0:
		return errors.New("a check is still running")
	}
	return h.gh(ctx, "PUT", at+"/merge", map[string]any{"merge_method": "rebase", "sha": pr.Commit}, nil)
}

type opened struct {
	ID  string `json:"node_id"`
	URL string `json:"html_url"`
}

// openPR finds the open pull request of a branch, if it has one.
func (h *Hands) openPR(ctx context.Context, pr *pb.PullRequest) (*opened, error) {
	owner, _, _ := strings.Cut(pr.Repo, "/")
	q := url.Values{"state": {"open"}, "head": {owner + ":" + pr.Head}, "base": {pr.Base}}
	var found []*opened
	if err := h.gh(ctx, "GET", "repos/"+pr.Repo+"/pulls?"+q.Encode(), nil, &found); err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func (h *Hands) address(repo string) string { return h.cfg.GitHub + "/" + repo + ".git" }

// push sends the commit to its branch on GitHub, never over anything there but
// the commit of orchyd's own that it replaces. It goes through the person's clone, so that the hooks they push with
// check it too, but reads the commits from orchyd's copy and changes nothing
// in the clone. The hooks are the ones checked out there, not the branch's.
func (h *Hands) push(ctx context.Context, pr *pb.PullRequest, try bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	objects, err := filepath.Abs(filepath.Join(h.repo.dir, "objects"))
	if err != nil {
		return err
	}
	dir := h.repo.dir
	if filepath.IsAbs(h.cfg.From) {
		dir = h.cfg.From
	}
	args := append([]string{"-C", dir, "-c", "remote.orchyd-push.url=" + h.address(pr.Repo)}, asHelper...)
	args = append(args, "push", "--quiet", "--no-follow-tags")
	if try {
		args = append(args, "--dry-run")
	}
	if pr.Replaces != "" {
		args = append(args, "--force-with-lease=refs/heads/"+pr.Head+":"+pr.Replaces)
	}
	// A remote of its own, with no fetch refspec: from git 2.56, pushing to a
	// URL that is also the clone's origin would update origin's remote-tracking
	// branch there, to a commit the clone doesn't have.
	args = append(args, "--", "orchyd-push", pr.Commit+":refs/heads/"+pr.Head)
	c := exec.CommandContext(ctx, "git", args...)
	c.Env = append(gitEnv(), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objects)
	c.WaitDelay = time.Second
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("the push was refused: %s", strings.TrimSpace(string(out)+" "+exitless(err)))
	}
	return nil
}

// gh calls GitHub's API through the gh command, and decodes the reply, or
// keeps it as it is for a *[]byte.
func (h *Hands) gh(ctx context.Context, method, path string, body, into any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args := []string{"api", path, "--method", method}
	var in bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&in).Encode(body); err != nil {
			return err
		}
		args = append(args, "--input", "-")
	}
	c := exec.CommandContext(ctx, "gh", args...)
	c.Stdin, c.Env = &in, append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	var out, problem bytes.Buffer
	c.Stdout, c.Stderr = &out, &problem
	err := c.Run()
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("orchyd needs GitHub's gh command, signed in, to open pull requests")
	}
	if err != nil {
		// The reply says more than the status does.
		var why struct {
			Message string
			Errors  []struct{ Message string }
		}
		json.Unmarshal(out.Bytes(), &why)
		for _, e := range why.Errors {
			why.Message += " " + e.Message
		}
		if why.Message == "" {
			why.Message = problem.String() + " " + exitless(err)
		}
		return fmt.Errorf("GitHub: %s", strings.TrimSpace(why.Message))
	}
	switch into := into.(type) {
	case nil:
		return nil
	case *[]byte:
		*into = out.Bytes()
		return nil
	}
	return json.Unmarshal(out.Bytes(), into)
}

// exitless is an error's text, unless it only says that a command failed.
func exitless(err error) string {
	if e := (*exec.ExitError)(nil); errors.As(err, &e) && e.Exited() {
		return ""
	}
	return err.Error()
}
