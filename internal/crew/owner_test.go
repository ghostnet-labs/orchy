package crew

import (
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestTheCrewKnowsThePersonsName(t *testing.T) {
	Owner = "Sam"
	defer func() { Owner = "" }()
	for role := range pb.Role_name {
		if role := pb.Role(role); role >= pb.Role_ROLE_DIRECTOR && role != pb.Role_ROLE_SUBAGENT {
			sys, err := system(&state{repo: "kiln"}, role, true, "It bakes for the person who asks.", "")
			if err != nil {
				t.Fatal(err)
			}
			mine, theirs, _ := strings.Cut(sys, "# The repository")
			if mine = strings.ReplaceAll(mine, callThem(), ""); strings.Contains(strings.ToLower(mine), "the person") || !strings.Contains(sys, callThem()) {
				t.Errorf("%s: still “the person”", role)
			}
			if !strings.Contains(theirs, "for the person who asks") {
				t.Errorf("%s: the repository's words were changed", role)
			}
		}
	}
	for _, x := range tools {
		if strings.Contains(strings.ToLower(named(x.desc+x.props)), "the person") {
			t.Errorf("%s: still “the person”", x.name)
		}
	}
	if got := named("The person who pays; ask the person's OK. A personal note."); got != "Sam, who pays; ask Sam's OK. A personal note." {
		t.Error(got)
	}
}
