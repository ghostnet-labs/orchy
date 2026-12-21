import { For, Show, createEffect, createMemo, createSignal, on, onCleanup, onMount } from "solid-js";
import { MemberState, Role, RunResult, TaskState } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { agents, capToday, costOf, followed, goalEta, goalOver, goalSpent, goalTasks, leadOf, leads, now, progressOf, runOf, runsToday, spentToday, talks, tokensOf, tokensPerMin, waiting } from "../lib/derive";
import { clock, dur, hueOf, money, plural, roleName, shortModel, stateName, tokens } from "../lib/look";
import { looking, room, type Member } from "../lib/state";
import { setOpen } from "./Detail";
import { NeedsYou } from "./Right";
import { Composer, focusComposer } from "./Stream";
import { stateColour } from "./Work";

const W = 1200, H = 800, HOUR = 3_600_000;
type Lens = "flow" | "cost" | "load" | "health";
const lenses: Record<Lens, string> = { flow: "Lines: who talked in the last hour, and how often. Rings: how far along each task is.", cost: "Size: spent today. Rings: how much of a daily budget is gone.", load: "Size and rings: how much of the last hour each one worked.", health: "Green: all is well. Amber: behind. Red: stuck or failed." };
const [lens, setLens] = createSignal<Lens>("flow");
const [picked, setPicked] = createSignal("");
type Spot = { x: number; y: number };
type Reading = { size: number; ring: number; colour: string; text: string; bad?: boolean };

