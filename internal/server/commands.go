package server

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/crew"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/model"
)

// Person is the actor id of the human member; agents never send commands.
const Person = "you"

var mention = regexp.MustCompile(`@([A-Za-z][\w-]*)`)

const notQueued = "that isn't on the Queue any more"

// command turns one of the person's commands into an event in the room.
func (s *Server) command(ctx context.Context, cmd *pb.Command) *pb.CommandResult {
	s.hostMu.Lock()
	going := s.handing != nil
	s.hostMu.Unlock()
	if s.Moved != nil || going {
		return &pb.CommandResult{Message: "the rooms are on another Mac now"}
	}
	if x := cmd.GetSetMonthlyLimit(); x != nil {
		if err := s.setLimit(x); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true}
	}
	if x := cmd.GetSetMenuBar(); x != nil {
		var on int64
		if x.On {
			on = 1
		}
		if err := s.saveLimit(menuBar, on); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		if st, err := s.state(ctx); err == nil {
			s.tellMacs(Followed{State: st})
		}
		if s.OnMenuBar != nil {
			s.OnMenuBar(x.On)
		}
		return &pb.CommandResult{Ok: true}
	}
	if x := cmd.GetSetBalance(); x != nil {
		if err := s.setBalance(ctx, x, time.Now()); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true}
	}
	if x := cmd.GetSetDailyCap(); x != nil {
		if err := s.SetDailyCap(x.GetLimit().GetMicros()); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true}
	}
	if x := cmd.GetSetClaudePlan(); x != nil {
		if err := s.setClaudePlan(ctx, x); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true}
	}
	if x := cmd.GetCreateRoom(); x != nil {
		id, err := s.create(ctx, x)
		if err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true, Message: id}
	}
	done := func(err error) *pb.CommandResult {
		if err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		return &pb.CommandResult{Ok: true}
	}
	if cmd.GetPauseAll() != nil || cmd.GetResumeAll() != nil {
		return done(s.pauseAll(ctx, cmd.GetPauseAll() != nil))
	}
	r, err := s.Room(cmd.RoomId)
	if err != nil {
		return &pb.CommandResult{Message: err.Error()}
	}
	sum, err := r.Summarize(ctx)
	if err != nil {
		return done(err)
	}
	switch a := cmd.Action.(type) {
	case *pb.Command_DeleteRoom:
		return done(s.remove(ctx, r, a.DeleteRoom.Name))
	case *pb.Command_RestoreRoom:
		if !sum.Archived {
			return done(nil)
		}
		return done(s.restore(ctx, r))
	case *pb.Command_ArchiveRoom:
		if sum.Archived {
			return done(nil)
		}
		return done(s.archive(ctx, r))
	}
	if sum.Archived {
		return &pb.CommandResult{Message: "this room is archived; restore it first"}
	}
	if x := cmd.GetSetRepo(); x != nil {
		return done(s.setRepo(ctx, r, x.Repo))
	}
	if h, g := cmd.GetHandOverTask(), cmd.GetGiveTaskTime(); h != nil || g != nil {
		evs, err := r.Since(ctx, 0, -1)
		if err != nil {
			return done(err)
		}
		if h != nil {
			evs, err = crew.HandOver(evs, h.TaskId, h.MemberId)
		} else {
			evs, err = crew.GiveTime(evs, g.TaskId, g.Minutes)
		}
		for _, ev := range evs {
			if err == nil {
				_, err = r.Append(ctx, ev)
			}
		}
		return done(err)
	}
	ev := &pb.Event{ActorId: Person}
	switch a := cmd.Action.(type) {
	case *pb.Command_SendMessage:
		text := strings.TrimSpace(a.SendMessage.Text)
		ids := distinct(a.SendMessage.Attachments)
		if text == "" && len(ids) == 0 {
			return &pb.CommandResult{Message: "the message is empty"}
		}
		if len(ids) > filesMost {
			return &pb.CommandResult{Message: "a message can carry up to 10 files"}
		}
		files, err := r.SendFiles(ctx, ids)
		if err != nil {
			return done(err)
		}
		kind := a.SendMessage.Kind
		if kind == pb.MessageKind_MESSAGE_KIND_UNSPECIFIED {
			kind = pb.MessageKind_MESSAGE_KIND_CHAT
		}
		var mentions []string
		for _, m := range mention.FindAllStringSubmatch(text, -1) {
			mentions = append(mentions, strings.ToLower(m[1]))
		}
		ev.ThreadId = a.SendMessage.ThreadId
		if id := a.SendMessage.ReplyTo; id != "" {
			to, err := r.Event(ctx, id)
			if err != nil {
				return &pb.CommandResult{Message: "the message you answer isn't in this room"}
			}
			ev.ThreadId = cmp.Or(to.ThreadId, to.Id)
		}
		ev.Body = &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
			MessageId: ulid.Make().String(), Kind: kind, Text: text, Mentions: mentions, Attachments: files, ReplyTo: a.SendMessage.ReplyTo}}
	case *pb.Command_AnswerApproval:
		x := a.AnswerApproval
		ev.Body = &pb.Event_ApprovalAnswered{ApprovalAnswered: &pb.ApprovalAnswered{
			ApprovalId: x.ApprovalId, Answer: x.Answer, ChosenOption: x.ChosenOption, Note: x.Note}}
	case *pb.Command_PauseRoom:
		ev.Body = &pb.Event_RoomPaused{RoomPaused: &pb.RoomPaused{Reason: a.PauseRoom.Reason}}
	case *pb.Command_ResumeRoom:
		ev.Body = &pb.Event_RoomResumed{RoomResumed: &pb.RoomResumed{}}
	case *pb.Command_PauseMember:
		ev.Body = &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{
			MemberId: a.PauseMember.MemberId, State: pb.MemberState_MEMBER_STATE_PAUSED}}
	case *pb.Command_ResumeMember:
		ev.Body = &pb.Event_MemberStateChanged{MemberStateChanged: &pb.MemberStateChanged{
			MemberId: a.ResumeMember.MemberId, State: pb.MemberState_MEMBER_STATE_IDLE}}
	case *pb.Command_UpsertMember:
		x := a.UpsertMember
		if err := checkRunsOn(x.GetConfig()); err != nil {
			return done(err)
		}
		if c := x.GetConfig(); c.GetHelperModel() != "" {
			if err := model.CheckModel(c.HelperModel); err != nil {
				return done(err)
			}
			if err := model.CheckEffort(c.HelperModel, c.HelperEffort); err != nil {
				return done(err)
			}
			if c.Role == pb.Role_ROLE_ENGINEER && c.HelperProvider != pb.Provider_PROVIDER_ANTHROPIC {
				return &pb.CommandResult{Message: "an Engineer's helpers run on Claude: their coding tool is Anthropic's"}
			}
		}
		if n := len(x.GetConfig().GetInstructions()); n > 8000 {
			return &pb.CommandResult{Message: fmt.Sprintf("the instructions are %d characters; 8,000 is the most", n)}
		}
		if x.GetConfig().GetRole() == pb.Role_ROLE_OPERATOR {
			_, crew, err := s.template(ctx, r.ID)
			if err != nil {
				return done(err)
			}
			for _, ev := range crew {
				if m := ev.GetMemberJoined(); m.MemberId != x.MemberId && m.Config.Role == pb.Role_ROLE_OPERATOR {
					return &pb.CommandResult{Message: fmt.Sprintf("%s is this room's Operator already, and it has one browser", m.Config.Name)}
				}
			}
		}
		exists, err := r.HasMember(ctx, x.MemberId)
		if err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		if exists {
			ev.Body = &pb.Event_MemberUpdated{MemberUpdated: &pb.MemberUpdated{MemberId: x.MemberId, Config: x.Config}}
		} else {
			ev.Body = &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: x.MemberId, Config: x.Config}}
		}
	case *pb.Command_SteerRun:
		ev.RunId = a.SteerRun.RunId
		ev.Body = &pb.Event_RunSteered{RunSteered: &pb.RunSteered{Text: a.SteerRun.Text}}
	case *pb.Command_StopRun:
		ev.RunId = a.StopRun.RunId
		ev.Body = &pb.Event_RunInterrupted{RunInterrupted: &pb.RunInterrupted{Reason: "stopped by you"}}
	case *pb.Command_UpdateRoomSettings:
		if err := checkSettings(a.UpdateRoomSettings.Settings); err != nil {
			return &pb.CommandResult{Message: err.Error()}
		}
		ev.Body = &pb.Event_RoomSettingsChanged{RoomSettingsChanged: &pb.RoomSettingsChanged{Settings: a.UpdateRoomSettings.Settings}}
	case *pb.Command_QueueAdd:
		text := strings.TrimSpace(a.QueueAdd.Text)
		if text == "" {
			return &pb.CommandResult{Message: "say what to add"}
		}
		ev.Body = &pb.Event_QueueItemAdded{QueueItemAdded: &pb.QueueItemAdded{ItemId: "Q-" + ulid.Make().String()[20:], Text: text, Position: a.QueueAdd.Position}}
	case *pb.Command_SetRepeat:
		x, err := checkRepeat(a.SetRepeat.Repeat, sum.Cap)
		if err != nil {
			return done(err)
		}
		ev.Body = &pb.Event_RepeatSet{RepeatSet: x}
	case *pb.Command_ApproveAhead:
		x := a.ApproveAhead
		all, _, err := r.Goals(ctx)
		if err != nil {
			return done(err)
		}
		if all[x.GoalId].ID == "" {
			return &pb.CommandResult{Message: "there is no such goal"}
		}
		ev.Body = &pb.Event_PullRequestsApproved{PullRequestsApproved: &pb.PullRequestsApproved{GoalId: x.GoalId, Off: x.Off}}
	case *pb.Command_RemoveRepeat:
		ev.Body = &pb.Event_RepeatRemoved{RepeatRemoved: &pb.RepeatRemoved{RepeatId: a.RemoveRepeat.RepeatId}}
	case *pb.Command_QueueReorder:
		ev.Body = &pb.Event_QueueReordered{QueueReordered: &pb.QueueReordered{ItemIds: a.QueueReorder.ItemIds}}
	case *pb.Command_QueueEdit:
		if sum.Queue.Find(a.QueueEdit.ItemId) == nil {
			return &pb.CommandResult{Message: notQueued}
		}
		text := strings.TrimSpace(a.QueueEdit.Text)
		if text == "" {
			return &pb.CommandResult{Message: "the text is empty; cancel the item instead"}
		}
		ev.Body = &pb.Event_QueueItemEdited{QueueItemEdited: &pb.QueueItemEdited{ItemId: a.QueueEdit.ItemId, Text: text}}
	case *pb.Command_QueueCancel:
		if sum.Queue.Find(a.QueueCancel.ItemId) == nil {
			return &pb.CommandResult{Message: notQueued}
		}
		ev.Body = &pb.Event_QueueItemCancelled{QueueItemCancelled: &pb.QueueItemCancelled{ItemId: a.QueueCancel.ItemId}}
	case *pb.Command_QueueHold:
		x := a.QueueHold
		if sum.Queue.Find(x.ItemId) == nil {
			return &pb.CommandResult{Message: notQueued}
		}
		if x.RoomId == "" {
			ev.Body = &pb.Event_QueueItemReleased{QueueItemReleased: &pb.QueueItemReleased{ItemId: x.ItemId, Reason: "the person said so"}}
			break
		}
		if x.RoomId == r.ID {
			return &pb.CommandResult{Message: "that is this room; put the items in order instead"}
		}
		held, _, err := s.Elsewhere(ctx, x.RoomId, "")
		if err != nil {
			return done(err)
		}
		held.ItemId = x.ItemId
		ev.Body = &pb.Event_QueueItemHeld{QueueItemHeld: held}
	case *pb.Command_QueueMarkUrgent:
		if sum.Queue.Find(a.QueueMarkUrgent.ItemId) == nil {
			return &pb.CommandResult{Message: notQueued}
		}
		ev.Body = &pb.Event_QueueItemMarkedUrgent{QueueItemMarkedUrgent: &pb.QueueItemMarkedUrgent{ItemId: a.QueueMarkUrgent.ItemId}}
	case *pb.Command_PromoteNotice:
		ev.Body = &pb.Event_NoticePromoted{NoticePromoted: &pb.NoticePromoted{NoticeId: a.PromoteNotice.NoticeId}}
	case *pb.Command_BriefMe:
		ev.Body = &pb.Event_BriefRequested{BriefRequested: &pb.BriefRequested{SinceSeq: a.BriefMe.SinceSeq}}
	case *pb.Command_ForkRun:
		x := a.ForkRun
		if err := model.CheckModel(x.Model); err != nil {
			return done(err)
		}
		if x.FromStep < 0 {
			return &pb.CommandResult{Message: "there is no such step"}
		}
		ev.RunId = x.RunId
		ev.Body = &pb.Event_RunForked{RunForked: &pb.RunForked{NewRunId: ulid.Make().String(), Model: x.Model, Steer: strings.TrimSpace(x.Steer), FromStep: x.FromStep}}
	case *pb.Command_TakeBrowser:
		ev.Body = &pb.Event_BrowserHandover{BrowserHandover: &pb.BrowserHandover{Reason: pb.HandoverReason_HANDOVER_REASON_TAKEN}}
	case *pb.Command_HandBackBrowser:
		ev.Body = &pb.Event_BrowserHandback{BrowserHandback: &pb.BrowserHandback{}}
	case *pb.Command_SetRoomPriority:
		if a.SetRoomPriority.Priority < 0 {
			return &pb.CommandResult{Message: "a room's place is 1 or more, or 0 for none"}
		}
		ev.Body = &pb.Event_RoomPrioritySet{RoomPrioritySet: &pb.RoomPrioritySet{Priority: a.SetRoomPriority.Priority}}
	case *pb.Command_DismissNotice:
		ev.Body = &pb.Event_NoticeDismissed{NoticeDismissed: &pb.NoticeDismissed{NoticeId: a.DismissNotice.NoticeId, Reason: a.DismissNotice.Reason}}
	case *pb.Command_RemoveMember:
		ev.Body = &pb.Event_MemberLeft{MemberLeft: &pb.MemberLeft{MemberId: a.RemoveMember.MemberId}}
	default:
		return &pb.CommandResult{Message: "this command isn't built yet"}
	}
	got, err := r.Append(ctx, ev)
	if err != nil {
		return &pb.CommandResult{Message: err.Error()}
	}
	return &pb.CommandResult{Ok: true, EventSeq: got.Seq}
}

