package crew

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
)

// What a pull request's card offers. Either one opens it; Hold does nothing.
var prOptions = []string{"Open and auto-merge", "Open only"}

// opens reports whether an answer to a pull request's card opens it.
func opens(a *approval, x *pb.ApprovalAnswered) bool {
	return x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE ||
		(x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION && x.ChosenOption >= 0 && int(x.ChosenOption) < len(a.options))
}

// requestPR raises the card for a finished task's pull request. Everything
// that could stop it is tried first, so a card means it can be opened.
func requestPR(c *call) (string, error) {
	t, err := c.branchOf(c.in.Task)
	if err != nil {
		return "", err
	}
	title, body := strings.TrimSpace(c.in.Title), strings.TrimSpace(c.in.Body)
	switch {
	case t.state != pb.TaskState_TASK_STATE_DONE && !(t.pr.open && t.state == pb.TaskState_TASK_STATE_BLOCKED):
		return "", fmt.Errorf("%s is %s; only finished, reviewed work can be proposed", t.id, short(t.state.String()))
	case t.pr.merged:
		return "", fmt.Errorf("%s is already merged: %s", t.id, t.pr.Url)
	case strings.ContainsAny(title, "\r\n") || len(title) > 250:
		return "", errors.New("the title must be one line of at most 250 characters")
	case len(body) > 20_000:
		return "", errors.New("the description is over 20,000 characters; shorten it")
	}
	for _, a := range c.s.approvals {
		if a.open && a.pr != nil && a.gate != pb.Gate_GATE_MERGE && a.task == t.id {
			return "", fmt.Errorf("the person already has a card for %s", t.id)
		}
	}
	var was *pb.PullRequest
	if t.pr.open {
		was = t.pr.PullRequest
	}
	pr, err := c.c.hands.Propose(c.ctx, t.branch(), was)
	if err != nil {
		return "", err
	}
	pr.Title, pr.Body = title, body
	if was != nil {
		switch same := pr.Commit == was.Commit; {
		case same && title == was.Title && body == was.Body:
			return "", fmt.Errorf("the pull request already has this commit, title and description: %s", was.Url)
		case !same && t.state != pb.TaskState_TASK_STATE_DONE:
			return "", fmt.Errorf("%s is blocked, and its branch holds work that wasn't reviewed; only the title and description could be changed now", t.id)
		}
	}
	ch, err := c.c.hands.Change(c.ctx, pr.Base, pr.Head)
	if err != nil {
		return "", err
	}
	facts := []string{plural(ch.Commits, "commit"), plural(len(ch.Files), "file"), fmt.Sprintf("+%d −%d", ch.Added, ch.Removed), clip(t.reason, 200)}
	if c.in.Check != "" {
		run := fmt.Sprintf("export PR_TITLE=%s PR_BODY=%s PR_BASE=%s PR_HEAD=HEAD\n%s", quote(title), quote(body), quote("origin/"+pr.Base), c.in.Check)
		out, code, err := c.c.hands.Check(c.ctx, t.id, t.branch(), run, 5*time.Minute, func([]byte) {})
		if err != nil {
			return "", err
		}
		if code != 0 {
			return "", fmt.Errorf("the repository's check refused it, so the person wasn't asked (exit code %d):\n%s", code, clip(out, 8000))
		}
		facts = append(facts, "the repository's pull request check passes")
	}
	gate, ask, options := pb.Gate_GATE_OPEN_PR, fmt.Sprintf("Open the pull request “%s” on %s?", title, pr.Repo), prOptions
	if was != nil {
		gate, ask, options = pb.Gate_GATE_PUSH, fmt.Sprintf("Push the fix to the pull request “%s” on %s?", title, pr.Repo), []string{"Push it"}
		if pr.Commit == was.Commit {
			ask, options = fmt.Sprintf("Change the title and description of the pull request “%s” on %s?", was.Title, pr.Repo), []string{"Change them"}
			facts = []string{"the code stays as it is", "new title: " + title}
		} else {
			facts = append(facts, "replaces "+was.Commit[:min(7, len(was.Commit))]+" there; auto-merge stays as it is")
		}
	}
	card := &pb.ApprovalRequested{ApprovalId: ulid.Make().String(), Gate: gate, Summary: ask, Evidence: facts, Options: options, PullRequest: pr}
	now, err := c.c.state(c.ctx) // they may have changed their mind while this ran
	if err != nil {
		return "", err
	}
	if t := now.task(t.id); t != nil && c.c.ahead(now, t) {
		card.InAdvance = true
		if err := c.add(&pb.Event{TaskId: t.id, Body: &pb.Event_ApprovalRequested{ApprovalRequested: card}}); err != nil {
			return "", err
		}
		// Opened without auto-merge: merging is still theirs to do.
		yes := &pb.ApprovalAnswered{ApprovalId: card.ApprovalId, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_CHOOSE_OPTION, ChosenOption: int32(len(options) - 1), InAdvance: true}
		_, err := c.c.room.Append(c.ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: yes}})
		return "The person approved this in advance, so orchyd does it now, without a card. It doesn't merge by itself; they get a card to merge it once its checks pass. If you have nothing to add, call no_reply.", err
	}
	return "The person has the card, which shows the title, description and checks; don't repeat any of it in chat. You'll wake with the answer. If you have nothing to add, call no_reply.", c.add(&pb.Event{TaskId: t.id, Body: &pb.Event_ApprovalRequested{ApprovalRequested: card}})
}