// Constellation: the crew as a live graph. Lines glow while two are talking;
// a lens changes what an agent's size and ring stand for.
export default function Constellation() {
  const spots = createMemo(() => {
    const at: Record<string, Spot> = { you: { x: W / 2, y: 150 } };
    const top = leads().filter((m) => m.role === Role.DIRECTOR), rest = leads().filter((m) => m.role !== Role.DIRECTOR);
    top.forEach((m, i) => (at[m.id] = { x: W / 2 + (i - (top.length - 1) / 2) * 190, y: 340 }));
    rest.forEach((m, i) => {
      const turn = rest.length < 2 ? 90 : 158 - (i * 136) / (rest.length - 1); // left to right, below the Director
      at[m.id] = { x: W / 2 + Math.cos((turn * Math.PI) / 180) * 340, y: 370 + Math.sin((turn * Math.PI) / 180) * 220 };
    });
    for (const l of leads()) {
      const hs = agents().filter((m) => m.parent === l.id), from = at[l.id];
      hs.forEach((h, i) => (at[h.id] = { x: from.x + (i - (hs.length - 1) / 2) * 104, y: from.y + 165 }));
    }
    return at;
  });
  const director = () => leads().find((m) => m.role === Role.DIRECTOR)?.id;
  const bonds = createMemo(() => [
    ...(director() ? [["you", director()!]] : []), ...leads().filter((m) => m.id !== director()).map((m) => [director() ?? "you", m.id]), ...agents().filter((m) => m.parent).map((m) => [m.parent, m.id]),
  ].map(([a, b]) => ({ a: spots()[a], b: spots()[b] })).filter((l) => l.a && l.b));
  const lines = createMemo(() => talks(HOUR).filter((t) => spots()[t.a] && spots()[t.b]));

  const most = createMemo(() => Math.max(0.01, ...leads().map((m) => costOf(runsToday(m.id)))));
  const read = (m: Member): Reading => {
    const mine = runsToday(m.id).filter((r) => r.member === m.id || !m.parent), hue = hueOf(m);
    if (lens() === "cost") {
      const usd = costOf(m.parent ? mine.filter((r) => r.member === m.id) : mine);
      return { size: 0.75 + 0.6 * Math.min(1, usd / most()), ring: m.budget ? usd / m.budget : 0, colour: m.budget && usd > m.budget * 0.85 ? "var(--amber)" : hue, text: `${money(usd)}${m.budget && !m.parent ? ` of ${money(m.budget)}` : ""}` };
    }
    if (lens() === "load") {
      const from = now() - HOUR, busy = Math.min(1, mine.filter((r) => r.member === m.id).reduce((n, r) => n + Math.max(0, (r.end || now()) - Math.max(from, r.start)), 0) / HOUR);
      return { size: 0.75 + 0.6 * busy, ring: busy, colour: busy > 0.85 ? "var(--amber)" : hue, text: `${Math.round(busy * 100)}% of the hour` };
    }
    if (lens() === "health") {
      const failed = mine.filter((r) => r.member === m.id && r.end && r.result === RunResult.FAILED).length;
      const owned = goalTasks().filter((t) => t.owner === m.id), stuck = owned.filter((t) => t.state === TaskState.BLOCKED).length, late = owned.filter((t) => t.behindMin > 0 && t.state !== TaskState.DONE).length;
      const bad = [failed && `${failed} failed`, stuck && `${stuck} stuck`, late && `${late} behind`].filter(Boolean).join(" · ");
      return { size: 1, ring: 1, colour: stuck || failed ? "var(--red)" : late ? "var(--amber)" : "var(--green)", text: bad || "all well", bad: !!bad };
    }
    const { p, over } = progressOf(m.id);
    return { size: 1, ring: p, colour: over ? "var(--amber)" : hue, text: stateName[m.state] };
  };

  // Moving around: drag to pan, scroll or the buttons to zoom.
  let svg!: SVGSVGElement;
  const [at, setAt] = createSignal({ x: 0, y: 0, k: 1 });
  const zoom = (by: number, px = W / 2, py = H / 2) => setAt(({ x, y, k }) => { const to = Math.max(0.5, Math.min(2.5, k * by)); return { k: to, x: px - ((px - x) * to) / k, y: py - ((py - y) * to) / k }; });
  const local = (e: { clientX: number; clientY: number }) => { const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(svg.getScreenCTM()!.inverse()); return [p.x, p.y] as const; };
  onMount(() => {
    const wheel = (e: WheelEvent) => { e.preventDefault(); zoom(Math.exp(-e.deltaY / 400), ...local(e)); };
    svg.addEventListener("wheel", wheel, { passive: false });
    onCleanup(() => svg.removeEventListener("wheel", wheel));
  });
  const drag = (e: PointerEvent) => {
    if ((e.target as Element).closest(".node")) return;
    const [sx, sy] = local(e), was = at();
    svg.setPointerCapture(e.pointerId);
    const move = (m: PointerEvent) => { const [x, y] = local(m); setAt({ ...was, x: was.x + x - sx, y: was.y + y - sy }); };
    const up = () => { svg.removeEventListener("pointermove", move); svg.removeEventListener("pointerup", up); svg.removeEventListener("pointercancel", up); };
    svg.addEventListener("pointermove", move); svg.addEventListener("pointerup", up); svg.addEventListener("pointercancel", up);
  };
  createEffect(on(() => room.id, () => setPicked(""), { defer: true }));

  const chosen = () => room.members[picked()] ?? room.members[followed()?.member ?? ""] ?? leads()[0];
  const done = () => goalTasks().filter((t) => t.state === TaskState.DONE).length;
  return (
    <main class="constellation">
      <svg ref={svg} class="sky" viewBox={`${(W - H) / 2} 0 ${H} ${H}`} onPointerDown={drag} role="group" aria-label="The crew as a graph">
        <g transform={`translate(${at().x} ${at().y}) scale(${at().k})`}>
          <For each={bonds()}>{(l) => <line x1={l.a.x} y1={l.a.y} x2={l.b.x} y2={l.b.y} class="bond" />}</For>
          <For each={lines()}>{(t) => {
            const a = () => spots()[t.a], b = () => spots()[t.b], fresh = () => now() - t.last < 180_000, mid = () => ({ x: (a().x + b().x) / 2, y: (a().y + b().y) / 2 });
            return (
              <g class="talk" classList={{ fresh: fresh(), faded: lens() !== "flow" }}>
                <line x1={a().x} y1={a().y} x2={b().x} y2={b().y} stroke-width={Math.min(6, 1 + t.count * 0.5)} />
                <Show when={lens() === "flow"}><text class="m" x={mid().x} y={mid().y - 5}>{t.count}</text></Show>
                <title>{t.count} in the last hour, last at {clock(t.last)}</title>
              </g>
            );
          }}</For>
          <g class="node you" transform={`translate(${spots().you.x} ${spots().you.y})`}><circle r="28" /><text class="letter" y="7" font-size="20">Y</text><text class="name" y="48">You</text><text class="m meta" y="65" classList={{ calls: waiting().length > 0 }}>{waiting().length ? `${waiting().length} waiting on you` : "nothing waiting"}</text></g>
          <For each={agents().filter((m) => spots()[m.id])}>{(m) => {
            const r = createMemo(() => read(m)), base = m.parent ? 25 : m.role === Role.DIRECTOR ? 46 : 39, rad = () => base * r().size, round = () => 2 * Math.PI * (rad() + 5);
            const task = () => room.tasks[runOf(m.id)?.task ?? ""];
            const busy = () => m.state === MemberState.WORKING || m.state === MemberState.THINKING;
            return (
              <g class="node" classList={{ picked: chosen()?.id === m.id, busy: busy(), helper: !!m.parent }} transform={`translate(${spots()[m.id].x} ${spots()[m.id].y})`} role="button" tabindex="0" aria-label={`${m.name}, ${r().text}`} aria-pressed={chosen()?.id === m.id}
                onClick={() => setPicked(m.id)} onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); setPicked(m.id); } }}>
                <circle class="halo" r={rad() + 14} fill={hueOf(m)} />
                <circle class="body" r={rad()} />
                <circle class="track2" r={rad() + 5} />
                <circle class="ring" r={rad() + 5} stroke={r().colour} stroke-dasharray={`${Math.min(1, r().ring) * round()} ${round()}`} transform="rotate(-90)" />
                <text class="letter" y={rad() * 0.28} font-size={String(rad() * 0.8)} style={{ fill: hueOf(m) }}>{m.name[0]}</text>
                <text class="name" y={rad() + 27}>{m.name}</text>
                <text class="m meta" y={rad() + 44} style={{ fill: r().bad ? r().colour : undefined }}>{r().text}</text>
                <Show when={task()}><text class="m tag" y={rad() + 61} style={{ fill: hueOf(m) }}>{task()!.id}</text></Show>
              </g>
            );
          }}</For>
        </g>
      </svg>

      <div class="huds left">
        <section class="hud"><span class="lbl">{room.goal ? (goalOver() ? "Last goal" : "Goal") : "No goal"}</span>
          <Show when={room.goal}>
            <h2>{room.goal!.title}</h2>
            <p class="m">{done()} of {plural(goalTasks().length, "task")}{goalEta() ? ` · ${goalEta() > now() ? "ready" : "was due"} ${clock(goalEta())}` : ""} · {money(goalSpent())}{room.goal!.budget ? ` of ${money(room.goal!.budget)}` : ""}</p>
            <div class="segs2"><For each={goalTasks()}>{(t) => <button title={`${t.id} ${t.title}`} aria-label={`${t.id} ${t.title}`} style={{ background: t.behindMin > 0 && t.state !== TaskState.DONE ? "var(--amber)" : stateColour[t.state] }} onClick={() => setOpen({ task: t.id })} />}</For></div>
          </Show>
        </section>
        <Show when={waiting().length}><NeedsYou /></Show>
      </div>

      <div class="hud lensbar"><span class="lbl">Lens</span>
        <div class="m" role="radiogroup" aria-label="Lens"><For each={Object.entries(lenses)}>{([k, what]) => <button role="radio" aria-checked={lens() === k} title={what} onClick={() => setLens(k as Lens)}>{k}</button>}</For></div>
        <span class="m zoomers"><button aria-label="Zoom out" onClick={() => zoom(0.8)}>−</button><button aria-label="Fit it all" onClick={() => setAt({ x: 0, y: 0, k: 1 })}>fit</button><button aria-label="Zoom in" onClick={() => zoom(1.25)}>+</button></span>
        <p>{lenses[lens()]}</p>
      </div>

      <div class="huds right2">
        <section class="hud"><span class="lbl">Spend today</span>
          <div class="m bigfig">{money(spentToday())}<span> of {money(capToday() / 1e6)}</span></div>
          <span class="bar"><span style={{ width: `${capToday() ? Math.min(100, (100e6 * spentToday()) / capToday()) : 0}%`, background: "var(--lime)" }} /></span>
          <p class="m">{tokens(Math.round(tokensPerMin()))} tokens a minute</p>
        </section>
        <Show when={chosen()}>{(m) => {
          const runs = () => runsToday(leadOf(m().id)).filter((r) => r.member === m().id || !m().parent), st = () => room.status[m().id], run = () => runOf(m().id) ?? runs().at(-1);
          const paused = () => m().state === MemberState.PAUSED;
          const [wrong, setWrong] = createSignal("");
          const pause = async () => { const r = await command(paused() ? { case: "resumeMember", value: { memberId: m().id } } : { case: "pauseMember", value: { memberId: m().id, reason: "" } }); setWrong(r.ok ? "" : r.message); };
          return (
            <section class="hud agent" style={{ "--hue": hueOf(m()) }}>
              <span class="lbl">{roleName[m().role]} · {shortModel(m().model)}</span>
              <h2>{m().name}</h2>
              <p class="m">{runOf(m().id) ? `${room.tasks[run()!.task] ? `${run()!.task} · ` : ""}${dur(now() - run()!.start)}` : stateName[m().state]}</p>
              <dl class="tallies"><div><dt class="lbl">Runs</dt><dd class="m">{runs().length}</dd></div><div><dt class="lbl">Tokens</dt><dd class="m">{tokens(tokensOf(runs()))}</dd></div><div><dt class="lbl">Cost</dt><dd class="m">{money(costOf(runs()))}</dd></div></dl>
              <Show when={st()}><p>{clock(st()!.at)}: {st()!.doing || st()!.done}</p></Show>
              <div class="acts"><button class="chip" disabled={!run()} onClick={() => setOpen({ run: run()!.id })}>Inspect</button><button class="chip" onClick={() => focusComposer(`@${m().name.toLowerCase()} `, 0)}>Message</button>
                <Show when={!m().parent}><button class="chip" disabled={looking() > 0} onClick={pause}>{paused() ? "Resume" : "Pause"}</button></Show></div>
              <Show when={wrong()}><p class="fielderr" role="alert">{wrong()}</p></Show>
            </section>
          );
        }}</Show>
      </div>
      <div class="hud say"><Composer /></div>
    </main>
  );
}
