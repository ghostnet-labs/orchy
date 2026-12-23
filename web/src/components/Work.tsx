import { For, Show, createMemo, createSignal } from "solid-js";
import { TaskState } from "../gen/orchy/v1/common_pb";
import { GoalState } from "../gen/orchy/v1/events_pb";
import { hueOf, money } from "../lib/look";
import { nameOf, room, type Goal, type Task } from "../lib/state";
import { command } from "../lib/conn";
import { setOpen } from "./Detail";
import { small } from "../lib/view";

export const stateColour: Record<number, string> = {
  [TaskState.DONE]: "var(--green)", [TaskState.REVIEW]: "var(--violet)", [TaskState.DOING]: "var(--amber)",
  [TaskState.BLOCKED]: "var(--red)", [TaskState.TODO]: "var(--faint)", [TaskState.DROPPED]: "var(--faint)",
};
const word: Record<number, string> = { [TaskState.TODO]: "todo", [TaskState.DOING]: "doing", [TaskState.REVIEW]: "review", [TaskState.BLOCKED]: "blocked", [TaskState.DONE]: "done", [TaskState.DROPPED]: "dropped" };
const tasksOf = (goal: string) => room.taskOrder.map((id) => room.tasks[id]).filter((t) => t.goal === goal && t.state !== TaskState.DROPPED);
const costOf = (id: string) => room.runOrder.reduce((n, r) => (room.runs[r].task === id ? n + room.runs[r].cost : n), 0);

