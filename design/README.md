# Orchy UI mockups

`how-orchy-works.html` is the visual guide for new users: one goal step by step, the crew, where each part runs, limits, cost and devices. It is plain HTML and opens in any browser. Keep it in step with the README when defaults or the crew change.

Design-canvas sources for the orchy UI, kept for reference. They were drawn in a claude.ai artifact and need its runtime to render, so a browser shows them only in part.

- `MCStageLive.dc.html`: **the chosen design**, Mission control D (Stage with a live run panel).
- `MCStage`, `MCCockpit`, `MCFocus`: Mission control variants A, B and C.
- `Main.dc.html`: the first Mission control, with live themes (Graphite, Paper, Phosphor, Blueprint, Swiss) and the Customize panel.
- `Constellation`, `Score`, `Briefing`, `Desks`: the other four concepts.
- `TUIStage.dc.html`: **the chosen TUI**, matching D.
- `Fleet.dc.html`, `TUIFleet.dc.html`: the fleet view across rooms and the room switcher, web and TUI.
- `TUI.dc.html`: the first TUI mockup.

See `../PLAN.md`, section UI, for what each one is and why D was picked.

The chosen four (`MCStageLive`, `TUIStage`, `Fleet`, `TUIFleet`) show the current crew: Morgan, Quinn, Kai and Rowan, with subagents Kai·1 and Kai·2 on Opus. The reference mockups are left as drawn, so they still show role names, the Manager that merged into the Director, and Sonnet subagents, which orchy no longer allows.
