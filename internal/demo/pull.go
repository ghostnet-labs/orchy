package demo

import (
	"time"

	"github.com/ghostnet-labs/orchy/internal/hands"
)

// PullLog is why its failed check failed.
const PullLog = "tests/test_install.py::test_uninstall_leaves_nothing FAILED\n\n>       assert not plist.exists()\nE       AssertionError: launchd wrote it back 40 ms after it was deleted\n\n1 failed, 40 passed in 12.31s\nProcess completed with exit code 1."

// Pull is the demo's pull request, partway through its checks.
func Pull() *hands.PullView {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	const at = "https://github.com/example/inkwell/pull/212"
	check := func(name, state string, began, took time.Duration, required bool) hands.CheckView {
		c := hands.CheckView{Name: name, Workflow: "checks", State: state, Required: required, URL: at + "/checks", Job: 1}
		if state != "queued" {
			c.Started = ago(began)
		}
		if took > 0 {
			c.Ended = ago(began - took)
		}
		return c
	}
	return &hands.PullView{URL: at, Number: 212, Title: demoPR.Title, Body: "inkd had to be started by hand after every restart. inkwell --install now sets it up as a per-user LaunchAgent, so it starts when you log in and restarts if it stops.", State: "OPEN", Author: "you", Head: demoPR.Head, Base: demoPR.Base, Commit: demoPR.Commit,
		Created: *ago(9 * time.Minute), Commits: 3, Files: 3, Added: 142, Removed: 18, Blocked: true, Auto: true, Review: "CHANGES_REQUESTED",
		Checks: []hands.CheckView{
			check("tests (macOS 27)", "failed", 8*time.Minute, 74*time.Second, true), check("build", "running", 3*time.Minute, 0, true), check("package", "queued", 0, 0, false),
			check("lint", "passed", 8*time.Minute, 21*time.Second, true), check("tests (Ubuntu)", "passed", 8*time.Minute, 58*time.Second, true), check("publish", "skipped", 8*time.Minute, time.Second, false),
		},
		Said: []hands.SaidView{
			{Author: "coverage", Bot: true, Text: "Coverage 91.4% (+0.6%) compared to main.", At: *ago(6 * time.Minute), URL: at},
			{Author: "sam", Text: "Should this wait for launchd to let go of the file before deleting it?", Path: "inkwell/launchd.py", Line: 88, At: *ago(4 * time.Minute), URL: at},
			{Author: "sam", Verdict: "asked for changes", Text: "Close. Only the uninstall race is left.", At: *ago(3 * time.Minute), URL: at},
		}}
}
