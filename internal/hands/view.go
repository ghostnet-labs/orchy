package hands

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PullView is a pull request as the person sees it: all of it, where Follow
// keeps only what the crew acts on. What strangers write is in it too, so it
// goes to the page and never to an agent.
type PullView struct {
	URL       string      `json:"url"`
	Number    int         `json:"number"`
	Title     string      `json:"title"`
	State     string      `json:"state"` // OPEN, MERGED or CLOSED
	Draft     bool        `json:"draft"`
	Author    string      `json:"author"`
	Avatar    string      `json:"avatar"`
	Body      string      `json:"body"` // its description, as plain text
	Head      string      `json:"head"`
	Base      string      `json:"base"`
	Commit    string      `json:"commit"`
	Created   time.Time   `json:"created"`
	Merged    *time.Time  `json:"merged"`
	MergedBy  string      `json:"mergedBy"`
	Commits   int         `json:"commits"`
	Files     int         `json:"files"`
	Added     int         `json:"added"`
	Removed   int         `json:"removed"`
	Conflict  bool        `json:"conflict"`
	Behind    bool        `json:"behind"` // its base has moved on, and it has to have that first
	Blocked   bool        `json:"blocked"`
	Auto      bool        `json:"auto"`   // it merges by itself once it can
	Review    string      `json:"review"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or nothing
	Checks    []CheckView `json:"checks"`
	Said      []SaidView  `json:"said"`
	MoreSaid  bool        `json:"moreSaid"` // there is more on GitHub than is here
	MoreCheck bool        `json:"moreChecks"`
}

// CheckView is one check, on the latest commit.
type CheckView struct {
	Name     string     `json:"name"`
	Workflow string     `json:"workflow"`
	State    string     `json:"state"` // failed, running, queued, passed, skipped or stopped
	Required bool       `json:"required"`
	Started  *time.Time `json:"started"`
	Ended    *time.Time `json:"ended"`
	URL      string     `json:"url"`
	Job      int64      `json:"job"` // 0 if it isn't one of GitHub's own, so has no log to read
}

// SaidView is a comment, or a review with its verdict.
type SaidView struct {
	Author   string    `json:"author"`
	Avatar   string    `json:"avatar"`
	Bot      bool      `json:"bot"`
	Verdict  string    `json:"verdict"` // approved, or asked for changes
	Text     string    `json:"text"`
	Path     string    `json:"path"`
	Line     int       `json:"line"`
	Resolved bool      `json:"resolved"`
	At       time.Time `json:"at"`
	URL      string    `json:"url"`
}

const viewQuery = `query($owner:String!,$repo:String!,$n:Int!){repository(owner:$owner,name:$repo){pullRequest(number:$n){
	url number title bodyText state isDraft createdAt mergedAt additions deletions changedFiles mergeable mergeStateStatus reviewDecision
	headRefName baseRefName headRefOid author{login avatarUrl(size:64)} autoMergeRequest{mergeMethod} mergedBy{login}
	comments(last:50){totalCount nodes{bodyText createdAt url author{login avatarUrl(size:64) __typename}}}
	reviews(last:50){totalCount nodes{bodyText state submittedAt url author{login avatarUrl(size:64) __typename}}}
	reviewThreads(last:50){totalCount nodes{isResolved path line comments(first:20){totalCount nodes{bodyText createdAt url author{login avatarUrl(size:64) __typename}}}}}
	commits(last:1){totalCount nodes{commit{statusCheckRollup{contexts(first:100){totalCount nodes{
		... on CheckRun{name status conclusion startedAt completedAt detailsUrl databaseId isRequired(pullRequestNumber:$n) checkSuite{workflowRun{databaseId workflow{name}}}}
		... on StatusContext{context state targetUrl createdAt isRequired(pullRequestNumber:$n)}}}}}}}}}}`

// View reads all there is to see of a pull request. It changes nothing.
func (h *Hands) View(ctx context.Context, link string) (*PullView, error) {
	m := pullURL.FindStringSubmatch(link)
	if m == nil {
		return nil, fmt.Errorf("%q isn't a pull request", link)
	}
	var n int
	fmt.Sscan(m[3], &n)
	type words struct {
		BodyText, State, URL   string
		CreatedAt, SubmittedAt time.Time
		Author                 *struct {
			Login, AvatarURL string
			Typename         string `json:"__typename"`
		}
	}
	type list struct {
		TotalCount int
		Nodes      []words
	}
	var got struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					URL, Title, BodyText, State, Mergeable, MergeStateStatus, ReviewDecision string
					HeadRefName, BaseRefName, HeadRefOid                                     string
					Number, Additions, Deletions, ChangedFiles                               int
					IsDraft                                                                  bool
					CreatedAt                                                                time.Time
					MergedAt                                                                 *time.Time
					Author                                                                   *struct{ Login, AvatarURL string }
					MergedBy                                                                 *struct{ Login string }
					AutoMergeRequest                                                         *struct{}
					Comments, Reviews                                                        list
					ReviewThreads                                                            struct {
						TotalCount int
						Nodes      []struct {
							IsResolved bool
							Path       string
							Line       int
							Comments   list
						}
					}
					Commits struct {
						TotalCount int
						Nodes      []struct {
							Commit struct {
								StatusCheckRollup struct {
									Contexts struct {
										TotalCount int
										Nodes      []struct {
											Name, Status, Conclusion, DetailsURL string
											Context, State, TargetURL            string
											StartedAt, CompletedAt, CreatedAt    *time.Time
											DatabaseID                           int64
											IsRequired                           bool
											CheckSuite                           struct {
												WorkflowRun *struct {
													DatabaseID int64
													Workflow   struct{ Name string }
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if err := h.gh(ctx, "POST", "graphql", map[string]any{"query": viewQuery, "variables": map[string]any{"owner": m[1], "repo": m[2], "n": n}}, &got); err != nil {
		return nil, err
	}
	pr := got.Data.Repository.PullRequest
	if pr == nil {
		return nil, errors.New("GitHub didn't return the pull request")
	}
	v := &PullView{URL: link, Number: pr.Number, Title: pr.Title, Body: strings.TrimSpace(pr.BodyText), State: pr.State, Draft: pr.IsDraft, Head: pr.HeadRefName, Base: pr.BaseRefName, Commit: pr.HeadRefOid,
		Created: pr.CreatedAt, Merged: pr.MergedAt, Commits: pr.Commits.TotalCount, Files: pr.ChangedFiles, Added: pr.Additions, Removed: pr.Deletions,
		Conflict: pr.Mergeable == "CONFLICTING", Behind: pr.MergeStateStatus == "BEHIND", Blocked: pr.MergeStateStatus == "BLOCKED", Auto: pr.AutoMergeRequest != nil, Review: pr.ReviewDecision,
		Checks: []CheckView{}, Said: []SaidView{}}
	if pr.MergedBy != nil {
		v.MergedBy = pr.MergedBy.Login
	}
	if pr.Author != nil {
		v.Author, v.Avatar = pr.Author.Login, face(pr.Author.AvatarURL)
	}

	say := func(x words, more SaidView) {
		more.Text, more.At, more.URL = strings.TrimSpace(x.BodyText), x.CreatedAt, secure(x.URL)
		if !x.SubmittedAt.IsZero() {
			more.At = x.SubmittedAt
		}
		more.Verdict = map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "asked for changes"}[x.State]
		more.Author = "someone who left GitHub"
		if x.Author != nil {
			more.Author, more.Avatar, more.Bot = x.Author.Login, face(x.Author.AvatarURL), x.Author.Typename != "User"
		}
		// A review often only holds its comments, which are listed for themselves.
		if x.State != "PENDING" && (more.Text != "" || more.Verdict != "") {
			v.Said = append(v.Said, more)
		}
	}
	v.MoreSaid = pr.Comments.TotalCount > len(pr.Comments.Nodes) || pr.Reviews.TotalCount > len(pr.Reviews.Nodes) || pr.ReviewThreads.TotalCount > len(pr.ReviewThreads.Nodes)
	for _, x := range append(pr.Comments.Nodes, pr.Reviews.Nodes...) {
		say(x, SaidView{})
	}
	for _, th := range pr.ReviewThreads.Nodes {
		v.MoreSaid = v.MoreSaid || th.Comments.TotalCount > len(th.Comments.Nodes)
		for _, x := range th.Comments.Nodes {
			say(x, SaidView{Path: th.Path, Line: th.Line, Resolved: th.IsResolved})
		}
	}
	slices.SortStableFunc(v.Said, func(a, b SaidView) int { return a.At.Compare(b.At) })

	if len(pr.Commits.Nodes) == 0 {
		return v, nil
	}
	all := pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts
	v.MoreCheck = all.TotalCount > len(all.Nodes)
	newest := map[string]int64{}
	for _, c := range all.Nodes {
		newest[c.Name] = max(newest[c.Name], c.DatabaseID)
	}
	for _, c := range all.Nodes {
		if c.Conclusion == "CANCELLED" && c.DatabaseID < newest[c.Name] {
			continue // GitHub stopped it for a newer run of the same check
		}
		x := CheckView{Name: cmp.Or(c.Name, c.Context), Required: c.IsRequired, Started: c.StartedAt, Ended: c.CompletedAt, URL: secure(cmp.Or(c.DetailsURL, c.TargetURL))}
		if r := c.CheckSuite.WorkflowRun; r != nil {
			x.Workflow, x.Job = r.Workflow.Name, c.DatabaseID
		}
		result := c.Conclusion
		if c.Context != "" {
			result = c.State
		}
		switch {
		case c.Context == "" && c.Status == "IN_PROGRESS", c.Context != "" && result == "PENDING":
			x.State = "running"
		case c.Context == "" && c.Status != "COMPLETED", result == "EXPECTED":
			x.State = "queued"
		case result == "SUCCESS":
			x.State = "passed"
		case result == "SKIPPED", result == "NEUTRAL":
			x.State = "skipped"
		case result == "CANCELLED":
			x.State = "stopped"
		default:
			x.State = "failed"
		}
		v.Checks = append(v.Checks, x)
	}
	order := []string{"failed", "stopped", "running", "queued", "passed", "skipped"}
	slices.SortStableFunc(v.Checks, func(a, b CheckView) int {
		return cmp.Or(slices.Index(order, a.State)-slices.Index(order, b.State), strings.Compare(a.Workflow, b.Workflow), strings.Compare(a.Name, b.Name))
	})
	return v, nil
}

// face is a picture the page may show: only GitHub's own server is asked for it.
func face(link string) string {
	if strings.HasPrefix(link, "https://avatars.githubusercontent.com/") {
		return link
	}
	return ""
}

// secure is a link the page may follow, or nothing: anyone may have written it.
func secure(link string) string {
	if strings.HasPrefix(link, "https://") {
		return link
	}
	return ""
}
