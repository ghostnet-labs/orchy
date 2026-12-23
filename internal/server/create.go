package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/oklog/ulid/v2"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
	"github.com/ghostnet-labs/orchy/internal/hands"
	"github.com/ghostnet-labs/orchy/internal/keys"
	"github.com/ghostnet-labs/orchy/internal/model"
	"github.com/ghostnet-labs/orchy/internal/room"
)

// DemoPrefix marks rooms played from a script; no agent ever runs in them.
const DemoPrefix = "demo-"

// DefaultSettings are PLAN's Default numbers.
func DefaultSettings() *pb.RoomSettings {
	return &pb.RoomSettings{
		DailyCap: &pb.Money{Micros: 20_000_000}, HeartbeatMinutes: 15, ActiveGoalLimit: 1, HopLimit: 8, FixAttempts: 3, PeerConsults: 2,
		ConsultTokens: 50_000, TaskBudgetFactor: 1.5, NeedsYouReminderMinutes: 30, SummaryAfterMessages: 30, SummaryAfterTokens: 20_000, Helpers: 2,
		Registries: slices.Clone(hands.Registries),
	}
}

var (
	colours = []string{"#D4FF3F", "#5CC8FF", "#B79CFF", "#FF8A4C", "#4CE0B3", "#FF5C8A"}
	notSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

// create makes a room with the person and a Director in it, and with a
// repository, an Engineer and a Reviewer too. It returns the room's id.
func (s *Server) create(ctx context.Context, x *pb.CreateRoom) (string, error) {
	name := strings.TrimSpace(x.Name)
	id := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if !roomID.MatchString(id) {
		return "", fmt.Errorf("give the room a name of up to 63 letters and numbers")
	}
	if strings.HasPrefix(id, DemoPrefix) {
		return "", fmt.Errorf("names starting with %q are kept for the demo rooms", strings.TrimSuffix(DemoPrefix, "-"))
	}
	repo, branch, err := checkRepo(ctx, x.GetRepo())
	if err != nil {
		return "", err
	}
	ids, err := s.RoomIDs()
	if err != nil {
		return "", err
	}
	for _, have := range ids {
		if have == id {
			return "", fmt.Errorf("there is already a room %q", id)
		}
	}
	settings, crew, err := s.startsWith(ctx, x.TemplateId, repo != "", len(x.Sites) > 0)
	if err != nil {
		return "", err
	}
	for _, to := range x.Crew {
		i := slices.IndexFunc(crew, func(ev *pb.Event) bool { return ev.GetMemberJoined().MemberId == to.MemberId })
		if i < 0 {
			return "", fmt.Errorf("there is no %s in this crew", to.MemberId)
		}
		c := crew[i].GetMemberJoined().Config
		c.Model, c.Effort, c.Provider = to.Model, to.Effort, pb.Provider_PROVIDER_OPENAI
		if strings.HasPrefix(to.Model, "claude-") {
			c.Provider = pb.Provider_PROVIDER_ANTHROPIC
		}
		if err := checkRunsOn(c); err != nil {
			return "", err
		}
	}
	if len(x.Sites) > 0 {
		settings = proto.CloneOf(settings)
		settings.Sites = x.Sites
	}
	if err := checkSettings(settings); err != nil {
		return "", err
	}
	r, err := s.CreateRoom(id)
	if err != nil {
		return "", err
	}
	evs := []*pb.Event{
		{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: name, Colour: colours[len(ids)%len(colours)],
			Repo: &pb.RepoBinding{Url: repo, BaseBranch: branch}, Isolation: x.Isolation, TemplateId: x.TemplateId, Settings: settings}}},
		{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: Person, Config: &pb.MemberConfig{Name: "You", Role: pb.Role_ROLE_PERSON}}}},
	}
	evs = append(evs, crew...)
	for _, ev := range append(evs, hellos(evs, repo != "")...) {
		ev.ActorId = cmp.Or(ev.ActorId, Person)
		if _, err := r.Append(ctx, ev); err != nil {
			return "", err
		}
	}
	if s.OnRoom != nil {
		s.OnRoom(r)
	}
	return id, nil
}

// startsWith is the settings and crew of a new room: another room's, or the
// usual ones, and an Operator if it is to use websites.
func (s *Server) startsWith(ctx context.Context, like string, repo, sites bool) (*pb.RoomSettings, []*pb.Event, error) {
	settings, crew, err := s.template(ctx, like)
	if err != nil {
		return nil, nil, err
	}
	if like == "" {
		crew = append(crew, join("morgan", "Morgan", pb.Role_ROLE_DIRECTOR, pb.Effort_EFFORT_HIGH, 3, 40_000))
		if repo {
			crew = append(crew, coders()...)
		}
	}
	if sites && !slices.ContainsFunc(crew, func(ev *pb.Event) bool { return ev.GetMemberJoined().GetConfig().GetRole() == pb.Role_ROLE_OPERATOR }) {
		crew = append(crew, join("wren", "Wren", pb.Role_ROLE_OPERATOR, pb.Effort_EFFORT_MEDIUM, 5, 200_000))
	}
	return settings, crew, nil
}

