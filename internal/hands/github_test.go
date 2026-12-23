package hands

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

// onGitHub is a person's clone, its repository on a GitHub kept in a folder, a
// gh that answers from files and logs what it was asked, and a finished
// branch in orchyd's copy.
func onGitHub(t *testing.T) (h *Hands, clone, remote, api string) {
	t.Helper()
	hub, bin, dir := t.TempDir(), t.TempDir(), t.TempDir()
	clone, api = t.TempDir(), t.TempDir()
	remote = filepath.Join(hub, "o", "r.git")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	sh(t, hub, `git init -q --bare -b main o/r.git`)
	sh(t, clone, `git init -q -b main; echo one > a.txt; git add .; git commit -qm "feat: start"
		git remote add origin "file://`+hub+`/o/r.git"; git push -q origin main`)
	os.WriteFile(filepath.Join(api, "open"), []byte("[]"), 0o600)
	os.WriteFile(filepath.Join(bin, "gh"), []byte(`#!/bin/bash
		echo "$2" >> "`+api+`/log"
		case "$*" in
		*PUT*) cat > "`+api+`/put"; cat "`+api+`/put-reply" 2>/dev/null || echo '{}'; [ ! -e "`+api+`/put-reply" ];;
		*PATCH*) cat > "`+api+`/patched"; echo '{}';;
		*graphql*) if [ -e "`+api+`/pr" ]; then cat "`+api+`/pr"; exit; fi; cat > "`+api+`/merge"; cat "`+api+`/merge-reply" 2>/dev/null || echo '{}'; [ ! -e "`+api+`/merge-reply" ];;
		*POST*) cat > "`+api+`/created"; echo '[{"node_id":"N1","html_url":"https://x/pull/7"}]' > "`+api+`/open"; echo '{"node_id":"N1","html_url":"https://x/pull/7"}';;
		*) cat "`+api+`/open";;
		esac`), 0o700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	h = New(Config{Dir: dir, From: clone, Base: "main", GitHub: "file://" + hub}, &office{})
	if err := h.repo.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	sh(t, work, `git clone -q -b main "`+h.Repo()+`" w; cd w; git checkout -qb orchy/t-1; echo two > b.txt; git add .; git commit -qm "feat: add b"; git push -q origin orchy/t-1`)
	return h, clone, remote, api
}

func TestAPullRequestIsTriedThenOpenedOnceExactlyAsApproved(t *testing.T) {
	h, clone, remote, api := onGitHub(t)
	before := sh(t, clone, `git for-each-ref; git count-objects`)
	pr, err := h.Propose(t.Context(), "orchy/t-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sh(t, remote, `git branch --list`); pr.Repo != "o/r" || strings.Contains(got, "orchy") {
		t.Fatalf("proposing it pushed: %v; branches %s", pr, got)
	}
	// What was approved is what goes out, though the branch has moved on.
	sh(t, t.TempDir(), `git clone -q -b orchy/t-1 "`+h.Repo()+`" w; cd w; git commit -q --allow-empty -m "feat: later"; git push -q`)
	pr.Title, pr.Body = "feat: add b", "## Why\n$(touch pwned) `x` \"quoted\""
	for range 2 {
		link, note, err := h.Open(t.Context(), pr, true)
		if err != nil || note != "" || link != "https://x/pull/7" {
			t.Fatalf("%q %q %v", link, note, err)
		}
	}
	if got := sh(t, remote, `git rev-parse orchy/t-1`); got != pr.Commit {
		t.Errorf("pushed %s, not the approved %s", got, pr.Commit)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(api, name)); return string(b) }
	if got := read("created"); !strings.Contains(got, `"title":"feat: add b"`) || !strings.Contains(got, `$(touch pwned)`) || !strings.Contains(got, `"base":"main"`) {
		t.Errorf("created with %s", got)
	}
	if got := read("merge"); !strings.Contains(got, "REBASE") || !strings.Contains(got, pr.Commit) {
		t.Errorf("auto-merge asked with %s", got)
	}
	if n := strings.Count(read("log"), "repos/o/r/pulls\n"); n != 1 {
		t.Errorf("opened %d times", n)
	}
	if after := sh(t, clone, `git for-each-ref; git count-objects`); after != before {
		t.Errorf("the person's clone changed:\n%s\n%s", before, after)
	}
	if _, err := h.Propose(t.Context(), "orchy/t-1", nil); err == nil || !strings.Contains(err.Error(), "already has an open pull request") {
		t.Errorf("a second one: %v", err)
	}
}