// ahead reports whether the person's yes in advance covers a task's pull
// request: they gave it for the goal, a Reviewer passed the work, and every
// check the Reviewer ran on it ended well. The same goes for each task it
// builds on that isn't merged, since its branch holds that work too. Checks
// from before orchyd last started aren't known, so then the person is asked.
func (c *Crew) ahead(s *state, t *task) bool {
	c.liveMu.Lock()
	tried := slices.Collect(maps.Values(c.tried[t.id]))
	c.liveMu.Unlock()
	if !s.ahead[t.goal] || !t.passed || len(tried) == 0 || slices.Contains(tried, false) {
		return false
	}
	return !slices.ContainsFunc(t.deps, func(id string) bool {
		d := s.task(id)
		return d == nil || (!d.pr.merged && d.state != pb.TaskState_TASK_STATE_DROPPED && !c.ahead(s, d))
	})
}

func (c *Crew) noteCheck(task, command string, passed bool) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	if c.tried[task] == nil {
		c.tried[task] = map[string]bool{}
	}
	c.tried[task][command] = passed
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// openApproved opens or merges the pull requests the person said yes to. One cut off by
// orchyd stopping has no result in the record, so it is taken up again.
func (c *Crew) openApproved(ctx context.Context, answers []*pb.ApprovalAnswered) {
	for _, x := range answers {
		for _, a := range c.now.approvals {
			if a.id != x.ApprovalId || a.pr == nil || a.done || !opens(a, x) || c.hands == nil {
				continue
			}
			if a.gate == pb.Gate_GATE_MERGE {
				a.done = true
				c.errands.Go(func() { c.merge(ctx, a.id, a.task, a.pr) })
				continue
			}
			merge := x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE || x.ChosenOption == 0
			a.done = true // answered twice, it still opens once
			c.errands.Go(func() { c.open(ctx, a.id, a.task, a.pr, merge) })
		}
	}
}

// offerMerge asks the person to merge a pull request that has passed and doesn't
// merge by itself: once, and again if merging it failed.
func (c *Crew) offerMerge(ctx context.Context, s *state, t *task, p hands.Pull) error {
	if p.Auto || p.Conflict || p.Pending > 0 || len(p.Failed) > 0 {
		return nil
	}
	facts := []string{"every check passed"}
	if p.Checks == 0 {
		facts[0] = "GitHub ran no checks on it"
	}
	for _, a := range s.approvals {
		if a.gate != pb.Gate_GATE_MERGE || a.task != t.id || !shows(a, t) {
			continue
		}
		if a.failed == "" {
			return nil
		}
		facts = append(facts[:1], "last time orchyd "+a.failed)
	}
	if p.Blocked {
		facts = append(facts, "GitHub says the repository's rules hold it back; merging it here is done as you, which may go past them")
	}
	if ch, err := c.hands.Change(ctx, t.pr.Base, t.pr.Head); err == nil {
		facts = append(facts, plural(ch.Commits, "commit"), plural(len(ch.Files), "file"), fmt.Sprintf("+%d −%d", ch.Added, ch.Removed))
	}
	_, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
		ApprovalId: ulid.Make().String(), Gate: pb.Gate_GATE_MERGE, Summary: fmt.Sprintf("Merge the pull request “%s” into %s on %s?", t.pr.Title, t.pr.Base, t.pr.Repo),
		Evidence: facts, Options: []string{"Merge it"}, PullRequest: t.pr.PullRequest}}})
	return err
}

