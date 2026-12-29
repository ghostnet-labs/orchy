import { For, Show, createEffect, createMemo, createSignal, on } from "solid-js";
import { MemberState, OutputStream, Role } from "../gen/orchy/v1/common_pb";
import { contextOf, crewWork, goalClosed, goalSpent, leads, now, onStep, picked, progressOf, runOf, setPicked } from "../lib/derive";
import { ago, clock, dur, effortName, hueOf, kilo, modelName, money, plural, roleName, stateName, tokens, took } from "../lib/look";
import { nameOf, room, type Member, type Row } from "../lib/state";
import { openCrew } from "../lib/view";
import { setOpen } from "./Detail";
import { RunBody, icon, lineColour } from "./Right";

const [whole, setWhole] = createSignal(""); // the agent whose run is shown in full; a run picked elsewhere comes first
const Notches = (p: { n: number; full: number; c?: string }) => <span class="notches" aria-hidden="true" style={{ "--n": p.n, "--full": `${Math.min(1, p.full) * 100}%`, "--fill": p.c }} />;

// The crew, in the order work goes through it. Each agent has a box in its
// colour, with its run live inside and its helpers' boxes under it; the rail
// into a box moves while there is work in it.
export function CrewCard() {
  createEffect(on(() => room.id, () => setWhole(""), { defer: true }));
  // A finished helper is ticked off until the goal is over.
  const helpers = (id: string) => room.order.map((x) => room.members[x]).filter((m) => m?.parent === id && (!m.left || (!goalClosed() && crewWork()[m.id]?.turns) || room.runs[picked()]?.member === m.id))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
  const busy = (m: Member) => [m, ...helpers(m.id)].some((x) => runOf(x.id));
  return (
    <section class="pnl crewcard" aria-label="Crew">
      <div class="pnl-head"><span class="lbl">Crew</span><Show when={room.goal}>{(g) => <span class="m sum">{money(goalSpent())}{g().budget ? ` · ${Math.round((100 * goalSpent()) / g().budget)}% of the ${goalClosed() ? "last " : ""}goal` : ""}</span>}</Show></div>
      <For each={leads()} fallback={<p class="hintline">Nobody is in this room yet.</p>}>{(m, i) => (
        <>
          <Show when={i()}><div class="rail" classList={{ on: busy(m) }} style={{ "--c": hueOf(m) }} aria-hidden="true"><i /><i /></div></Show>
          <Agent m={m} />
          <Show when={helpers(m.id).length}><div class="under" style={{ "--c": hueOf(m) }}><For each={helpers(m.id)}>{(h) => <Agent m={h} />}</For></div></Show>
        </>
      )}</For>
      <Consults />
    </section>
  );
}

