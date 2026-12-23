package hands

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Following a pull request after it opens. Nothing here changes it: the most
// it does is start a check of GitHub's again.

// Pull is how a pull request stands on GitHub.
type Pull struct {
	State    string // OPEN, MERGED or CLOSED
	Commit   string
	Conflict bool // it can't be merged into its base as it is
	Auto     bool // it merges by itself once it can
	Blocked  bool // the repository's rules hold the merge back
	Checks   int  // how many count
	Pending  int
	Failed   []Failure
	Comments []Comment
}

// Comment is what someone who may write to the repository said about it.
type Comment struct{ ID, Author, Text, Path string }

// said is a comment or a review as GitHub returns it.
type said struct {
	ID, Body, State, Path, AuthorAssociation string
	Author                                   *struct {
		Login    string
		Typename string `json:"__typename"`
	}
}

// heard keeps a comment worth passing on. What anyone else writes on a public
// repository never reaches an agent.
func (p *Pull) heard(x said) {
	switch x.AuthorAssociation {
	case "OWNER", "MEMBER", "COLLABORATOR":
	default:
		return
	}
	text := strings.TrimSpace(x.Body)
	if x.State == "CHANGES_REQUESTED" {
		text = strings.TrimSpace("(requested changes) " + text)
	}
	if x.Author != nil && x.Author.Typename == "User" && text != "" && x.State != "PENDING" {
		p.Comments = append(p.Comments, Comment{x.ID, x.Author.Login, text, x.Path})
	}
}

// Failure is a check that didn't pass. Explain fills in the rest.
type Failure struct {
	Name     string
	Run, Job int64 // 0 if it isn't one of GitHub's own, so can't be read or started again
	Log      string
	Broke    bool // GitHub couldn't run it, so it says nothing about the code
	Stopped  bool // it was cancelled
}

var pullURL = regexp.MustCompile(`^https://[^/]+/([\w.-]+)/([\w.-]+)/pull/(\d+)$`)

func pullPath(link string) (string, error) {
	m := pullURL.FindStringSubmatch(link)
	if m == nil {
		return "", fmt.Errorf("%q isn't a pull request", link)
	}
	return "repos/" + m[1] + "/" + m[2] + "/pulls/" + m[3], nil
}

const followQuery = `query($owner:String!,$repo:String!,$n:Int!){repository(owner:$owner,name:$repo){pullRequest(number:$n){
	state mergeable mergeStateStatus headRefOid autoMergeRequest{mergeMethod}
	comments(last:50){nodes{id body authorAssociation author{login __typename}}}
	reviews(last:50){nodes{id body state authorAssociation author{login __typename}}}
	reviewThreads(last:50){nodes{isResolved comments(last:20){nodes{id body path authorAssociation author{login __typename}}}}}
	commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){nodes{
		... on CheckRun{name status conclusion databaseId isRequired(pullRequestNumber:$n) checkSuite{status workflowRun{databaseId}}}
		... on StatusContext{context state isRequired(pullRequestNumber:$n)}}}}}}}}}}`

