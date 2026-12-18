# AGENTS.md

Guidance for coding agents (Claude Code, Codex) working in this repository.

## Project

orchy: standing crews of AI agents that coordinate work in rooms. Nothing is built yet. `PLAN.md` is the record of every decision and the open questions; `ROADMAP.md` places every feature in a release; `design/` holds the UI mockups. Read `PLAN.md` before changing anything, and record each new decision there with a line in its Log.

## Workflow

- The repository is private and on a free GitHub plan, so there are no rulesets, branch protection or auto-merge. Commit and push straight to `main`; no pull requests.
- Commit each finished, checked change on its own. One logical change per commit.
- Enable the hooks once per clone: `git config core.hooksPath .githooks`.

## Commit messages

- First line: `type: summary` or `type(scope): summary`, lowercase type, at most 72 characters, no trailing period. Types: feat, fix, docs, test, ci, refactor, perf, style, chore, revert.
- Add a short body explaining why when it is not obvious.
- `.githooks/commit-msg` checks this; never skip hooks with `--no-verify`.

## Schema

- The wire format lives in `proto/orchy/v1/`. After changing it, run `buf build && buf lint` (install with `brew install buf`); both must pass. Once clients exist, also run `buf breaking --against '.git#branch=main'` so old clients keep working.

## Secrets

- `.githooks/pre-commit` runs `gitleaks` on staged changes and blocks any secret. It needs `gitleaks` installed.
- Room data (prompts, crew templates, room history from real projects) never goes in this repository; only generic examples do.
