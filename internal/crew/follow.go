package crew

import (
	"context"
	"fmt"
	"strings"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
)

const (
	maxRetries = 3               // times a commit's checks are started again
	retryAfter = 3 * time.Minute // longer each time
	mergeGrace = 10 * time.Minute
)

// lookAtPulls sees how the room's open pull requests are doing. It costs no
// model call: agents hear about one only when something needs them.
func (c *Crew) lookAtPulls(ctx context.Context) {
	open := false
	for _, t := range c.now.tasks {
		open = open || t.pr.open
	}
	if !open || c.hands == nil || c.now.paused || !c.following.CompareAndSwap(false, true) {
		return
	}
	c.errands.Go(func() {
		defer c.following.Store(false)
		s, err := c.state(ctx) // the loop may not have seen the last look's events yet
		if err != nil {
			c.oops(err)
			return
		}
		for _, t := range s.tasks {
			if !t.pr.open {
				continue
			}
			// GitHub being out of reach is nothing to report; the next look tries again.
			if p, err := c.hands.Follow(ctx, t.pr.Url); err == nil {
				if err := c.pullStands(ctx, s, t, p); err != nil {
					c.oops(err)
				}
			}
		}
	})
}

// pullStands acts on how a pull request stands.
func (c *Crew) pullStands(ctx context.Context, s *state, t *task, p hands.Pull) error {
	changed := func(st pb.PullRequestState, text, log string, checks ...string) error {
		_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_PullRequestChanged{PullRequestChanged: &pb.PullRequestChanged{
			Url: t.pr.Url, State: st, Commit: p.Commit, Checks: checks, Text: text, Log: log}}})
		return err
	}
	move := func(st pb.TaskState, reason string) error {
		_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{TaskId: t.id, State: st, Reason: reason}}})
		return err
	}
	for _, x := range p.Comments {
		if s.heard[x.ID] {
			continue
		}
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_PullRequestCommented{PullRequestCommented: &pb.PullRequestCommented{
			Url: t.pr.Url, CommentId: x.ID, Author: x.Author, Text: clip(x.Text, 8000), Path: x.Path}}}); err != nil {
			return err
		}
	}
	if err := c.dropMerge(ctx, s, t, p); err != nil {
		return err
	}
	switch p.State {
	case "MERGED":
		if err := changed(pb.PullRequestState_PULL_REQUEST_STATE_MERGED, "saw the pull request for "+t.id+" merge", ""); err != nil {
			return err
		}
		if t.state != pb.TaskState_TASK_STATE_DONE { // it was waiting on a fix that turned out not to be needed
			return move(pb.TaskState_TASK_STATE_DONE, "its pull request merged")
		}
		return nil
	case "CLOSED":
		return changed(pb.PullRequestState_PULL_REQUEST_STATE_CLOSED, "saw the pull request for "+t.id+" closed without merging", "")
	}
	if p.Commit != t.pr.Commit || t.state != pb.TaskState_TASK_STATE_DONE {
		return nil // someone else pushed to it and it is theirs now, or it is being worked on
	}
	// One that was ready to merge can still come to conflict, as others merge first.
	if t.pr.settled && !(t.pr.ready && p.Conflict) {
		if t.pr.ready {
			return c.offerMerge(ctx, s, t, p)
		}
		return nil
	}

	if t.pr.Commit == t.pr.Replaces && time.Since(t.pr.since) < retryAfter {
		return nil // only its text changed, so the old results show until the checks start again
	}

	// A failure is dealt with once nothing else is still running, so that its
	// owner hears about all of them at once.
	var failed []hands.Failure
	runs, names := map[int64]bool{}, []string(nil)
	for _, f := range p.Failed {
		if err := c.hands.Explain(ctx, t.pr.Url, &f); err != nil {
			return nil // out of reach; next time
		}
		if f.Broke && t.pr.retries < maxRetries {
			runs[f.Run] = true
			names = append(names, f.Name)
			continue
		}
		failed = append(failed, f)
	}
	if len(runs) > 0 {
		if time.Since(t.pr.retried) < time.Duration(t.pr.retries)*retryAfter {
			return nil
		}
		for run := range runs {
			if err := c.hands.Rerun(ctx, t.pr.Url, run); err != nil {
				return nil
			}
		}
		return changed(pb.PullRequestState_PULL_REQUEST_STATE_RETRYING, fmt.Sprintf("started %s again on the pull request for %s (%d of %d): GitHub couldn't run it, so it says nothing about the code",
			quoted(names), t.id, t.pr.retries+1, maxRetries), "", names...)
	}
	if p.Conflict {
		failed = append(failed, hands.Failure{Name: "merging into " + t.pr.Base, Log: fmt.Sprintf("GitHub can't merge the branch into %s: the two changed the same lines. Bring the branch up to date with origin/%s, which is current in your checkout, and resolve the conflict.", t.pr.Base, t.pr.Base)})
	}
	switch {
	case p.Pending > 0 && !p.Conflict:
		return nil
	case len(failed) > 0:
		var logs []string
		theirs := true // the owner can do something about every one
		for _, f := range failed {
			names = append(names, f.Name)
			theirs = theirs && !f.Broke && !f.Stopped && f.Log != ""
			if f.Log != "" {
				logs = append(logs, "## "+f.Name+"\n"+f.Log)
			}
		}
		what := fmt.Sprintf("%s failed on its pull request", quoted(names))
		if err := changed(pb.PullRequestState_PULL_REQUEST_STATE_FAILED, fmt.Sprintf("saw %s fail on the pull request for %s", quoted(names), t.id), strings.Join(logs, "\n\n"), names...); err != nil {
			return err
		}
		if limit := int(s.settings.GetFixAttempts()); !theirs {
			what += ", and it isn't clear that the code is why"
		} else if limit > 0 && t.sent+1 >= limit {
			what += fmt.Sprintf(", after the work came back %s before", plural(t.sent, "time"))
		} else {
			return move(pb.TaskState_TASK_STATE_TODO, what)
		}
		return move(pb.TaskState_TASK_STATE_BLOCKED, what)
	case p.Checks == 0 && !p.Auto && time.Since(t.pr.since) > mergeGrace: // the repository has none, or they'd have started
		if err := changed(pb.PullRequestState_PULL_REQUEST_STATE_PASSED, "found no checks to wait for on the pull request for "+t.id+". It doesn't merge by itself, so merging it is up to you", ""); err != nil {
			return err
		}
		return c.offerMerge(ctx, s, t, p)
	case p.Checks > 0:
		seen, ok := c.passed[p.Commit]
		if !ok {
			seen = time.Now()
			c.passed[p.Commit] = seen
		}
		switch {
		case !p.Auto:
			if err := changed(pb.PullRequestState_PULL_REQUEST_STATE_PASSED, "saw every check pass on the pull request for "+t.id+". It doesn't merge by itself, so merging it is up to you", ""); err != nil {
				return err
			}
			return c.offerMerge(ctx, s, t, p)
		case time.Since(seen) > mergeGrace:
			return changed(pb.PullRequestState_PULL_REQUEST_STATE_PASSED, "saw every check pass on the pull request for "+t.id+", but GitHub still hasn't merged it. Something there waits for you, such as a review", "")
		}
	}
	return nil
}

func quoted(names []string) string { return "“" + strings.Join(names, "”, “") + "”" }