// checkSettings keeps each setting in a range that can't stall or bankrupt a room.
func checkSettings(s *pb.RoomSettings) error {
	if s == nil {
		return fmt.Errorf("no settings")
	}
	if v := s.GetDailyCap().GetMicros(); v < 0 || v > 1_000_000_000 {
		return fmt.Errorf("“Daily cap” must be between $0 and $1,000")
	}
	for _, c := range []struct {
		name      string // as Room settings has it
		v, lo, hi int64
	}{
		{"A sign of life every", int64(s.HeartbeatMinutes), 1, 24 * 60},
		{"Active goals", int64(s.ActiveGoalLimit), 1, 10},
		{"Replies going nowhere", int64(s.HopLimit), 1, 50},
		{"Tries at a fix", int64(s.FixAttempts), 1, 10},
		{"Second opinions", int64(s.PeerConsults), 0, 10},
		{"Size of a second opinion", s.ConsultTokens, 0, 1_000_000},
		{"Remind me of a decision after", int64(s.NeedsYouReminderMinutes), 1, 24 * 60},
		{"Sum up after", int64(s.SummaryAfterMessages), 5, 500},
		{"Helpers", int64(s.Helpers), 0, 4},
		{"Daily summary", int64(s.DigestHour), 0, 24},
		{"Or after", s.SummaryAfterTokens, 1_000, 500_000},
	} {
		if c.v < c.lo || c.v > c.hi {
			return fmt.Errorf("“%s” must be between %d and %d", c.name, c.lo, c.hi)
		}
	}
	for _, h := range s.Registries {
		if !hands.IsSite(h) {
			return fmt.Errorf("%q isn't a host name, such as registry.npmjs.org", h)
		}
	}
	for _, h := range s.Sites {
		if !hands.IsSite(h) {
			return fmt.Errorf("%q isn't a site's host name, such as example.com", h)
		}
	}
	if err := crew.CheckSetup(s.Setup); err != nil {
		return err
	}
	if s.TaskBudgetFactor < 1 || s.TaskBudgetFactor > 5 {
		return fmt.Errorf("“A task may use” must be between 1 and 5 times its estimate")
	}
	return nil
}
