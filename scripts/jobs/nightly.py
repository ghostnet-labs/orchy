#!/usr/bin/env python3
"""Makes orchy's nightly release, with main's own scripts/release.py.

macOS runs this at 3 AM, in the clone it was installed from (install.sh). It uses
no AI for that. Usually it is done in 10 minutes; it is stopped at 55, as the
person's Mac has other work from 4 to 5:30 AM that needs a virtual Mac. When
something in orchy doesn't work, it waits until then and starts Claude Code once
with nightly.md, the way fix_checks.py does for GitHub's checks. What is fixed
goes out the next night. What it did is in
~/.local/state/orchy-nightly/, one file a night. Stop it:
  launchctl bootout gui/$(id -u)/com.ghostnet.orchy-nightly
"""
import os
import fcntl
import signal
import subprocess
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True
import fix_checks  # noqa: E402

HOME = Path.home()
CLONE = Path.cwd()
TREE = CLONE / ".claude/worktrees/nightly"
STATE = HOME / ".local/state/orchy-nightly"
MINUTES = 55
ENV = {**os.environ, "PATH": f"{HOME}/.local/bin:/opt/homebrew/opt/rustup/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"}


def git(*args, check=True):
    return subprocess.run(["git", *args], cwd=CLONE, env=ENV, check=check, capture_output=True, text=True)


def banner(text):
    subprocess.run(["osascript", "-e", "on run argv", "-e", 'display notification (item 1 of argv) with title "orchy nightly release" sound name "Submarine"', "-e", "end run", text[:200]])


def fix(sha, out, at=(5, 30)):
    """Has Claude find out why, and fix it on main."""
    now = time.localtime()
    time.sleep(max(0, (at[0] - now.tm_hour) * 3600 + (at[1] - now.tm_min) * 60))
    fix_checks.STATE.mkdir(parents=True, exist_ok=True)
    with open(fix_checks.STATE / "lock", "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)  # one fix at a time, of either kind
        fix_checks.log(f"fixing the nightly release of {sha[:9]}: {out}")
        said = fix_checks.fix(sha, "main", (Path(__file__).parent / "nightly.md").read_text().replace("{LOG}", str(out)).replace("{SHA}", sha).replace("{CLONE}", str(CLONE)))
    fix_checks.log(said)
    banner(said)


def main():
    STATE.mkdir(parents=True, exist_ok=True)
    out = STATE / time.strftime("%Y-%m-%d-%H%M.txt")
    git("worktree", "remove", "--force", str(TREE), check=False)
    git("worktree", "prune")
    git("fetch", "--quiet", "origin", "main")
    sha = git("rev-parse", "origin/main").stdout.strip()
    git("worktree", "add", "--quiet", "--detach", str(TREE), sha)
    try:
        with open(out, "w") as f:
            p = subprocess.Popen(["/opt/homebrew/bin/python3", "scripts/release.py", "--nightly"], cwd=TREE, env=ENV, stdout=f, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                code = p.wait(MINUTES * 60)
            except subprocess.TimeoutExpired:
                os.killpg(p.pid, signal.SIGTERM)
                p.wait(60)
                subprocess.run(["tart", "stop", "orchy-release-test", "--timeout", "5"], env=ENV, capture_output=True)
                subprocess.run(["tart", "delete", "orchy-release-test"], env=ENV, capture_output=True)
                code = "it took too long"
    finally:
        git("worktree", "remove", "--force", str(TREE), check=False)
    if code == 1:
        banner("No release: something doesn't work. Claude looks into it at 5:30 AM.")
        fix(sha, out)
    elif code:
        banner(f"No release tonight: it couldn't be tried. {out}")


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        banner(f"The nightly release stopped: {e}")
        raise
