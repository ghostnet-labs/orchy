package crew

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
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
	case t.state != pb.TaskState_TASK_STATE_DONE:
		return "", fmt.Errorf("%s is %s; only finished, reviewed work can be proposed", t.id, short(t.state.String()))
	case t.pr != "":
		return "", fmt.Errorf("%s already has a pull request: %s", t.id, t.pr)
	case strings.ContainsAny(title, "\r\n") || len(title) > 250:
		return "", errors.New("the title must be one line of at most 250 characters")
	case len(body) > 20_000:
		return "", errors.New("the description is over 20,000 characters; shorten it")
	}
	for _, a := range c.s.approvals {
		if a.open && a.pr != nil && a.task == t.id {
			return "", fmt.Errorf("the person already has a card for %s", t.id)
		}
	}
	pr, err := c.c.hands.Propose(c.ctx, t.branch())
	if err != nil {
		return "", err
	}
	pr.Title, pr.Body = title, body
	ch, err := c.c.hands.Change(c.ctx, pr.Base, pr.Head)
	if err != nil {
		return "", err
	}
	facts := []string{plural(ch.Commits, "commit"), plural(len(ch.Files), "file"), fmt.Sprintf("+%d −%d", ch.Added, ch.Removed), clip(t.reason, 300)}
	if c.in.Check != "" {
		run := fmt.Sprintf("export PR_TITLE=%s PR_BODY=%s PR_BASE=%s PR_HEAD=HEAD\n%s", quote(title), quote(body), quote("origin/"+pr.Base), c.in.Check)
		out, code, err := c.c.hands.Check(c.ctx, t.id, t.branch(), run, 5*time.Minute)
		if err != nil {
			return "", err
		}
		if code != 0 {
			return "", fmt.Errorf("the repository's check refused it, so the person wasn't asked (exit code %d):\n%s", code, clip(out, 8000))
		}
		facts = append(facts, "the repository's pull request check passes")
	}
	return "The person has the card, which shows the title, description and checks; don't repeat any of it in chat. You'll wake with the answer. If you have nothing to add, call no_reply.", c.add(&pb.Event{TaskId: t.id, Body: &pb.Event_ApprovalRequested{ApprovalRequested: &pb.ApprovalRequested{
		ApprovalId: ulid.Make().String(), Gate: pb.Gate_GATE_OPEN_PR, Summary: fmt.Sprintf("Open the pull request “%s” on %s?", title, pr.Repo),
		Evidence: facts, Options: prOptions, PullRequest: pr}}})
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// openApproved opens the pull requests the person said yes to. One cut off by
// orchyd stopping has no result in the record, so it is taken up again.
func (c *Crew) openApproved(ctx context.Context, answers []*pb.ApprovalAnswered) {
	for _, x := range answers {
		for _, a := range c.now.approvals {
			if a.id != x.ApprovalId || a.pr == nil || a.done || !opens(a, x) || c.hands == nil {
				continue
			}
			merge := x.Answer == pb.ApprovalAnswer_APPROVAL_ANSWER_APPROVE || x.ChosenOption == 0
			a.done = true // answered twice, it still opens once
			c.opening.Go(func() { c.open(ctx, a.id, a.task, a.pr, merge) })
		}
	}
}

func (c *Crew) open(ctx context.Context, id, task string, pr *pb.PullRequest, merge bool) {
	done := &pb.GateExecuted{ApprovalId: id, Gate: pb.Gate_GATE_OPEN_PR}
	link, note, err := c.hands.Open(ctx, pr, merge)
	if ctx.Err() != nil {
		return // orchyd is stopping
	}
	switch {
	case err != nil:
		done.Failed, done.Result = true, fmt.Sprintf("couldn't open the pull request for %s: %v", task, err)
	case note != "":
		done.Result, done.Url = fmt.Sprintf("opened the pull request for %s, but %s", task, note), link
	case merge:
		done.Result, done.Url = fmt.Sprintf("opened the pull request for %s; it merges once its checks pass", task), link
	default:
		done.Result, done.Url = fmt.Sprintf("opened the pull request for %s", task), link
	}
	if _, err := c.room.Append(ctx, &pb.Event{ActorId: daemon, TaskId: task, Body: &pb.Event_GateExecuted{GateExecuted: done}}); err != nil {
		c.oops(err)
	}
}
