import { For, Show, createMemo } from "solid-js";
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import { agents, now } from "../lib/derive";
import { hueOf } from "../lib/look";
import { room } from "../lib/state";

const W = 300, H = 96;

// Who has been talking to whom in the last hour: a line for each pair, thicker
// the more they said. Worth its room only once there are four agents.
export default function Graph() {
  const spots = createMemo(() => {
    const all = agents().filter((m) => m.role !== Role.SUBAGENT);
    const top = all.filter((m) => m.role === Role.DIRECTOR), rest = all.filter((m) => m.role !== Role.DIRECTOR);
    const at: Record<string, { x: number; y: number }> = { you: { x: 26, y: 24 } };
    top.forEach((m, i) => (at[m.id] = { x: W / 2 + i * 60, y: 24 }));
    rest.forEach((m, i) => (at[m.id] = { x: ((i + 0.5) * W) / rest.length, y: 70 }));
    return at;
  });
  const lines = createMemo(() => {
    const n: Record<string, number> = {}, ids = Object.keys(spots()), since = Math.floor(now() / 60_000) * 60_000 - 3_600_000;
    const add = (a: string, b: string) => { if (a !== b && ids.includes(a) && ids.includes(b)) { const k = [a, b].sort().join(" "); n[k] = (n[k] ?? 0) + 1; } };
    const director = agents().find((m) => m.role === Role.DIRECTOR)?.id ?? "";
    for (const r of room.rows) {
      if (r.at < since) continue;
      if (r.to) { add(r.actor, r.to); continue; }
      const named = agents().filter((m) => new RegExp(`@${m.name}\\b`, "i").test(r.text));
      for (const m of named) add(r.actor, m.id);
      if (!named.length && r.actor === "you" && ["CHAT", "ASK", "QUEUE", "STEER"].includes(r.kind)) add("you", director);
      if (!named.length && r.actor === director && r.kind === "CHAT") add("you", director);
    }
    return Object.entries(n).map(([k, count]) => { const [a, b] = k.split(" "); return { a: spots()[a], b: spots()[b], count }; });
  });
  const busy = (s: MemberState) => s === MemberState.WORKING || s === MemberState.THINKING;
  return (
    <Show when={Object.keys(spots()).length > 4}>
      <svg class="graph" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Who has been talking to whom in the last hour">
        <For each={lines()}>{(l) => <line x1={l.a.x} y1={l.a.y} x2={l.b.x} y2={l.b.y} stroke="var(--fg-3)" stroke-opacity=".7" stroke-width={Math.min(5, 0.8 + l.count * 0.6)}><title>{l.count} in the last hour</title></line>}</For>
        <g><circle cx={spots().you.x} cy={spots().you.y} r="10" fill="var(--fg)" /><text x={spots().you.x} y={spots().you.y + 3.5}>Y</text></g>
        <For each={agents().filter((m) => spots()[m.id])}>{(m) => (
          <g opacity={busy(m.state) || m.state === MemberState.WAITING_ON_YOU ? 1 : 0.6}>
            <circle cx={spots()[m.id].x} cy={spots()[m.id].y} r="10" fill={hueOf(m)} />
            <text x={spots()[m.id].x} y={spots()[m.id].y + 3.5}>{m.name[0]}</text>
            <title>{m.name}</title>
          </g>
        )}</For>
      </svg>
    </Show>
  );
}