// shows reports whether a card is about the pull request as it is now.
func shows(a *approval, t *task) bool {
	return a.pr.GetCommit() == t.pr.GetCommit() && a.pr.GetTitle() == t.pr.GetTitle()
}

// dropMerge closes the card to merge a pull request that can't be, or needn't.
func (c *Crew) dropMerge(ctx context.Context, s *state, t *task, p hands.Pull) error {
	still := p.State == "OPEN" && p.Commit == t.pr.Commit && !p.Conflict && !p.Auto && t.state == pb.TaskState_TASK_STATE_DONE
	for _, a := range s.approvals {
		if !a.open || a.gate != pb.Gate_GATE_MERGE || a.task != t.id || (still && shows(a, t)) {
			continue
		}
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: t.id, Body: &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
			ApprovalId: a.id, Answer: pb.ApprovalAnswer_APPROVAL_ANSWER_HOLD, Note: "It isn't needed any more."}}}); err != nil {
			return err
		}
	}
	return nil
}

func (c *Crew) merge(ctx context.Context, id, task string, pr *pb.PullRequest) {
	done := &pb.GateExecuted{ApprovalId: id, Gate: pb.Gate_GATE_MERGE, Result: "merged the pull request for " + task, Url: pr.Url}
	if err := c.hands.Merge(ctx, pr); ctx.Err() != nil {
		return // orchyd is stopping
	} else if err != nil {
		done.Failed, done.Result = true, fmt.Sprintf("couldn't merge the pull request for %s: %v", task, err)
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: task, Body: &pb.Event_GateExecuted{GateExecuted: done}}); err != nil {
		c.oops(err)
	}
}

func (c *Crew) open(ctx context.Context, id, task string, pr *pb.PullRequest, merge bool) {
	done := &pb.GateExecuted{ApprovalId: id, Gate: pb.Gate_GATE_OPEN_PR}
	opened, couldnt := "opened the pull request for ", "open the pull request for "
	if pr.Url != "" {
		done.Gate, opened, couldnt, merge = pb.Gate_GATE_PUSH, "pushed the fix to the pull request for ", "push the fix to the pull request for ", false
		if pr.Commit == pr.Replaces {
			opened, couldnt = "changed the title and description of the pull request for ", "change the title and description of the pull request for "
		}
	}
	link, note, err := c.hands.Open(ctx, pr, merge)
	if ctx.Err() != nil {
		return // orchyd is stopping
	}
	switch {
	case err != nil:
		done.Failed, done.Result = true, fmt.Sprintf("couldn't %s%s: %v", couldnt, task, err)
	case note != "":
		done.Result, done.Url = fmt.Sprintf("%s%s, but %s", opened, task, note), link
	case merge:
		done.Result, done.Url = fmt.Sprintf("%s%s; it merges once its checks pass", opened, task), link
	default:
		done.Result, done.Url = fmt.Sprintf("%s%s", opened, task), link
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: task, Body: &pb.Event_GateExecuted{GateExecuted: done}}); err != nil {
		c.oops(err)
		return
	}
	if s, err := c.state(ctx); err == nil && !done.Failed && s.task(task).state == pb.TaskState_TASK_STATE_BLOCKED { // only its text held it up
		if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: task, Body: &pb.Event_TaskStateChanged{TaskStateChanged: &pb.TaskStateChanged{
			TaskId: task, State: pb.TaskState_TASK_STATE_DONE, Reason: "its pull request has a new title and description"}}}); err != nil {
			c.oops(err)
		}
	}
}
