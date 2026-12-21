package hands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// What the crew may look up without a VM: the code and its history in orchyd's
// copy, and the repository as it is on GitHub. Nothing here changes anything;
// every call to GitHub is a GET, for this room's repository only.

// Search finds lines in a branch's files, as path:line:text.
func (h *Hands) Search(ctx context.Context, branch, pattern, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ref := "refs/heads/" + branch
	args := []string{"grep", "-n", "-I", "-i", "-E", "-e", pattern, ref, "--"}
	if path != "" {
		args = append(args, path)
	}
	out, err := git(ctx, h.repo.dir, args...)
	if err != nil {
		if strings.TrimSpace(strings.TrimPrefix(err.Error(), "git grep:")) == "" {
			return "Nothing matches.", nil // which git reports as a failure
		}
		return "", err
	}
	const most = 200
	var b strings.Builder
	n := 0
	for l := range strings.Lines(out) {
		if n++; n <= most {
			l = strings.TrimRight(strings.TrimPrefix(l, ref+":"), "\n")
			b.WriteString(short(l, 300) + "\n")
		}
	}
	if n > most {
		fmt.Fprintf(&b, "(%d more lines match; narrow it)\n", n-most)
	}
	return b.String(), nil
}

// Log lists the latest commits of a branch, or of one path on it.
func (h *Hands) Log(ctx context.Context, branch, path string) (string, error) {
	args := []string{"log", "-n", "30", "--date=short", "--format=%h %ad %an: %s", "refs/heads/" + branch, "--"}
	if path != "" {
		args = append(args, path)
	}
	out, err := git(ctx, h.repo.dir, args...)
	if err == nil && out == "" {
		out = "No commits there."
	}
	return out, err
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// who is someone on GitHub, and whether they may change the repository.
type who struct {
	User  struct{ Login string }
	Assoc string `json:"author_association"`
}

func (w who) String() string {
	if slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, w.Assoc) {
		return "@" + w.User.Login
	}
	return "@" + w.User.Login + " (an outsider)"
}

type thing struct {
	who
	Number      int
	Title, Body string
	State       string
	Draft       bool
	Created     string `json:"created_at"`
	Merged      string `json:"merged_at"`
	Pull        any    `json:"pull_request"` // GitHub lists pull requests as issues too
	Labels      []struct{ Name string }
	Head, Base  struct{ Ref string }
	Changed     int `json:"changed_files"`
	Added       int `json:"additions"`
	Deleted     int `json:"deletions"`
}

func (t thing) line() string {
	state := t.State
	switch {
	case t.Merged != "":
		state = "merged"
	case t.Draft:
		state = "draft"
	}
	l := fmt.Sprintf("#%d [%s] %s, by %s, %s", t.Number, state, short(t.Title, 200), t.who, day(t.Created))
	for _, x := range t.Labels {
		l += " [" + x.Name + "]"
	}
	return l
}

func day(at string) string { d, _, _ := strings.Cut(at, "T"); return d }

// ReadGitHub tells how the room's repository stands on GitHub: the repository
// itself, or its issues, pull requests, check runs or releases.
func (h *Hands) ReadGitHub(ctx context.Context, what string, number int) (string, error) {
	name := h.GitHub(ctx)
	if name == "" {
		return "", errors.New("this room's repository isn't on GitHub")
	}
	at := "repos/" + name
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	switch what {
	case "repository":
		var r struct {
			Visibility, Description, Homepage string
			Branch                            string `json:"default_branch"`
			URL                               string `json:"html_url"`
			Pushed                            string `json:"pushed_at"`
			Archived, Fork                    bool
			Open                              int `json:"open_issues_count"`
			Stars                             int `json:"stargazers_count"`
			License                           *struct{ Name string }
			Topics                            []string
		}
		if err := h.gh(ctx, "GET", at, nil, &r); err != nil {
			return "", err
		}
		add("%s is %s. %s", name, r.Visibility, r.URL)
		add("Description: %s", orNone(r.Description))
		if r.License != nil {
			add("Licence: %s", r.License.Name)
		}
		add("Default branch: %s, last pushed to %s", r.Branch, day(r.Pushed))
		add("Open issues and pull requests: %d. Stars: %d", r.Open, r.Stars)
		if len(r.Topics) > 0 {
			add("Topics: %s", strings.Join(r.Topics, ", "))
		}
		if r.Homepage != "" {
			add("Website: %s", r.Homepage)
		}
		if r.Archived {
			add("It is archived, so nothing in it can change.")
		}
		if r.Fork {
			add("It is a fork.")
		}
	case "issues", "pulls":
		q := "/issues?state=open&per_page=50"
		if what == "pulls" {
			q = "/pulls?state=all&per_page=30"
		}
		var all []thing
		if err := h.gh(ctx, "GET", at+q, nil, &all); err != nil {
			return "", err
		}
		for _, t := range all {
			if what == "pulls" || t.Pull == nil {
				lines = append(lines, t.line())
			}
		}
	case "issue", "pull":
		if number <= 0 {
			return "", errors.New("say which, with its number")
		}
		var t thing
		if err := h.gh(ctx, "GET", fmt.Sprintf("%s/%ss/%d", at, what, number), nil, &t); err != nil {
			return "", err
		}
		add("%s", t.line())
		if what == "pull" {
			add("%s into %s, %d files, +%d -%d", t.Head.Ref, t.Base.Ref, t.Changed, t.Added, t.Deleted)
		}
		add("\n%s", orNone(short(t.Body, 8000)))
		var said []thing
		if err := h.gh(ctx, "GET", fmt.Sprintf("%s/issues/%d/comments?per_page=50", at, number), nil, &said); err != nil {
			return "", err
		}
		for _, c := range said {
			add("\n%s, %s: %s", c.who, day(c.Created), short(c.Body, 3000))
		}
	case "runs":
		var r struct {
			Runs []struct {
				Name, Status, Conclusion string
				Title                    string `json:"display_title"`
				Branch                   string `json:"head_branch"`
				Created                  string `json:"created_at"`
			} `json:"workflow_runs"`
		}
		if err := h.gh(ctx, "GET", at+"/actions/runs?per_page=20", nil, &r); err != nil {
			return "", err
		}
		for _, x := range r.Runs {
			state := x.Conclusion
			if state == "" {
				state = x.Status
			}
			add("[%s] %s on %s, %s: %s", state, x.Name, x.Branch, day(x.Created), short(x.Title, 200))
		}
	case "releases":
		var r []struct {
			Tag        string `json:"tag_name"`
			Name, Body string
			Published  string `json:"published_at"`
		}
		if err := h.gh(ctx, "GET", at+"/releases?per_page=10", nil, &r); err != nil {
			return "", err
		}
		for _, x := range r {
			add("%s, %s: %s", x.Tag, day(x.Published), short(strings.TrimSpace(x.Name+"\n"+x.Body), 600))
		}
	default:
		return "", fmt.Errorf("%q can't be read there", what)
	}
	if len(lines) == 0 {
		return "None.", nil
	}
	return strings.Join(lines, "\n"), nil
}

func orNone(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return "(none)"
	}
	return s
}
