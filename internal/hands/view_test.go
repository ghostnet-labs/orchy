package hands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThePersonSeesTheWholePullRequest(t *testing.T) {
	h, _, _, _ := onGitHub(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	reply := filepath.Join(bin, "pr")
	os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/bash\ncat "+reply+"\n"), 0o700)
	os.WriteFile(reply, []byte(`{"data":{"repository":{"pullRequest":{"number":7,"title":"T","state":"OPEN","mergeStateStatus":"BLOCKED","additions":5,"deletions":2,"changedFiles":2,"bodyText":"why","author":{"login":"pat","avatarUrl":"https://avatars.githubusercontent.com/u/1"},
		"comments":{"totalCount":60,"nodes":[{"bodyText":"<b>hi</b>","createdAt":"2026-12-29T10:00:00Z","url":"javascript:alert(1)","author":{"login":"stranger","avatarUrl":"https://elsewhere.example/x.png","__typename":"User"}},{"bodyText":"gone","createdAt":"2026-12-29T12:00:00Z","author":null}]},
		"reviews":{"totalCount":2,"nodes":[{"bodyText":"","state":"COMMENTED","submittedAt":"2026-12-29T11:00:00Z","author":{"login":"pat","__typename":"User"}},{"bodyText":"","state":"APPROVED","submittedAt":"2026-12-29T11:30:00Z","author":{"login":"pat","__typename":"User"}}]},
		"reviewThreads":{"totalCount":1,"nodes":[{"isResolved":true,"path":"a.go","line":3,"comments":{"totalCount":1,"nodes":[{"bodyText":"rename","createdAt":"2026-12-29T11:00:00Z","author":{"login":"bot","__typename":"Bot"}}]}}]},
		"commits":{"totalCount":3,"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"totalCount":7,"nodes":[
			{"name":"test","status":"COMPLETED","conclusion":"CANCELLED","databaseId":4},
			{"name":"test","status":"COMPLETED","conclusion":"SUCCESS","databaseId":5,"isRequired":true,"detailsUrl":"https://github.com/x","checkSuite":{"workflowRun":{"databaseId":9,"workflow":{"name":"CI"}}}},
			{"name":"slow","status":"IN_PROGRESS","databaseId":6},{"name":"later","status":"QUEUED","databaseId":7},{"name":"bad","status":"COMPLETED","conclusion":"TIMED_OUT","databaseId":8},
			{"context":"external","state":"PENDING","targetUrl":"http://plain"},{"context":"other","state":"ERROR"}]}}}}]}}}}}`), 0o600)
	v, err := h.View(t.Context(), "https://github.com/o/r/pull/7")
	if err != nil {
		t.Fatal(err)
	}
	if v.Commits != 3 || !v.Blocked || !v.MoreSaid || v.MoreCheck || v.Added != 5 || v.Author != "pat" || v.Avatar == "" || v.Body != "why" {
		t.Errorf("%+v", v)
	}
	var checks, said string
	for _, c := range v.Checks {
		checks += c.Name + ":" + c.State + " "
	}
	if want := "bad:failed other:failed external:running slow:running later:queued test:passed "; checks != want {
		t.Errorf("checks %q, not %q", checks, want)
	}
	if c := v.Checks[5]; c.Job != 5 || c.Workflow != "CI" || !c.Required || c.URL == "" || v.Checks[2].URL != "" {
		t.Errorf("%+v", v.Checks)
	}
	for _, x := range v.Said {
		said += x.Author + ":" + x.Verdict + x.Text + " "
	}
	if want := "stranger:<b>hi</b> bot:rename pat:approved someone who left GitHub:gone "; said != want {
		t.Errorf("said %q, not %q", said, want)
	}
	if v.Said[0].URL != "" || v.Said[0].Avatar != "" || !v.Said[1].Bot || !v.Said[1].Resolved || v.Said[1].Line != 3 {
		t.Errorf("%+v", v.Said)
	}
}
