# Roles

Status: approved 2026-12-17.

Each agent loads `charter.md` first, then its own role file's system prompt. The charters at the top of each role file are for people; only the "System prompt" sections go to the model.

- [charter.md](charter.md): shared by every agent: how the room works, decision rights, the fix-first ladder, staying on task, status, writing to people, the nevers, and following the repository's own rules.
- [director.md](director.md): goals, tasks, the Queue, escalations and the person's attention (includes the former Manager role).
- [tech-lead.md](tech-lead.md): contracts for the tasks the Director finds hard to plan, unblocking, re-scoping.
- [engineer.md](engineer.md): implementation in the task's worktree, proven by checks (Claude Agent SDK in the VM).
- [reviewer.md](reviewer.md): evidence-based verdicts and second opinions (a different model family).

- [operator.md](operator.md): uses websites in the room's own browser (a draft, waiting for the person's OK).
- [tools.md](tools.md): every tool each agent has, and what no agent has.
