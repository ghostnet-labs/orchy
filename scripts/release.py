#!/usr/bin/env python3
"""Builds orchy from main on GitHub, tries it, and makes it the newest release.

Every orchy takes a release by itself (internal/release), so nothing gets out
that wasn't tried. All tests are run here, without waiting for GitHub's. The
build is put on a clean Mac, a virtual one, where it has to take the place of
the release before it, become the next one by itself, and go back from one that
is broken. Its page has to come up there, and in Safari on a simulated iPhone.

  scripts/release.py            release what is on main now
  scripts/release.py --nightly  the same, but only if a program changed
  scripts/release.py --try      try it, and release nothing

Releases are named by date. It works in a folder of its own, so it doesn't
matter what is in this checkout. It needs gh signed in, what AGENTS.md lists for
building, Tart with a macOS image (images/build.sh macos), and Xcode.

It ends with 0 when all went well, or there was nothing to release; with 1 when
something is wrong with orchy; and with 3 when it couldn't be tried now.
"""
import fcntl
import hashlib
import io
import json
import os
import pathlib
import re
import shlex
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor

REPO = "ghostnet-labs/orchy"
ROOT = pathlib.Path(__file__).resolve().parent.parent
TREE = ROOT / ".claude/worktrees/release"
IMAGE = os.environ.get("ORCHY_MACOS_IMAGE", "orchy-macos-golden")
VM = "orchy-release-test"
PROGRAMS = ["--", ".", ":!*.md", ":!design", ":!scripts", ":!.github", ":!.githooks", ":!*_test.go", ":!web/test"]
PORT = 9099  # in the test Mac, where its releases are


class Wrong(Exception):
    """Something is wrong with orchy."""


class NotNow(Exception):
    """It couldn't be tried."""


def say(text):
    print(time.strftime("%-I:%M:%S %p  ") + text, flush=True)


def run(*command, cwd=TREE, timeout=1800, **more):
    p = subprocess.run([str(c) for c in command], cwd=cwd, capture_output=True, text=True, timeout=timeout, **more)
    if p.returncode:
        raise Wrong(f"{' '.join(str(c) for c in command)[:200]} failed:\n{(p.stdout + p.stderr)[-6000:]}")
    return p.stdout.strip()


def ask(*command, cwd=ROOT):
    """Something that isn't orchy's fault if it fails."""
    try:
        return run(*command, cwd=cwd, timeout=300)
    except (Wrong, subprocess.TimeoutExpired) as e:
        raise NotNow(str(e)) from None


def until(what, true, seconds, every=2):
    end = time.time() + seconds
    while time.time() < end:
        if (is_ := true()):
            return is_
        time.sleep(every)
    raise Wrong(f"{what}: not after {seconds} seconds")


# ---- What to release

def newest():
    r = json.loads(ask("gh", "release", "view", "-R", REPO, "--json", "tagName"))["tagName"]
    ask("git", "fetch", "--quiet", "--force", "origin", f"refs/tags/{r}:refs/tags/{r}")
    return r


def name_for_today():
    have = {r["tagName"] for r in json.loads(ask("gh", "release", "list", "-R", REPO, "-L", "50", "--json", "tagName"))}
    day, n = time.strftime("v%Y.%m.%d"), 1
    tag = day
    while tag in have:
        n += 1
        tag = f"{day}.{n}"
    return tag


def not_failed(sha):
    """GitHub checks each push too. That isn't waited for, as it can be long without a free Mac, but a failure there counts."""
    runs = json.loads(ask("gh", "run", "list", "-R", REPO, "-w", "checks", "-c", sha, "--json", "conclusion"))
    if runs and runs[0]["conclusion"] in ("failure", "timed_out"):
        raise NotNow("GitHub's checks failed for this version")


# ---- Building

def build(tag, to):
    run("npm", "ci", "--silent", cwd=TREE / "web")
    run("npm", "run", "build", cwd=TREE / "web")
    run("go", "run", "./cmd/orchy", "pack", to / "new.tar.gz", tag)
    run("go", "run", "./scripts/trialroom", to / "trial.sqlite")
    after, broken = f"{tag}.98", f"{tag}.99"
    run("go", "build", "-trimpath", "-ldflags", f"-X main.version={after}", "-o", to / "orchyd-next", "./cmd/orchyd")
    another(to / "new.tar.gz", to / "next.tar.gz", (to / "orchyd-next").read_bytes())
    another(to / "new.tar.gz", to / "broken.tar.gz", f'#!/bin/sh\n[ "$1" = -version ] && echo {broken} && exit\necho broken on purpose\nexit 1\n'.encode())
    return after, broken


