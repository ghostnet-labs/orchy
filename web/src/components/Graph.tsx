import { For, Show, createMemo } from "solid-js";
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import { agents, talks } from "../lib/derive";
import { hueOf } from "../lib/look";

const W = 300, H = 96;

// Who has been talking to whom in the last hour: a line for each pair, thicker
// the more they said. Worth its room only once there are four agents, and
// something was said.
export default function Graph() {
  const spots = createMemo(() => {
    const all = agents().filter((m) => m.role !== Role.SUBAGENT);
    const top = all.filter((m) => m.role === Role.DIRECTOR), rest = all.filter((m) => m.role !== Role.DIRECTOR);
    const at: Record<string, { x: number; y: number }> = { you: { x: 26, y: 24 } };
    top.forEach((m, i) => (at[m.id] = { x: W / 2 + i * 60, y: 24 }));
    rest.forEach((m, i) => (at[m.id] = { x: ((i + 0.5) * W) / rest.length, y: 70 }));
    return at;
  });
  const lines = createMemo(() => talks(3_600_000).filter((t) => spots()[t.a] && spots()[t.b]).map((t) => ({ a: spots()[t.a], b: spots()[t.b], count: t.count })));
  const busy = (s: MemberState) => s === MemberState.WORKING || s === MemberState.THINKING;
  return (
    <Show when={Object.keys(spots()).length > 4 && lines().length}>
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