// serveCrew tells the page who a new room would start with, and on what.
func (s *Server) serveCrew(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, crew, err := s.startsWith(r.Context(), q.Get("like"), q.Has("repo"), q.Has("sites"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	type member struct {
		ID     string    `json:"id"`
		Name   string    `json:"name"`
		Role   pb.Role   `json:"role"`
		Model  string    `json:"model"`
		Effort pb.Effort `json:"effort"`
	}
	out := []member{}
	for _, ev := range crew {
		m := ev.GetMemberJoined()
		out = append(out, member{m.MemberId, m.Config.Name, m.Config.Role, m.Config.Model, m.Config.Effort})
	}
	writeJSON(w, out)
}

// checkRunsOn refuses a model or an effort a member can't work with.
func checkRunsOn(c *pb.MemberConfig) error {
	if err := model.CheckModel(c.GetModel()); err != nil {
		return err
	}
	if err := model.CheckEffort(c.GetModel(), c.GetEffort()); err != nil {
		return err
	}
	if c.GetRole() == pb.Role_ROLE_ENGINEER && c.GetProvider() == pb.Provider_PROVIDER_OPENAI {
		return errors.New("an Engineer runs on Claude: its coding tool is Anthropic's")
	}
	return nil
}

// join has a member come into a room.
func join(id, name string, role pb.Role, effort pb.Effort, usd, ctxCap int64) *pb.Event {
	provider, runs := pb.Provider_PROVIDER_ANTHROPIC, model.Default
	if role == pb.Role_ROLE_DIRECTOR {
		runs = model.DefaultDirector
	}
	// Another model family looks at Claude's work with other blind spots
	// (PLAN: Team), where there is a key for one.
	if role == pb.Role_ROLE_REVIEWER && keys.Present("openai") {
		provider, runs = pb.Provider_PROVIDER_OPENAI, "gpt-6.3-astra"
	}
	return &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: &pb.MemberConfig{
		Name: name, Role: role, Provider: provider, Model: runs, Effort: effort,
		Budget: &pb.Money{Micros: usd * 1_000_000}, ContextCapTokens: ctxCap}}}}
}

// coders are who a repository needs: someone to write the code, and someone to
// check it.
func coders() []*pb.Event {
	return []*pb.Event{join("kai", "Kai", pb.Role_ROLE_ENGINEER, pb.Effort_EFFORT_HIGH, 12, 0),
		join("rowan", "Rowan", pb.Role_ROLE_REVIEWER, pb.Effort_EFFORT_HIGH, 5, 200_000)}
}

// hellos has everyone who joins say who they are and what they do. The words are
// written here, so they cost nothing.
func hellos(joined []*pb.Event, repo bool) (out []*pb.Event) {
	for _, ev := range joined {
		m := ev.GetMemberJoined()
		var does string
		switch m.GetConfig().GetRole() {
		case pb.Role_ROLE_DIRECTOR:
			does = "the Director. Tell me what you want in plain words: I turn it into tasks, hand them out and keep them moving. I come to you when something needs your decision."
			if !repo {
				does += " This room has no repository yet. Choose one in Room settings and an Engineer and a Reviewer join us."
			}
		case pb.Role_ROLE_TECH_LEAD:
			does = "the Tech Lead. I read the code and plan the hard tasks: what each one has to deliver, how it's checked and how long it should take."
		case pb.Role_ROLE_ENGINEER:
			does = "the Engineer. I write the code and test it, in a virtual machine of our own. Nothing I make leaves it until you approve."
		case pb.Role_ROLE_REVIEWER:
			does = "the Reviewer. I check every change against what was asked, and send it back with the evidence if it falls short."
		case pb.Role_ROLE_OPERATOR:
			does = "the Operator. I do things on websites: look things up, compare, fill in forms. I stop before anything is ordered, paid or sent, so you can decide."
		default:
			continue
		}
		out = append(out, &pb.Event{ActorId: m.MemberId, Body: &pb.Event_MessagePosted{MessagePosted: &pb.MessagePosted{
			MessageId: ulid.Make().String(), Kind: pb.MessageKind_MESSAGE_KIND_CHAT, Text: "I'm " + m.Config.Name + ", " + does}}})
	}
	return out
}