def another(of, to, orchyd):
    """The same release with another orchyd."""
    with tarfile.open(of) as a, tarfile.open(to, "w:gz") as b:
        for m in a:
            data = a.extractfile(m).read()
            if m.name == "orchyd":
                data = orchyd
                m.size = len(data)
            b.addfile(m, io.BytesIO(data))


def tests():
    """What .github/workflows/checks.yml runs, each part on its own."""
    swift = [p.name for p in sorted((TREE / "mac").glob("*.swift")) if p.name != "icon.swift"]
    return [
        lambda: (run("go", "vet", "./..."), run("go", "test", "./...")),
        lambda: run("npm", "test", cwd=TREE / "web"),
        lambda: [run("cargo", *c.split(), cwd=TREE / "tui") for c in ("fmt --check", "clippy --all-targets -- -D warnings", "test")],
        lambda: run("swiftc", "-typecheck", "-swift-version", "5", "-target", "arm64-apple-macos14.0", *swift, cwd=TREE / "mac"),
    ]


# ---- On a clean Mac

def macs_on():
    vms = [v["Name"] for v in json.loads(ask("tart", "list", "--source", "local", "--format", "json")) if v["Running"]]
    return [v for v in vms if json.loads(ask("tart", "get", v, "--format", "json"))["OS"] == "darwin"]


