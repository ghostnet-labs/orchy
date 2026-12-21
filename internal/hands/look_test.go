package hands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheCodeAndGitHubAreOnlyRead(t *testing.T) {
	h, clone, _, api := onGitHub(t)
	before := sh(t, clone, `git for-each-ref`)
	ctx := t.Context()
	if out, err := h.Search(ctx, "main", "ON[e]", ""); err != nil || out != "a.txt:1:one\n" {
		t.Errorf("search: %q %v", out, err)
	}
	if out, err := h.Search(ctx, "main", "-nothing-", "a.txt"); err != nil || out != "Nothing matches." {
		t.Errorf("no match: %q %v", out, err)
	}
	if _, err := h.Search(ctx, "main", "(", ""); err == nil {
		t.Error("a broken pattern said nothing")
	}
	if out, err := h.Log(ctx, "orchy/t-1", "b.txt"); err != nil || !strings.Contains(out, "feat: add b") || strings.Contains(out, "start") {
		t.Errorf("log: %q %v", out, err)
	}
	if ch, err := h.Change(ctx, "main", "orchy/t-1"); err != nil || len(ch.Each) != 1 || ch.Each[0].Path != "b.txt" || ch.Each[0].Added != 1 || ch.Each[0].Removed != 0 {
		t.Errorf("change: %+v %v", ch, err)
	}
	reply := func(json string) { os.WriteFile(filepath.Join(api, "open"), []byte(json), 0o600) }
	reply(`{"visibility":"private","description":"Pots","default_branch":"main","pushed_at":"2026-12-21T10:00:00Z","html_url":"https://x/o/r"}`)
	if out, err := h.ReadGitHub(ctx, "repository", 0); err != nil || !strings.Contains(out, "o/r is private.") || !strings.Contains(out, "Pots") {
		t.Errorf("repository: %q %v", out, err)
	}
	reply(`[{"number":3,"title":"Too hot","state":"open","author_association":"NONE","user":{"login":"kim"}},{"number":4,"title":"A fix","state":"open","author_association":"OWNER","user":{"login":"pat"},"pull_request":{}}]`)
	if out, err := h.ReadGitHub(ctx, "issues", 0); err != nil || !strings.Contains(out, "#3 [open] Too hot, by @kim (an outsider)") || strings.Contains(out, "A fix") {
		t.Errorf("issues: %q %v", out, err)
	}
	for what, n := range map[string]int{"issue": 0, "../../user": 1} {
		if _, err := h.ReadGitHub(ctx, what, n); err == nil {
			t.Errorf("%s %d was read", what, n)
		}
	}
	for _, name := range []string{"created", "patched", "merge"} {
		if _, err := os.Stat(filepath.Join(api, name)); err == nil {
			t.Errorf("reading %s something on GitHub", name)
		}
	}
	if after := sh(t, clone, `git for-each-ref`); after != before {
		t.Error("the person's clone changed")
	}
	sh(t, clone, `git remote set-url origin https://gitlab.com/o/r`)
	if _, err := h.ReadGitHub(ctx, "repository", 0); err == nil {
		t.Error("a repository elsewhere")
	}
}