func TestNothingIsProposedThatCouldNotOrShouldNotGoOut(t *testing.T) {
	h, clone, remote, api := onGitHub(t)
	refused := func(why, want string) {
		t.Helper()
		if _, err := h.Propose(t.Context(), "orchy/t-1", nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", why, err)
		}
	}
	// The person's own hook, reading the commits without fetching them.
	sh(t, clone, `printf '#!/bin/sh\nread -r _ sha _ _; git log -1 --format="no: %%s" $sha; exit 1\n' > .git/hooks/pre-push; chmod +x .git/hooks/pre-push`)
	refused("their hook", "no: feat: add b")
	sh(t, clone, `rm .git/hooks/pre-push`)

	sh(t, clone, `git commit -q --allow-empty -m "chore: private so far"`)
	if err := h.repo.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	sh(t, t.TempDir(), `git clone -q -b main "`+h.Repo()+`" w; cd w; git checkout -qb orchy/t-1; git commit -q --allow-empty -m "feat: on top"; git push -qf origin orchy/t-1`)
	refused("their unpushed commit", "chore: private so far")
	sh(t, clone, `git push -q origin main`)

	sh(t, t.TempDir(), `git clone -q "`+remote+`" w; cd w; git checkout -qb orchy/t-1; git commit -q --allow-empty -m "feat: someone else's"; git push -q origin orchy/t-1`)
	refused("someone's branch of that name", "push was refused")

	sh(t, clone, `git remote set-url origin https://gitlab.com/o/r`)
	refused("a repository elsewhere", "isn't on GitHub")
	if _, err := os.Stat(filepath.Join(api, "created")); err == nil {
		t.Error("something was opened")
	}
}