// setRepo gives a room another repository, as long as no task was ever made in
// it. Its crew stops meanwhile, and one that had no repository gets an Engineer
// and a Reviewer.
func (s *Server) setRepo(ctx context.Context, r *room.Room, to *pb.RepoBinding) error {
	repo, branch, err := checkRepo(ctx, to)
	if err != nil {
		return err
	}
	if repo == "" {
		return errors.New("choose a repository")
	}
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return err
	}
	here, codes := map[string]bool{}, false
	for _, ev := range evs {
		switch b := ev.Body.(type) {
		case *pb.Event_TaskCreated:
			return errors.New("work has begun here, so this room keeps its repository. Make another room for the other one")
		case *pb.Event_MemberJoined:
			here[b.MemberJoined.MemberId] = true
			codes = codes || b.MemberJoined.Config.GetRole() == pb.Role_ROLE_ENGINEER
		}
	}
	demo := strings.HasPrefix(r.ID, DemoPrefix)
	if s.OnGone != nil && !demo {
		s.OnGone(r.ID)
	}
	if s.OnRepo != nil {
		err = s.OnRepo(r.ID)
	}
	next := []*pb.Event{{Body: &pb.Event_RepoMoved{RepoMoved: &pb.RepoMoved{Url: repo, BaseBranch: branch}}}}
	if !codes {
		next = append(next, slices.DeleteFunc(coders(), func(ev *pb.Event) bool { return here[ev.GetMemberJoined().MemberId] })...)
	}
	for _, ev := range append(next, hellos(next, true)...) {
		if err == nil {
			ev.ActorId = cmp.Or(ev.ActorId, Person)
			_, err = r.Append(ctx, ev)
		}
	}
	if s.OnRoom != nil && !demo { // whatever happened, it is worked on again
		s.OnRoom(r)
	}
	return err
}

// template is another room's settings and crew, for a new room to start with;
// with no id, the defaults and nobody.
func (s *Server) template(ctx context.Context, id string) (*pb.RoomSettings, []*pb.Event, error) {
	settings := DefaultSettings()
	if id == "" {
		return settings, nil, nil
	}
	r, err := s.Room(id)
	if err != nil {
		return nil, nil, err
	}
	evs, err := r.Since(ctx, 0, -1)
	if err != nil {
		return nil, nil, err
	}
	var order []string
	crew := map[string]*pb.MemberConfig{}
	for _, ev := range evs {
		switch b := ev.Body.(type) {
		case *pb.Event_RoomCreated:
			settings = b.RoomCreated.Settings
		case *pb.Event_RoomSettingsChanged:
			settings = b.RoomSettingsChanged.Settings
		case *pb.Event_MemberJoined:
			order = append(order, b.MemberJoined.MemberId)
			crew[b.MemberJoined.MemberId] = b.MemberJoined.Config
		case *pb.Event_MemberUpdated:
			crew[b.MemberUpdated.MemberId] = b.MemberUpdated.Config
		case *pb.Event_MemberLeft:
			delete(crew, b.MemberLeft.MemberId)
		}
	}
	var out []*pb.Event
	for _, id := range order {
		if c := crew[id]; c != nil && c.Role != pb.Role_ROLE_PERSON && c.Role != pb.Role_ROLE_SUBAGENT {
			out = append(out, &pb.Event{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: id, Config: c}}})
			delete(crew, id)
		}
	}
	return settings, out, nil
}

// checkRepo accepts no repository, a URL, or a local clone, whose branch must
// exist: a typo here would leave the crew without the repository's rules.
func checkRepo(ctx context.Context, b *pb.RepoBinding) (repo, branch string, err error) {
	repo, branch = strings.TrimSpace(b.GetUrl()), strings.TrimSpace(b.GetBaseBranch())
	if repo == "" {
		return "", "", nil
	}
	if strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " :") {
		return "", "", fmt.Errorf("%q isn't a branch name", branch)
	}
	if strings.Contains(repo, "://") {
		return repo, cmp.Or(branch, "main"), nil
	}
	path := repo
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", err
		}
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		return "", "", fmt.Errorf("give the repository's full path, such as ~/dev/my-app, or its URL")
	}
	if branch == "" {
		have, _ := branchesOf(ctx, path)
		if len(have) == 0 {
			return "", "", fmt.Errorf("%s isn't a git repository with a commit in it", repo)
		}
		branch = baseOf(ctx, path, have)
	}
	if exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() != nil {
		return "", "", fmt.Errorf("%s isn't a git repository with a branch %q", repo, branch)
	}
	return path, branch, nil
}