class Mac:
    def __init__(self, tmp):
        end = time.time() + 40 * 60
        while len(macs_on()) > 1:  # macOS runs two at most
            if time.time() > end:
                raise NotNow("two virtual Macs are on, so there was no place to try it")
            time.sleep(30)
        self.off()
        ask("tart", "clone", IMAGE, VM)
        self.tart = subprocess.Popen(["tart", "run", "--no-graphics", VM], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        # Let in with the image's own well-known password, as images/build.sh is.
        self.key = tmp / "key"
        run("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", self.key, cwd=ROOT)
        password = tmp / "password"
        password.write_text("#!/bin/sh\necho admin\n")
        password.chmod(0o700)
        self.opts = ["-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "-o", "ConnectTimeout=20"]
        env = {**os.environ, "SSH_ASKPASS": str(password), "SSH_ASKPASS_REQUIRE": "force"}

        def let_in():
            ip = subprocess.run(["tart", "ip", VM], capture_output=True, text=True).stdout.strip()
            self.at = f"admin@{ip}"
            return ip and not subprocess.run(["ssh", "-o", "PubkeyAuthentication=no", *self.opts, self.at, "umask 077; mkdir -p ~/.ssh; cat >>~/.ssh/authorized_keys"],
                                             input=pathlib.Path(f"{self.key}.pub").read_text(), text=True, env=env, capture_output=True).returncode
        try:
            until("the test Mac lets nobody in", let_in, 180)
            until("nobody is logged in on the test Mac", lambda: self.do("launchctl print gui/501 >/dev/null 2>&1 && pgrep -x Dock >/dev/null", check=False) is not None, 120)
        except Wrong as e:
            self.off()
            raise NotNow(str(e)) from None

    def do(self, script, check=True, timeout=300):
        """Runs it as whoever is logged in there."""
        for _ in range(5):
            p = subprocess.run(["ssh", "-i", self.key, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", *self.opts, self.at, f"sudo launchctl asuser 501 sudo -u admin -H bash -c {shlex.quote(script)}"],
                               capture_output=True, text=True, timeout=timeout, stdin=subprocess.DEVNULL)
            if p.returncode != 255:  # ssh's own: a Mac that has just started can be too busy to let it in
                break
            time.sleep(5)
        if p.returncode:
            if check:
                raise Wrong(f"in the test Mac:\n{script}\n{(p.stdout + p.stderr)[-4000:]}")
            return None
        return p.stdout.strip()

    def put(self, *files):
        run("scp", "-i", self.key, "-o", "IdentitiesOnly=yes", *self.opts, *files, f"{self.at}:/tmp/r/", cwd=ROOT)

    def off(self):
        subprocess.run(["tart", "stop", VM, "--timeout", "5"], capture_output=True)
        subprocess.run(["tart", "delete", VM], capture_output=True)


def on_a_mac(tmp, old, tag, after, broken):
    mac = Mac(tmp)
    try:
        mac.do("mkdir -p /tmp/r")
        mac.put(*(tmp / f for f in ("old.tar.gz", "new.tar.gz", "next.tar.gz", "broken.tar.gz", "trial.sqlite")), TREE / "bootstrap.sh")
        mac.do(f"launchctl setenv ORCHY_RELEASES http://127.0.0.1:{PORT}/latest")
        mac.do('d="$HOME/Library/Application Support/orchy/rooms"; mkdir -p "$d"; mv /tmp/r/trial.sqlite "$d/"')
        mac.do(f"cd /tmp/r && echo '{{}}' > latest && (nohup /usr/bin/python3 -m http.server {PORT} --bind 127.0.0.1 >/dev/null 2>&1 </dev/null &)")

        def offer(name, file):
            digest = hashlib.sha256((tmp / file).read_bytes()).hexdigest()
            release = {"tag_name": name, "assets": [{"name": "orchy.tar.gz", "browser_download_url": f"http://127.0.0.1:{PORT}/{file}", "digest": f"sha256:{digest}"}]}
            mac.do(f"echo {shlex.quote(json.dumps(release))} > /tmp/r/latest.new && mv /tmp/r/latest.new /tmp/r/latest")

        def is_(name, state=None):
            last = mac.do('cat "$HOME/Library/Application Support/orchy/update/last.json"', check=False) if state else None
            return mac.do("~/.local/bin/orchyd -version", check=False) == name and '"Trial"' in (mac.do("curl -fs http://127.0.0.1:7477/api/rooms", check=False) or "") and (not state or f'"state":"{state}"' in (last or ""))

        def log():
            return mac.do("tail -40 ~/Library/Logs/orchy/orchyd.log; cat \"$HOME/Library/Application Support/orchy/update/\"{last.json,swap.log}", check=False) or ""

        def becomes(what, *want):
            try:
                until(what, lambda: is_(*want), 300)
            except Wrong as e:
                raise Wrong(f"{e}\n{log()}") from None
            say(f"  {what}")

        mac.do("ORCHY_BUILD=/tmp/r/old.tar.gz bash /tmp/r/bootstrap.sh")
        offer(tag, "new.tar.gz")
        if mac.do("~/.local/bin/orchyd -version", check=False) is None:  # it is from before orchy updated itself
            mac.do("ORCHY_BUILD=/tmp/r/new.tar.gz bash /tmp/r/bootstrap.sh")
            becomes(f"{old} was replaced by {tag}", tag)
        else:
            becomes(f"{old} became {tag}", tag, "held")

        mac.do("pkill -x orchy-notify; sleep 1; (nohup sudo tcpdump -i lo0 -A -l 'tcp port 7477' >/tmp/r/seen 2>/dev/null </dev/null &); sleep 2; open ~/Applications/Orchy.app")
        until("its window doesn't bring up the page on a Mac", lambda: mac.do("grep -aq 'GET /ws' /tmp/r/seen", check=False) is not None, 60)
        mac.do("sudo pkill tcpdump", check=False)
        say("  its window works")

        offer(after, "next.tar.gz")
        becomes("it became the next release by itself", after, "held")
        offer(broken, "broken.tar.gz")
        becomes("it went back from a broken one", after, "back")
    finally:
        mac.off()


# ---- On an iPhone

def listening():
    s = socket.create_server(("127.0.0.1", 0))
    return s, s.getsockname()[1]


def passing(to, seen):
    """Passes on to a port, noting what each connection asked for first."""
    server, port = listening()

    def pump(a, b, first=False):
        try:
            while data := a.recv(1 << 16):
                if first:
                    seen.append(data.split(b"\r\n")[0].decode(errors="replace"))
                b.sendall(data)
        except OSError:
            pass
        finally:
            for s in (a, b):
                try:
                    s.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass

    def serve():
        while True:
            try:
                a, _ = server.accept()
                b = socket.create_connection(("127.0.0.1", to))
            except OSError:
                return
            threading.Thread(target=pump, args=(a, b, True), daemon=True).start()
            threading.Thread(target=pump, args=(b, a), daemon=True).start()
    threading.Thread(target=serve, daemon=True).start()
    return port


def on_an_iphone(tmp):
    kinds = json.loads(ask("xcrun", "simctl", "list", "devices", "available", "--json"))["devices"]
    have = [(system, d) for system, ds in sorted(kinds.items()) for d in ds if "iOS" in system and d["name"].startswith("iPhone")]
    if not have:
        raise NotNow("Xcode has no iPhone to try it on")
    system, like = have[-1]
    subprocess.run(["xcrun", "simctl", "delete", "orchy release test"], capture_output=True)  # left by one that was stopped
    phone = ask("xcrun", "simctl", "create", "orchy release test", like["deviceTypeIdentifier"], system)
    with tarfile.open(tmp / "new.tar.gz") as t:
        (tmp / "orchyd").write_bytes(t.extractfile("orchyd").read())
    (tmp / "orchyd").chmod(0o755)
    held, port = listening()
    held.close()
    seen = []
    demo = subprocess.Popen([tmp / "orchyd", "--demo", "--addr", f"127.0.0.1:{port}", "--data-dir", tmp / "demo"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        ask("xcrun", "simctl", "boot", phone)
        ask("xcrun", "simctl", "bootstatus", phone)
        way = passing(port, seen)
        until("the demo doesn't start", lambda: socket.socket().connect_ex(("127.0.0.1", port)) == 0, 30)
        # Safari can miss the first address while the phone is still starting.
        for _ in range(4):
            subprocess.run(["xcrun", "simctl", "openurl", phone, f"http://127.0.0.1:{way}/"], capture_output=True)
            try:
                until("", lambda: any(s.startswith("GET /ws") for s in seen), 30)
                break
            except Wrong:
                pass
        else:
            raise (Wrong if seen else NotNow)(f"the page doesn't come up in Safari on an iPhone; it asked for {seen[:20]}")
        say("  it works on an iPhone")
    finally:
        demo.terminate()
        subprocess.run(["xcrun", "simctl", "shutdown", phone], capture_output=True)
        subprocess.run(["xcrun", "simctl", "delete", phone], capture_output=True)


# ----

def together(*parts):
    """Does all of these at once, and raises what went wrong, if anything did."""
    with ThreadPoolExecutor() as at_once:
        went = [e for t in [at_once.submit(p) for p in parts] if (e := t.exception())]
    if wrong := [e for e in went if not isinstance(e, NotNow)] or went:
        raise wrong[0]


def main():
    how = sys.argv[1:]
    if how not in ([], ["--nightly"], ["--try"]):
        print(__doc__)
        return 2
    (ROOT / ".claude/worktrees").mkdir(parents=True, exist_ok=True)
    lock = open(pathlib.Path(tempfile.gettempdir()) / "orchy-release.lock", "w")  # for every checkout: the test Mac is one
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    trying = how == ["--try"]
    ask("git", "fetch", "--quiet", "origin", "main")
    sha, old, tag = ask("git", "rev-parse", "HEAD" if trying else "origin/main"), newest(), name_for_today()
    if how == ["--nightly"] and not ask("git", "diff", "--name-only", old, sha, *PROGRAMS):
        say(f"nothing new since {old}")
        return 0
    if not trying:
        not_failed(sha)
    say(f"{'trying' if trying else 'releasing'} {sha[:9]} as {tag}, after {old}")
    subprocess.run(["git", "worktree", "remove", "--force", TREE], cwd=ROOT, capture_output=True)
    ask("git", "worktree", "add", "--quiet", "--detach", TREE, sha)
    tmp = pathlib.Path(tempfile.mkdtemp(prefix="orchy-release-"))
    try:
        ask("gh", "release", "download", old, "-R", REPO, "-p", "orchy.tar.gz", "-O", tmp / "old.tar.gz")
        after, broken = build(tag, tmp)
        say("  built")
        # One after the other: all at once, the Mac is too busy for a browser to start in time.
        together(*tests())
        say("  every test passes")
        together(lambda: on_a_mac(tmp, old, tag, after, broken), lambda: on_an_iphone(tmp))
        if trying:
            say("all of it works; nothing was released")
            return 0
        not_failed(sha)
        shutil.copy(tmp / "new.tar.gz", tmp / "orchy.tar.gz")
        notes = "\n".join(f"- {line}" for line in ask("git", "log", "--no-merges", "--format=%s", f"{old}..{sha}").splitlines() if re.match(r"(feat|fix|perf)\b", line)) or "Small changes."
        ask("gh", "release", "create", tag, tmp / "orchy.tar.gz", "-R", REPO, "--target", sha, "--title", tag, "--notes", notes)
        say(f"released {tag}")
        return 0
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
        subprocess.run(["git", "worktree", "remove", "--force", TREE], cwd=ROOT, capture_output=True)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except BlockingIOError:
        print("another release is being made")
        sys.exit(3)
    except NotNow as e:
        say(f"not now: {e}")
        sys.exit(3)
    except (Wrong, subprocess.TimeoutExpired) as e:
        say(f"wrong: {e}")
        sys.exit(1)