// Two tasks that change the same file can't be worked on at once.
const clean = (p: string) => p.replace(/^\.\//, "").replace(/\/$/, "");
const under = (a: string, b: string) => a === b || a.startsWith(b + "/");
const shared = (a: Task, b: Task) => a.files.map(clean).filter((x) => b.files.map(clean).some((y) => under(x, y) || under(y, x)));

/** Whether any task has to do with another: with none there is nothing to draw. */
const tied = (goal: string) => { const all = tasksOf(goal); return all.some((t, i) => t.deps.some((d) => all.some((o) => o.id === d)) || all.slice(i + 1).some((o) => shared(t, o).length)); };

const W = 220, H = 68, GX = 62, GY = 18;

// One goal's tasks: what waits for what, left to right, and which touch the
// same files.
function Graph(p: { goal: string }) {
  const [on, setOn] = createSignal("");
  const laid = createMemo(() => {
    const all = tasksOf(p.goal), depth: Record<string, number> = {};
    const deep = (t: Task, seen: string[] = []): number => depth[t.id] ??= Math.max(0, ...t.deps.map((d) => room.tasks[d]).filter((d) => d && d.goal === p.goal && !seen.includes(d.id)).map((d) => deep(d, [...seen, t.id]) + 1));
    all.forEach((t) => deep(t));
    const row: Record<number, number> = {};
    const at = Object.fromEntries(all.map((t) => { const c = depth[t.id]; row[c] = (row[c] ?? -1) + 1; return [t.id, { x: c * (W + GX), y: row[c] * (H + GY) }]; }));
    const deps = all.flatMap((t) => t.deps.filter((d) => at[d]).map((d) => ({ a: at[d], b: at[t.id], ids: [d, t.id] })));
    const clash = all.flatMap((t, i) => all.slice(i + 1).map((o) => ({ t, o, files: shared(t, o) }))).filter((x) => x.files.length && !x.t.deps.includes(x.o.id) && !x.o.deps.includes(x.t.id));
    return { all, at, deps, clash, w: Math.max(...Object.values(at).map((x) => x.x + W), W), h: Math.max(...Object.values(at).map((x) => x.y + H), H) };
  });
  const mid = (x: { x: number; y: number }) => ({ x: x.x + W / 2, y: x.y + H / 2 });
  return (
    <div class="graphbox">
      <svg width={laid().w + 4} height={laid().h + 4} role="img" aria-label="The goal's tasks and what each waits for">
        <defs><marker id="tip" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0L8 4L0 8z" fill="var(--fg-3)" /></marker></defs>
        <g transform="translate(2 2)">
          <For each={laid().clash}>{(c) => <line x1={mid(laid().at[c.t.id]).x} y1={mid(laid().at[c.t.id]).y} x2={mid(laid().at[c.o.id]).x} y2={mid(laid().at[c.o.id]).y} stroke="var(--amber)" stroke-dasharray="3 4" opacity=".75"><title>Both change {c.files.join(", ")}</title></line>}</For>
          <For each={laid().deps}>{(d) => <path d={`M${d.a.x + W} ${d.a.y + H / 2}C${d.a.x + W + GX / 2} ${d.a.y + H / 2} ${d.b.x - GX / 2} ${d.b.y + H / 2} ${d.b.x - 2} ${d.b.y + H / 2}`} fill="none" stroke="var(--fg-3)" stroke-width={d.ids.includes(on()) ? 2 : 1.2} opacity={on() && !d.ids.includes(on()) ? 0.3 : 0.9} marker-end="url(#tip)" />}</For>
          <For each={laid().all}>{(t) => (
            <foreignObject x={laid().at[t.id].x} y={laid().at[t.id].y} width={W} height={H}>
              <button class="node" style={{ "border-left-color": stateColour[t.state] }} onMouseEnter={() => setOn(t.id)} onMouseLeave={() => setOn("")} onFocus={() => setOn(t.id)} onClick={() => setOpen({ task: t.id })}>
                <span class="m">{t.id} · {word[t.state]}{t.behindMin > 0 ? ` · +${t.behindMin}m` : ""}<i style={{ color: hueOf(room.members[t.owner]) }}>{nameOf(room, t.owner)}</i></span>
                <span class="title">{t.title}</span>
              </button>
            </foreignObject>
          )}</For>
        </g>
      </svg>
      <Show when={laid().clash.length}><p class="hintline"><span style={{ color: "var(--amber)" }}>┄┄</span> change the same files, so they wait for each other</p></Show>
    </div>
  );
}

// The graph and the table as one list, for a phone: each task under what it waits for.
function Chain(p: { goal: string }) {
  const all = createMemo(() => {
    const left = tasksOf(p.goal), out: Task[] = [];
    // Those whose own waits are over come first; a loop would leave some, so they go last as they are.
    for (let next; (next = left.findIndex((t) => !t.deps.some((d) => left.some((o) => o.id === d)))) >= 0;) out.push(...left.splice(next, 1));
    return [...out, ...left];
  });
  const clash = (t: Task) => all().filter((o) => o.id !== t.id && !o.deps.includes(t.id) && !t.deps.includes(o.id) && shared(t, o).length);
  return (
    <ol class="chain"><For each={all()}>{(t, i) => (
      <li classList={{ waits: t.deps.includes(all()[i() - 1]?.id ?? "") }}>
        <section class="pnl" style={{ "border-left-color": stateColour[t.state] }}>
          <button class="opens" onClick={() => setOpen({ task: t.id })}><span class="m">{t.id}</span> {t.title}</button>
          <span class="note"><span style={{ color: stateColour[t.state] === "var(--faint)" ? undefined : stateColour[t.state] }}>{word[t.state]}{t.behindMin > 0 ? `, ${t.behindMin} min behind` : ""}</span> · {nameOf(room, t.owner)} · {money(costOf(t.id))}
            <Show when={t.pr}>{(pr) => <> · <a class={`m prchip ${pr().state}`} href={pr().url} target="_blank" rel="noreferrer">#{pr().url.split("/").pop()} {pr().state}</a></>}</Show></span>
          <Show when={t.deps.length}><span class="note">Waits for {t.deps.join(", ")}</span></Show>
          <Show when={clash(t).length}><span class="note" style={{ color: "var(--amber)" }}>Changes the same files as {clash(t).map((o) => o.id).join(", ")}</span></Show>
          <Show when={t.files.length}><span class="m files">{t.files.join(", ")}</span></Show>
        </section>
      </li>
    )}</For></ol>
  );
}

/** Saying yes to a goal's pull request before there is one. */
function Ahead(p: { goal: Goal }) {
  const [wrong, setWrong] = createSignal("");
  const flip = async () => { const got = await command({ case: "approveAhead", value: { goalId: p.goal.id, off: p.goal.ahead } }); setWrong(got.ok ? "" : got.message); };
  return (
    <section class="pnl ahead" aria-label="Pull request">
      <button class="switch" role="switch" aria-checked={p.goal.ahead} aria-label="Open this goal's pull request without asking" onClick={flip}><span /></button>
      <div><b>Open this goal's pull request without asking</b>
        <span class="note">{p.goal.ahead ? "It opens once a Reviewer passes the work, if every check they ran is clean. If not, you get a card. Merging is still yours to do." : "You get a card before anything goes to GitHub."}</span>
        <Show when={wrong()}><span class="fielderr" role="alert">{wrong()}</span></Show></div>
    </section>
  );
}

// Work: every goal as a graph, and each task's branch, pull request and cost.
export default function Work() {
  const goals = () => Object.values(room.goals).reverse();
  const [picked, setPicked] = createSignal("");
  const goal = () => room.goals[picked()] ?? room.goal ?? goals()[0];
  return (
    <main class="page">
      <header class="page-head"><div><h1>Work</h1><p>Each goal's tasks: what waits for what, and where the changes are.</p></div>
        <Show when={goals().length > 1}>
          <label class="pick">Goal <select value={goal()?.id} onChange={(e) => setPicked(e.currentTarget.value)}><For each={goals()}>{(g) => <option value={g.id} selected={g.id === goal()?.id}>{g.title}</option>}</For></select></label>
        </Show>
      </header>
      <Show when={goal()} fallback={<p class="dim">No goal yet. Ask Morgan for something.</p>}>
        <Show when={room.repo && goal()!.state !== GoalState.DROPPED}><Ahead goal={goal()!} /></Show>
        <Show when={!small()} fallback={<Chain goal={goal()!.id} />}>
        <Show when={tied(goal()!.id)}><section class="pnl" style={{ padding: "16px" }} aria-label="Task graph"><Graph goal={goal()!.id} /></section></Show>
        <section class="pnl worktable" aria-label="Tasks">
          <table>
            <thead><tr><th>Task</th><th>State</th><th>Owner</th><th>Pull request</th><th>Files</th><th class="r">Cost</th></tr></thead>
            <tbody><For each={tasksOf(goal()!.id)}>{(t) => (
              <tr onClick={() => setOpen({ task: t.id })}>
                <td><button class="opens"><span class="m">{t.id}</span> {t.title}</button></td>
                <td class="m" style={{ color: stateColour[t.state] }}>{word[t.state]}</td>
                <td style={{ color: hueOf(room.members[t.owner]) }}>{nameOf(room, t.owner)}</td>
                <td><Show when={t.pr} fallback={<span class="dim">none</span>}>{(pr) => <a class={`m prchip ${pr().state}`} href={pr().url} target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()}>#{pr().url.split("/").pop()} {pr().state}</a>}</Show></td>
                <td class="m files">{t.files.join(", ")}</td>
                <td class="m r">{money(costOf(t.id))}</td>
              </tr>
            )}</For></tbody>
          </table>
        </section>
        </Show>
      </Show>
    </main>
  );
}