function Agent(p: { m: Member }) {
  let box!: HTMLDivElement;
  const id = p.m.id;
  const run = () => runOf(id), work = () => crewWork()[id];
  const mine = () => room.runs[picked()]?.member === id;
  const shown = () => (mine() ? room.runs[picked()] : run() ?? work()?.last);
  const open = () => (room.runs[picked()] ? mine() : whole() === id);
  const toggle = () => { const was = open(); setPicked(""); setWhole(was ? "" : id); };
  // A run picked on a timeline or in its details shows here.
  createEffect(on(mine, (on) => { if (on) requestAnimationFrame(() => box.scrollIntoView({ block: "nearest" })); }));
  const waits = () => p.m.state === MemberState.WAITING_ON_YOU;
  const task = () => room.tasks[(run() ?? (p.m.left ? work()?.last : undefined))?.task ?? ""];
  const state = () =>
    waits() ? { t: "◆ needs you", c: "var(--lime)" }
    : p.m.left ? { t: work()?.ms ? `✓ ${dur(work()!.ms)}` : "✓ done", c: "var(--c)" }
    : run() ? { t: `● ${dur(now() - run()!.start)}`, c: "var(--c)" }
    : [MemberState.WORKING, MemberState.THINKING].includes(p.m.state) ? { t: `● ${stateName[p.m.state]}`, c: "var(--c)" } // between two runs
    : { t: `○ ${stateName[p.m.state]}`, c: "var(--muted)" };
  const context = () => contextOf(id);
  const eta = () => room.status[id]?.eta ?? 0;
  const used = () => run() ?? p.m; // the model and effort it is on, or would be
  return (
    <div class="agent" ref={box} classList={{ on: !!run(), waits: waits(), open: open() }} style={{ "--c": hueOf(p.m) }}>
      <div class="agent-top">
        <Show when={p.m.role !== Role.SUBAGENT} fallback={<span class="agent-name">{p.m.name}</span>}>
          <button class="agent-name opens" title={`${p.m.name}'s settings: model, effort, budget`} onClick={() => openCrew(id)}>{p.m.name} <span>· {roleName[p.m.role]}</span></button>
        </Show>
        <Show when={work()?.usd}><span class="agent-cost m" title="Spent on this goal">{money(work()!.usd)}</span></Show>
        <button class="agent-state m" disabled={!shown()} aria-expanded={open()} title={open() ? "Show less" : run() ? "Show all of its run" : "Show its last run"} style={{ color: state().c }} onClick={toggle}>{state().t}</button>
      </div>
      <div class="agent-facts m">
        <b>{modelName(used().model)}</b>
        <span title={`Effort ${effortName[used().effort]}`}><Notches n={5} full={used().effort / 5} c="var(--c)" />{effortName[used().effort]}</span>
        <Show when={!p.m.left && context()}>{(c) => (
          <span title={`${kilo(c().used)} of ${kilo(c().limit)} tokens. ${kilo(Math.max(0, c().limit - c().used))} left before it sums up what it knows and carries on${p.m.role === Role.ENGINEER ? "" : ". It starts every turn afresh"}`}>
            context <Notches n={6} full={c().used / c().limit} c={c().used / c().limit > 0.8 ? "var(--amber)" : "var(--c)"} />{Math.round((100 * c().used) / c().limit)}%
          </span>
        )}</Show>
        <Show when={run()?.steps.length || work()?.turns}><span>{run()?.steps.length ? plural(run()!.steps.length, "step") : plural(work()!.turns, "turn")}</span></Show>
      </div>
      <Show when={task()}>{(t) => (
        <div class="agent-task">
          <button class="opens" title={t().title} onClick={() => setOpen({ task: t().id })}><span class="m">{t().id}</span> {t().title}</button>
          <Show when={run()}><span class="m" classList={{ late: t().behindMin > 0 }}>{t().behindMin ? `+${t().behindMin}m` : eta() ? `${eta() > now() ? "ready" : "was due"} ${clock(eta())}` : ""}</span></Show>
        </div>
      )}</Show>
      <Show when={run() && progressOf(id).p}><span class="bar agent-bar" aria-hidden="true"><span class="run" style={{ width: `${Math.round(progressOf(id).p * 100)}%`, "background-color": progressOf(id).over ? "var(--amber)" : "var(--c)" }} /></span></Show>
      <Show when={open() && shown()} fallback={<Show when={run()}><Peek m={p.m} onOpen={toggle} /></Show>}>{(r) => (
        <div class="agent-run">
          <div class="agent-top"><span class="m sum">{r().id === run()?.id ? "this run" : `run at ${clock(r().start)}, ${dur(r().end - r().start)}`} · {r().end || r().cost ? `${tokens(r().tokensIn + r().tokensOut)} tokens · ${money(r().cost)}` : "tokens …"}</span><button class="linkbtn" onClick={toggle}>Show less</button></div>
          <RunBody r={r()} />
        </div>
      )}</Show>
    </div>
  );
}

// The end of a run's output, always as many lines, so the boxes under it hold still.
function Peek(p: { m: Member; onOpen: () => void }) {
  const run = () => runOf(p.m.id)!, step = () => run().steps.at(-1), sign = () => (step() ? icon(step()!.tool, step()!.failed) : ["·", "var(--muted)"]);
  const lines = () => (p.m.role === Role.SUBAGENT ? 2 : 3);
  return (
    <button class="peek m" style={{ "--lines": lines() + 1 }} aria-label={`Show all of ${p.m.name}'s run`} onClick={p.onOpen}>
      <Show when={run().most} fallback={<span class="last"><span style={{ color: sign()[1] }}>{sign()[0]}</span><span>{step() ? `${step()!.tool} ${step()!.summary}` : run().out.length ? "first step" : "starting"}</span><Show when={step()?.ms}>{(ms) => <span class="dim">{took(ms())}</span>}</Show></span>}>
        <span class="last"><span>$</span><span>{run().doing.split("\n")[0]}</span><span class="dim">{dur(onStep(run()))} of {run().most / 60_000}m</span></span>
      </Show>
      <For each={run().out.slice(-lines())}>{(l) => <span style={{ color: lineColour[l.stream] }}>{l.stream === OutputStream.NARRATION ? `→ ${l.text}` : l.text || " "}</span>}</For>
    </button>
  );
}

// Second opinions on this goal: when each was asked, and the latest.
function Consults() {
  const all = createMemo(() => room.rows.filter((r): r is Row & { to: string } => r.kind === "CONSULT" && !!r.to && r.at >= (room.goal?.start ?? 0)));
  const at = (t: number) => { const from = Math.min(room.goal?.start ?? t, all()[0].at); return `${(100 * (t - from)) / Math.max(1, now() - from)}%`; };
  return (
    <Show when={all().at(-1)}>{(last) => (
      <div class="agent consults" style={{ "--c": "var(--blue)" }}>
        <div class="agent-top"><span class="agent-name">Consults <span>· {all().length}</span></span><span class="m sum">{ago(now() - last().at)}</span></div>
        <div class="asked" aria-hidden="true"><For each={all()}>{(r) => <i style={{ left: at(r.at) }} />}</For></div>
        <div class="agent-task"><span title={last().text}>{nameOf(room, last().actor)} → {nameOf(room, last().to)}: {last().text}</span></div>
      </div>
    )}</Show>
  );
}
