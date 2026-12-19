// Package roles holds the crew's charter and role prompts, approved in PLAN.
package roles

import (
	"embed"
	"fmt"
	"strings"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

//go:embed charter.md director.md tech-lead.md engineer.md reviewer.md operator.md
var files embed.FS

var byRole = map[pb.Role]string{
	pb.Role_ROLE_DIRECTOR:  "director.md",
	pb.Role_ROLE_TECH_LEAD: "tech-lead.md",
	pb.Role_ROLE_ENGINEER:  "engineer.md",
	pb.Role_ROLE_REVIEWER:  "reviewer.md",
	pb.Role_ROLE_OPERATOR:  "operator.md",
}

// Prompt is what a role's agent is told: the charter, then the role's system
// prompt. The notes above each are for people.
func Prompt(r pb.Role) (string, error) {
	name, ok := byRole[r]
	if !ok {
		return "", fmt.Errorf("no prompt for %s", r)
	}
	charter, err := after("charter.md", "\n---\n")
	if err != nil {
		return "", err
	}
	role, err := after(name, "\n## System prompt\n")
	if err != nil {
		return "", err
	}
	return charter + "\n\n# Your role\n\n" + role, nil
}

func after(name, mark string) (string, error) {
	b, err := files.ReadFile(name)
	if err != nil {
		return "", err
	}
	_, text, ok := strings.Cut(string(b), mark)
	if !ok {
		return "", fmt.Errorf("roles/%s has no %q", name, strings.TrimSpace(mark))
	}
	return strings.TrimSpace(text), nil
}
