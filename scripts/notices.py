#!/usr/bin/env python3
"""Writes the licences of everything built into orchy's programs to a file.

They ask to be passed on with the programs, so each release carries them in the
app. Usage: scripts/notices.py <file>, after `npm ci` in web/.
"""
import json
import pathlib
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent


def run(where, *command):
    return subprocess.run(command, cwd=ROOT / where, check=True, capture_output=True, text=True).stdout


def texts(folder):
    names = ("license", "licence", "copying", "notice", "unlicense")
    return [p.read_text(errors="replace").strip() for p in sorted(pathlib.Path(folder).iterdir())
            if p.is_file() and p.name.lower().startswith(names) and p.suffix not in (".go", ".rs", ".js")]


go = pathlib.Path(run(".", "go", "env", "GOROOT").strip())
parts = [("Go's standard library", "", texts(go) or texts(go.parent))]  # Homebrew keeps it a folder up

modules = run(".", "go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/...")
for line in sorted(set(filter(None, modules.splitlines()))):
    name, folder = line.split("\t")
    parts.append((name, "", texts(folder)))

for path, p in json.loads((ROOT / "web/package-lock.json").read_text())["packages"].items():
    if path and not p.get("dev"):
        parts.append((path.split("node_modules/")[-1] + " " + p["version"], p["license"], texts(ROOT / "web" / path)))

target = "aarch64-apple-darwin"
used = set(run("tui", "cargo", "tree", "--locked", "-e", "normal,no-proc-macro", "--target", target, "--prefix", "none", "-f", "{p}").splitlines())
used = {tuple(line.split()[:2]) for line in used if line}
parts.append(("Rust's standard library", "MIT OR Apache-2.0", []))
for p in json.loads(run("tui", "cargo", "metadata", "--locked", "--format-version", "1", "--filter-platform", target))["packages"]:
    if p["source"] and (p["name"], "v" + p["version"]) in used:
        parts.append((p["name"] + " " + p["version"], p["license"] or "", texts(pathlib.Path(p["manifest_path"]).parent)))

# Said once each, with everything they are for.
said, bare = {}, []
for name, licence, found in parts:
    if not found and not licence:
        sys.exit(f"{name} doesn't say what its licence is")
    if not found:
        bare.append(f"{name} ({licence})")
    for text in found:
        said.setdefault(text, []).append(name)

with open(sys.argv[1], "w") as f:
    f.write("orchy\n\n" + (ROOT / "LICENSE").read_text().strip() + "\n\n")
    f.write("It is built with the work of others, under the licences below.\n\n")
    f.write("These name their licence and come without its text, which is among those below:\n\n" + "\n".join("  " + b for b in bare) + "\n")
    for text, names in said.items():
        f.write("\n" + "=" * 78 + "\n" + "\n".join(names) + "\n" + "=" * 78 + "\n\n" + text + "\n")
