#!/usr/bin/env python3
"""Fix failed "checks" runs of ghostnet-labs/orchy, with nobody at the keyboard.

macOS runs this every 5 minutes, in the clone it was installed from (install.sh).
It asks GitHub which branches' newest run failed. Usually none did, and it ends
there, with no AI and no tokens used. For a failure on main or on a branch of
the repository it starts Claude Code once, in Auto mode and in a worktree of
its own, with fix_checks.md. A run that only failed because GitHub had no machine
free for a job is started again instead, with no AI. A pull request from a fork is a stranger's code: it is
only announced, never fetched, built or run here.

  fix_checks.py         look, and fix what failed
  fix_checks.py --look  only say what it would do

What it did: ~/.local/state/orchy-fix-checks/ (log.txt, one file per fix, and
seen.json, what was dealt with). Stop it:
  launchctl bootout gui/$(id -u)/com.ghostnet.orchy-fix-checks
"""
import fcntl
import json
import os
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

REPO = "ghostnet-labs/orchy"
HOME = Path.home()
CLONE = Path.cwd()
HERE = Path(__file__).resolve().parent
STATE = HOME / ".local/state/orchy-fix-checks"
SEEN = STATE / "seen.json"
MINUTES = 90  # the longest one fix may take
TRIES = 6  # how often a run may start, about two hours of GitHub having no machine for it
A_DAY = 3  # most fixes begun for one branch in 24 hours, so a fix that fails can't go round for ever

ENV = {k: v for k, v in os.environ.items() if not k.startswith(("ANTHROPIC_", "CLAUDE"))}  # the person's Claude plan, never an API key
ENV["PATH"] = f"{HOME}/.local/bin:/opt/homebrew/opt/rustup/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"


def run(*args, cwd=CLONE):
    return subprocess.run(args, cwd=cwd, env=ENV, text=True, capture_output=True, check=True, timeout=300).stdout


def gh(path):
    return json.loads(run("gh", "api", path))


def log(text):
    with open(STATE / "log.txt", "a") as f:
        f.write(time.strftime("%Y-%m-%d %H:%M ") + text + "\n")


def banner(text):
    log(text)
    subprocess.run(["osascript", "-e", "on run argv", "-e", 'display notification (item 1 of argv) with title "orchy checks" sound name "Submarine"', "-e", "end run", text[:200]], check=False)


def failures(runs):
    """The newest run of each branch, where it failed. Runs come newest first."""
    newest = {}
    for r in runs:
        newest.setdefault((r["event"], (r["head_repository"] or {}).get("full_name"), r["head_branch"]), r)
    return [r for r in newest.values() if r["conclusion"] in ("failure", "timed_out", "startup_failure")]


def current(r, fork):
    """Whether the failed commit is still what its branch or open pull request has."""
    if r["event"] == "pull_request":
        return any(p["state"] == "open" and p["head"]["sha"] == r["head_sha"] for p in gh(f"repos/{REPO}/commits/{r['head_sha']}/pulls"))
    return not fork and run("git", "ls-remote", "origin", f"refs/heads/{r['head_branch']}").split("\t")[0] == r["head_sha"]


def unstarted(r):
    """Whether it failed only because GitHub never found a machine for a job."""
    bad = [j for j in gh(f"repos/{REPO}/actions/runs/{r['id']}/jobs")["jobs"] if j["conclusion"] not in ("success", "skipped")]
    return bool(bad) and all(not j["steps"] and not j["runner_name"] for j in bad)


def fix(sha, branch, prompt):
    """Has Claude fix it, and returns the last thing it said. The nightly release uses this too (nightly.py)."""
    tree = CLONE / f".claude/worktrees/checks-{sha[:9]}"
    run("git", "fetch", "--quiet", "origin", branch)
    if tree.exists():  # left by a fix that was cut off
        run("git", "worktree", "remove", "--force", str(tree))
    run("git", "worktree", "add", "--quiet", "--detach", str(tree), sha)
    try:
        # The commit hook reads its list of private words here, and checks nothing without it.
        shutil.copytree(CLONE / ".local", tree / ".local")
        out = STATE / f"{time.strftime('%Y-%m-%d-%H%M')}-{sha[:9]}.txt"
        with open(out, "w") as f:
            p = subprocess.Popen(["claude", "-p", "--permission-mode", "auto", "--strict-mcp-config", "--name", f"orchy checks {sha[:9]}"],
                                 cwd=tree, env=ENV, text=True, stdin=subprocess.PIPE, stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                p.communicate(prompt, timeout=MINUTES * 60)
            except subprocess.TimeoutExpired:
                os.killpg(p.pid, signal.SIGTERM)
                p.wait(30)
                return f"Needs you: the fix for {branch} took over {MINUTES} minutes and was stopped. {out}"
        said = out.read_text().strip()
        if p.returncode or not said:
            return f"Needs you: Claude couldn't work on {branch}. {out}"
        return next((l for l in said.splitlines() if l.startswith(("Fixed:", "Needs you:"))), f"Needs you: no clear result for {branch}. {out}")
    finally:
        run("git", "worktree", "remove", "--force", str(tree))


def main():
    look = "--look" in sys.argv
    STATE.mkdir(parents=True, exist_ok=True)
    lock = open(STATE / "lock", "w")
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        return  # a fix is under way
    try:
        failed = failures(gh(f"repos/{REPO}/actions/workflows/checks.yml/runs?per_page=50")["workflow_runs"])
    except (subprocess.SubprocessError, ValueError) as e:
        return log(f"couldn't ask GitHub: {getattr(e, 'stderr', '') or e}".strip())
    seen = json.loads(SEEN.read_text()) if SEEN.exists() else {}
    for r in failed:
        sha, branch = r["head_sha"], r["head_branch"]
        fork = (r["head_repository"] or {}).get("full_name") != REPO
        if sha in seen or not current(r, fork):
            continue
        idle = not fork and unstarted(r)
        if idle and r["run_attempt"] < TRIES:
            if look:
                print(f"start again: {branch} at {sha[:9]}, {r['html_url']}")
            else:
                log(f"GitHub had no machine for {branch} at {sha[:9]}, starting it again: {r['html_url']}")
                run("gh", "run", "rerun", str(r["id"]), "-R", REPO, "--failed")
            continue
        if look:
            print(f"{'announce' if fork else 'fix'}: {branch} at {sha[:9]}, {r['html_url']}")
            continue
        begun = sum(1 for x in seen.values() if x["branch"] == branch and not x["fork"] and time.time() - x["at"] < 86400)
        seen[sha] = {"branch": branch, "fork": fork, "at": time.time()}
        SEEN.write_text(json.dumps(seen, indent=1))  # before the fix, so one that crashes isn't begun again
        if fork:
            banner(f"Needs you: the checks failed on a pull request from outside. {r['html_url']}")
        elif idle:
            banner(f"Needs you: GitHub had no machine for {branch} {TRIES} times. {r['html_url']}")
        elif begun >= A_DAY:
            banner(f"Needs you: {branch} failed again after {A_DAY} fixes today. {r['html_url']}")
        else:
            log(f"fixing {branch} at {sha[:9]}: {r['html_url']}")
            try:
                banner(fix(sha, branch, (HERE / "fix_checks.md").read_text().replace("{RUN}", str(r["id"])).replace("{BRANCH}", branch).replace("{SHA}", sha).replace("{CLONE}", str(CLONE))))
            except (subprocess.SubprocessError, OSError) as e:
                banner(f"Needs you: couldn't start on {branch}: {getattr(e, 'stderr', '') or e}")


if __name__ == "__main__":
    main()