// Follow reads how a pull request stands.
func (h *Hands) Follow(ctx context.Context, link string) (Pull, error) {
	var p Pull
	m := pullURL.FindStringSubmatch(link)
	if m == nil {
		return p, fmt.Errorf("%q isn't a pull request", link)
	}
	var n int
	fmt.Sscan(m[3], &n)
	type check struct {
		Name, Status, Conclusion string
		Context, State           string
		DatabaseID               int64
		IsRequired               bool
		CheckSuite               struct {
			Status      string
			WorkflowRun struct{ DatabaseID int64 }
		}
	}
	var got struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					State, Mergeable, MergeStateStatus, HeadRefOid string
					AutoMergeRequest                               *struct{}
					Comments, Reviews                              struct{ Nodes []said }
					ReviewThreads                                  struct {
						Nodes []struct {
							IsResolved bool
							Comments   struct{ Nodes []said }
						}
					}
					Commits struct {
						Nodes []struct {
							Commit struct {
								StatusCheckRollup struct{ Contexts struct{ Nodes []check } }
							}
						}
					}
				}
			}
		}
	}
	if err := h.gh(ctx, "POST", "graphql", map[string]any{"query": followQuery, "variables": map[string]any{"owner": m[1], "repo": m[2], "n": n}}, &got); err != nil {
		return p, err
	}
	pr := got.Data.Repository.PullRequest
	if pr == nil {
		return p, errors.New("GitHub didn't return the pull request")
	}
	p = Pull{State: pr.State, Commit: pr.HeadRefOid, Conflict: pr.Mergeable == "CONFLICTING", Auto: pr.AutoMergeRequest != nil, Blocked: pr.MergeStateStatus == "BLOCKED"}
	for _, x := range append(pr.Comments.Nodes, pr.Reviews.Nodes...) {
		p.heard(x)
	}
	for _, th := range pr.ReviewThreads.Nodes {
		for _, x := range th.Comments.Nodes {
			if !th.IsResolved {
				p.heard(x)
			}
		}
	}
	var checks []check
	if len(pr.Commits.Nodes) > 0 {
		checks = pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes
	}
	// Where some checks are required, only those hold up the merge.
	required, newest := false, map[string]int64{}
	for _, c := range checks {
		required = required || c.IsRequired
		newest[c.Name] = max(newest[c.Name], c.DatabaseID)
	}
	for _, c := range checks {
		if required && !c.IsRequired {
			continue
		}
		if c.Conclusion == "CANCELLED" && c.DatabaseID < newest[c.Name] {
			continue // GitHub stopped it for a newer run of the same check
		}
		p.Checks++
		f := Failure{Name: c.Name, Run: c.CheckSuite.WorkflowRun.DatabaseID, Job: c.DatabaseID, Stopped: c.Conclusion == "CANCELLED"}
		result := c.Conclusion
		if c.Context != "" {
			f.Name, result = c.Context, c.State
		}
		switch {
		case c.Context == "" && (c.Status != "COMPLETED" || c.Conclusion == ""), result == "PENDING", result == "EXPECTED":
			p.Pending++
		case result == "SUCCESS", result == "SKIPPED", result == "NEUTRAL":
		case f.Run != 0 && c.CheckSuite.Status != "COMPLETED": // its other jobs still run; it can't be read or started again yet
			p.Pending++
		default:
			p.Failed = append(p.Failed, f)
		}
	}
	return p, nil
}

var (
	stamp = regexp.MustCompile(`(?m)^\x{FEFF}?\d{4}-\d\d-\d\dT[\d:.]+Z `)
	ansi  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	// What GitHub's own steps and runners say when they can't reach something.
	broke = regexp.MustCompile(`(?i)(failed|unable|could ?n.t|could not) (to )?connect|could not resolve host|connection (timed out|reset)|SSL connection timeout|TLS handshake timeout|ETIMEDOUT|ECONNRESET|EAI_AGAIN|not acquired by runner|lost communication with the server|unexpected HTTP response: 5\d\d|(error|status code):? 50[234]\b`)
)

// Explain reads why a check failed.
func (h *Hands) Explain(ctx context.Context, link string, f *Failure) error {
	if f.Run == 0 {
		return nil
	}
	at, err := pullPath(link)
	if err != nil {
		return err
	}
	repo := at[:strings.Index(at, "/pulls/")]
	// A job that never started has no log, only notes.
	var notes []struct{ Title, Message string }
	if err := h.gh(ctx, "GET", fmt.Sprintf("%s/check-runs/%d/annotations", repo, f.Job), nil, &notes); err != nil {
		return err
	}
	var log []byte
	if err := h.gh(ctx, "GET", fmt.Sprintf("%s/actions/jobs/%d/logs", repo, f.Job), nil, &log); err != nil && len(notes) == 0 {
		return err
	}
	text, errs := failedPart(string(log))
	for _, n := range notes {
		errs = append(errs, n.Message)
		if text == "" {
			f.Log += n.Message + "\n"
		}
	}
	f.Log = strings.TrimSpace(f.Log + text)
	f.Broke = broke.MatchString(strings.Join(errs, "\n"))
	return nil
}

// failedPart is the end of a job's log up to its last error, without the
// clean-up that follows, and the lines marked as errors. What a test prints is
// normally not among those, so it doesn't pass for a network failure.
func failedPart(log string) (text string, errs []string) {
	lines := strings.Split(ansi.ReplaceAllString(stamp.ReplaceAllString(log, ""), ""), "\n")
	last := -1
	for i, l := range lines {
		if rest, ok := strings.CutPrefix(l, "##[error]"); ok {
			errs = append(errs, rest)
			last = i
		}
	}
	if last < 0 {
		return "", nil
	}
	text = strings.Join(lines[max(0, last-80):last+1], "\n")
	if n := 6000; len(text) > n {
		text = "…" + strings.ToValidUTF8(text[len(text)-n:], "")
	}
	return text, errs
}

// Rerun starts a workflow run's failed jobs again.
func (h *Hands) Rerun(ctx context.Context, link string, run int64) error {
	at, err := pullPath(link)
	if err != nil {
		return err
	}
	return h.gh(ctx, "POST", fmt.Sprintf("%s/actions/runs/%d/rerun-failed-jobs", at[:strings.Index(at, "/pulls/")], run), nil, nil)
}
