package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// DemoPrefix marks rooms played from a script; no agent ever runs in them.
const DemoPrefix = "demo-"

// DefaultSettings are PLAN's Default numbers.
func DefaultSettings() *pb.RoomSettings {
	return &pb.RoomSettings{
		DailyCap: &pb.Money{Micros: 20_000_000}, HeartbeatMinutes: 15, ActiveGoalLimit: 1, HopLimit: 8, FixAttempts: 3, PeerConsults: 2,
		ConsultTokens: 50_000, TaskBudgetFactor: 1.5, NeedsYouReminderMinutes: 30, SummaryAfterMessages: 30, SummaryAfterTokens: 20_000,
	}
}

var (
	colours = []string{"#D4FF3F", "#5CC8FF", "#B79CFF", "#FF8A4C", "#4CE0B3", "#FF5C8A"}
	notSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

// create makes a room with the person and a Director in it. The result's
// message is the new room's id.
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
	r, err := s.CreateRoom(id)
	if err != nil {
		return "", err
	}
	for _, ev := range []*pb.Event{
		{Body: &pb.Event_RoomCreated{RoomCreated: &pb.RoomCreated{Name: name, Colour: colours[len(ids)%len(colours)],
			Repo: &pb.RepoBinding{Url: repo, BaseBranch: branch}, Isolation: x.Isolation, Settings: DefaultSettings()}}},
		{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: Person, Config: &pb.MemberConfig{Name: "You", Role: pb.Role_ROLE_PERSON}}}},
		{Body: &pb.Event_MemberJoined{MemberJoined: &pb.MemberJoined{MemberId: "morgan", Config: &pb.MemberConfig{
			Name: "Morgan", Role: pb.Role_ROLE_DIRECTOR, Provider: pb.Provider_PROVIDER_ANTHROPIC, Model: "claude-opus-5-5",
			Effort: pb.Effort_EFFORT_MEDIUM, ContextCapTokens: 40_000}}}},
	} {
		ev.ActorId = Person
		if _, err := r.Append(ctx, ev); err != nil {
			return "", err
		}
	}
	if s.OnRoom != nil {
		s.OnRoom(r)
	}
	return id, nil
}

// checkRepo accepts no repository, a URL, or a local clone, whose branch must
// exist: a typo here would leave the crew without the repository's rules.
func checkRepo(ctx context.Context, b *pb.RepoBinding) (repo, branch string, err error) {
	repo, branch = strings.TrimSpace(b.GetUrl()), strings.TrimSpace(b.GetBaseBranch())
	if repo == "" {
		return "", "", nil
	}
	if branch == "" {
		branch = "main"
	}
	if strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " :") {
		return "", "", fmt.Errorf("%q isn't a branch name", branch)
	}
	if strings.Contains(repo, "://") {
		return repo, branch, nil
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
		return "", "", fmt.Errorf("give the repository's full path, such as ~/dev/supernova, or its URL")
	}
	if exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() != nil {
		return "", "", fmt.Errorf("%s isn't a git repository with a branch %q", repo, branch)
	}
	return path, branch, nil
}