func TestAutoMergeThatCannotBeSetIsSaid(t *testing.T) {
	h, _, _, api := onGitHub(t)
	os.WriteFile(filepath.Join(api, "merge-reply"), []byte(`{"errors":[{"message":"Auto merge is not allowed for this repository"}]}`), 0o600)
	pr, err := h.Propose(t.Context(), "orchy/t-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	link, note, err := h.Open(context.Background(), pr, true)
	if err != nil || link == "" || !strings.Contains(note, "not allowed for this repository") {
		t.Errorf("%q %q %v", link, note, err)
	}
}

func TestOnlyWhatTheCardShowedIsMerged(t *testing.T) {
	h, _, _, api := onGitHub(t)
	pr := &pb.PullRequest{Repo: "o/r", Commit: "abc", Url: "https://github.com/o/r/pull/7"}
	stands := func(state, commit, mergeable, check string) {
		os.WriteFile(filepath.Join(api, "pr"), []byte(`{"data":{"repository":{"pullRequest":{"state":"`+state+`","headRefOid":"`+commit+`","mergeable":"`+mergeable+`",
			"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[{"name":"tests",`+check+`,"checkSuite":{"status":"COMPLETED"}}]}}}}]}}}}}`), 0o600)
	}
	put := func() string { b, _ := os.ReadFile(filepath.Join(api, "put")); return string(b) }
	const green = `"status":"COMPLETED","conclusion":"SUCCESS"`
	for want, x := range map[string][4]string{
		"closed":         {"CLOSED", "abc", "MERGEABLE", green},
		"changed since":  {"OPEN", "def", "MERGEABLE", green},
		"conflicts":      {"OPEN", "abc", "CONFLICTING", green},
		"“tests” failed": {"OPEN", "abc", "MERGEABLE", `"status":"COMPLETED","conclusion":"FAILURE"`},
		"still running":  {"OPEN", "abc", "MERGEABLE", `"status":"IN_PROGRESS","conclusion":""`},
	} {
		stands(x[0], x[1], x[2], x[3])
		if err := h.Merge(t.Context(), pr); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if put() != "" {
		t.Fatalf("merged with %s", put())
	}
	stands("MERGED", "abc", "UNKNOWN", green) // answered, then cut off: it is merged once
	if err := h.Merge(t.Context(), pr); err != nil || put() != "" {
		t.Errorf("%v, merged again with %s", err, put())
	}
	stands("OPEN", "abc", "MERGEABLE", green)
	if err := h.Merge(t.Context(), pr); err != nil || !strings.Contains(put(), `"sha":"abc"`) || !strings.Contains(put(), `"merge_method":"rebase"`) {
		t.Errorf("%v, with %s", err, put())
	}
	if b, _ := os.ReadFile(filepath.Join(api, "log")); !strings.Contains(string(b), "repos/o/r/pulls/7/merge\n") {
		t.Errorf("asked %s", b)
	}
	os.WriteFile(filepath.Join(api, "put-reply"), []byte(`{"message":"Rebase merges are not allowed on this repository."}`), 0o600)
	if err := h.Merge(t.Context(), pr); err == nil || !strings.Contains(err.Error(), "not allowed on this repository") {
		t.Errorf("GitHub's no: %v", err)
	}
}

func TestGitHubNames(t *testing.T) {
	for from, want := range map[string]string{
		"https://github.com/o/r": "o/r", "https://github.com/o/r.git": "o/r", "git@github.com:o/r.git": "o/r", "ssh://git@github.com/o/r.git": "o/r",
		"https://github.com.evil.com/o/r": "", "https://github.com/o/r/../../x": "", "https://gitlab.com/o/r": "", "": "",
	} {
		if got := New(Config{From: from}, nil).GitHub(t.Context()); got != want {
			t.Errorf("%q: %q", from, got)
		}
	}
}

func TestAFixReplacesOnlyWhatOrchydPushed(t *testing.T) {
	h, _, remote, api := onGitHub(t)
	pr, err := h.Propose(t.Context(), "orchy/t-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Url, _, err = h.Open(t.Context(), pr, true); err != nil {
		t.Fatal(err)
	}
	pr.Url = "https://github.com/o/r/pull/7"
	// Amended, as repositories that want one commit per change ask.
	sh(t, t.TempDir(), `git clone -q -b orchy/t-1 "`+h.Repo()+`" w; cd w; echo three > b.txt; git commit -qa --amend -m "feat: add b, fixed"; git push -qf`)
	fix, err := h.Propose(t.Context(), "orchy/t-1", pr)
	if err != nil || fix.Url != pr.Url || fix.Replaces != pr.Commit || fix.Commit == pr.Commit {
		t.Fatalf("%v %v", fix, err)
	}
	fix.Title = "feat: add b, fixed"
	for range 2 { // again after a restart changes nothing
		if link, note, err := h.Open(t.Context(), fix, false); err != nil || note != "" || link != pr.Url {
			t.Fatalf("%q %q %v", link, note, err)
		}
	}
	if got := sh(t, remote, `git rev-parse orchy/t-1`); got != fix.Commit {
		t.Errorf("GitHub has %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(api, "patched")); !strings.Contains(string(b), "feat: add b, fixed") {
		t.Errorf("the title wasn't updated: %s", b)
	}
	// The person pushes to the branch: theirs is never replaced.
	sh(t, t.TempDir(), `git clone -q -b orchy/t-1 "`+remote+`" w; cd w; git commit -q --allow-empty -m "fix: by hand"; git push -q`)
	sh(t, t.TempDir(), `git clone -q -b orchy/t-1 "`+h.Repo()+`" w; cd w; git commit -q --allow-empty -m "feat: more"; git push -q`)
	if _, err := h.Propose(t.Context(), "orchy/t-1", fix); err == nil || !strings.Contains(err.Error(), "push was refused") {
		t.Errorf("over the person's commit: %v", err)
	}
}

func TestTheBaseComesFromGitHub(t *testing.T) {
	h, clone, remote, _ := onGitHub(t)
	sh(t, t.TempDir(), `git clone -q "`+remote+`" w; cd w; git commit -q --allow-empty -m "feat: merged there"; git push -q`)
	tip := func() string { return sh(t, h.Repo(), `git log -1 --format=%s main`) }
	if err := h.Refresh(t.Context()); err != nil || tip() != "feat: merged there" {
		t.Errorf("%v, at %q", err, tip())
	}
	sh(t, remote, `mv refs refs-gone`) // out of reach: what was fetched stays, though the clone is older
	if err := h.Refresh(t.Context()); err != nil || tip() != "feat: merged there" {
		t.Errorf("%v, at %q", err, tip())
	}
	fresh := New(Config{Dir: t.TempDir(), From: clone, Base: "main", GitHub: h.cfg.GitHub}, &office{})
	if err := fresh.Refresh(t.Context()); err != nil || !fresh.repo.has(t.Context(), "main") {
		t.Errorf("never reached: %v", err)
	}
}
