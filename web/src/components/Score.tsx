import { For, Show, createEffect, createMemo, createSignal, on } from "solid-js";
import { Effort, MemberState, Role, RunKind, TaskState } from "../gen/orchy/v1/common_pb";
import { command, type Action } from "../lib/conn";
import { capToday, costOf, followed, leads, now, runOf, runsToday, setPicked, spentToday, tokensPerMin, waiting } from "../lib/derive";
import { clock, dur, hueOf, money, shortModel, tokens } from "../lib/look";
import { play, playing, seek, setSpan, span, stepped, ticks, windows } from "../lib/replay";
import { looking, room, type Member, type Run, type Task } from "../lib/state";
import { canFork, setOpen } from "./Detail";
import { configOf, effortsFor } from "./CrewEditor";
import { NeedsYou } from "./Right";

const MIN = 60_000;
const over = [TaskState.REVIEW, TaskState.DONE, TaskState.DROPPED];
const free = (t?: Task): t is Task => !!t && !over.includes(t.state);
// When the work a run is doing should be over, or 0. A review has no estimate.
const due = (r: Run) => { const t = room.tasks[r.task]; return !r.end && free(t) && t.estMin ? r.start + t.estMin * MIN : 0; };
type Ask = { text: string; yes: string; run: Action };

// Score: the room as an arrangement. A track for each agent with its runs as
// clips, and under it a mixer for their effort and budgets. Dragging a clip to
// another track hands its task over, ⌥-dragging it carries on with that
// track's model, and dragging the end of its estimate gives it more time.
export default function Score() {
  let field!: HTMLDivElement, end = 0;
  const [solo, setSolo] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [ask, setAsk] = createSignal<Ask | null>(null);
  const [held, setHeld] = createSignal<{ run: Run; to: string; alt: boolean } | null>(null);
  const [until, setUntil] = createSignal<{ task: string; at: number } | null>(null);
  createEffect(on(() => room.id, () => { setSolo(""); setAsk(null); setMsg(""); }, { defer: true }));

  // Room after now for estimates to run into; it holds still while looking back.
  const bounds = createMemo(() => {
    const w = windows[span()][1], ends = Math.max(0, ...room.runOrder.slice(-20).map((id) => room.runs[id]).map((r) => due(r)).filter(Boolean));
    const ahead = Math.max(w * 0.22, Math.min(w * 0.55, ends - now() + w * 0.05)), t1 = looking() && end ? end : Math.ceil((now() + ahead) / 10_000) * 10_000;
    if (!looking()) end = t1;
    return { t0: t1 - w, t1 };
  });
  const x = (t: number) => ((t - bounds().t0) / (bounds().t1 - bounds().t0)) * 100;
  const tracks = createMemo(() => {
    const seen = new Set(room.runOrder.map((id) => room.runs[id]).filter((r) => !r.end || r.end > bounds().t0).map((r) => r.member));
    return room.order.map((id) => room.members[id]).filter((m) => m && m.role !== Role.PERSON && (!m.left || (m.parent && seen.has(m.id))));
  });
  const clips = (id: string) => room.runOrder.map((r) => room.runs[r]).filter((r) => r.member === id && (!r.end || r.end > bounds().t0) && r.start < bounds().t1);
  // The newest of any that would sit on top of each other.
  const marks = createMemo(() => room.rows.filter((r) => r.at > bounds().t0 && r.at < bounds().t1 && (r.lead || r.kind === "NEEDS YOU" || /^started the goal/.test(r.text))).slice(-8)
    .map((r) => ({ at: r.at, text: r.kind === "NEEDS YOU" ? "you" : r.lead ?? "goal", colour: r.kind === "NEEDS YOU" ? "var(--lime)" : hueOf(room.members[r.actor]), task: r.task }))
    .filter((k, i, all) => !all[i + 1] || x(all[i + 1].at) - x(k.at) > 9));
  const label = (r: Run) => (room.tasks[r.task] ? `${r.task} ${room.tasks[r.task].title}` : r.kind === RunKind.SUMMARY ? "summary" : r.steps.find((s) => !["read_file", "no_reply"].includes(s.tool))?.tool.replaceAll("_", " ") ?? "turn");
  const estimate = (r: Run) => (until()?.task === r.task ? until()!.at : due(r));

  const name = (id: string) => room.members[id]?.name ?? id;
  const send = async (a: Action, said = "") => { const r = await command(a); setMsg(r.ok ? said : r.message); return r.ok; };
  // Why a clip can't go to a track, or "".
  const refuses = (r: Run, to: Member, alt: boolean) => {
    const t = room.tasks[r.task], owner = room.members[t?.owner ?? ""];
    if (!free(t)) return "its work is over";
    if (alt) return !r.end && canFork(r) ? (to.model === r.model ? "it runs on that model already" : "") : "only a coding run under way can carry on with another model";
    return to.id === t.owner ? "it is theirs already" : to.parent || to.role !== owner?.role ? `${to.name} does another kind of work` : "";
  };
  const hand = (t: Task, to: string) => setAsk({ yes: "Hand it over", run: { case: "handOverTask", value: { taskId: t.id, memberId: to } },
    text: `Hand ${t.id} to ${name(to)}?${t.state === TaskState.DOING ? ` ${name(t.owner)} stops now; what they did is kept on the branch.` : ""}` });
  const time = (t: Task, minutes: number) => send({ case: "giveTaskTime", value: { taskId: t.id, minutes: Math.max(1, Math.round(minutes)) } });

  const grab = (r: Run) => (e: PointerEvent) => {
    if (e.button) return;
    setPicked(r.id); setMsg(""); setAsk(null);
    if (looking() || !free(room.tasks[r.task])) return;
    const el = e.currentTarget as HTMLElement, y0 = e.clientY, from = tracks().findIndex((m) => m.id === r.member);
    el.setPointerCapture(e.pointerId);
    const at = (m: PointerEvent) => { const b = field.getBoundingClientRect(); return tracks()[Math.max(0, Math.min(tracks().length - 1, Math.floor(((m.clientY - b.top) / b.height) * tracks().length)))]; };
    const move = (m: PointerEvent) => { if (held() || Math.abs(m.clientY - y0) > 8) setHeld({ run: r, to: at(m).id, alt: m.altKey }); };
    const stop = () => { el.removeEventListener("pointermove", move); el.removeEventListener("pointerup", up); el.removeEventListener("pointercancel", stop); setHeld(null); };
    const up = () => {
      const h = held(); stop();
      if (!h || h.to === tracks()[from]?.id) return;
      const to = room.members[h.to], no = refuses(r, to, h.alt);
      if (no) setMsg(`${r.task} can't go there: ${no}.`);
      else if (h.alt) setAsk({ text: `Have ${name(r.member)} carry on with ${r.task} on ${shortModel(to.model)}?`, yes: "Carry on", run: { case: "forkRun", value: { runId: r.id, fromStep: 0, model: to.model, steer: "" } } });
      else hand(room.tasks[r.task], to.id);
    };
    el.addEventListener("pointermove", move); el.addEventListener("pointerup", up); el.addEventListener("pointercancel", stop);
  };
  const stretch = (r: Run) => (e: PointerEvent) => {
    if (e.button || looking()) return;
    e.stopPropagation();
    const el = e.currentTarget as HTMLElement, t = room.tasks[r.task];
    el.setPointerCapture(e.pointerId);
    const move = (m: PointerEvent) => { const b = field.getBoundingClientRect(); setUntil({ task: t.id, at: Math.max(now() + MIN, bounds().t0 + ((m.clientX - b.left) / b.width) * (bounds().t1 - bounds().t0)) }); };
    const stop = () => { el.removeEventListener("pointermove", move); el.removeEventListener("pointerup", up); el.removeEventListener("pointercancel", cancel); };
    const up = async () => { stop(); if (until()) await time(t, (until()!.at - r.start) / MIN); setUntil(null); };
    const cancel = () => { stop(); setUntil(null); };
    el.addEventListener("pointermove", move); el.addEventListener("pointerup", up); el.addEventListener("pointercancel", cancel);
  };
  const scrub = (e: PointerEvent) => {
    const el = e.currentTarget as HTMLElement, b = el.getBoundingClientRect();
    const to = (m: PointerEvent) => seek(bounds().t0 + (Math.max(0, Math.min(1, (m.clientX - b.left) / b.width))) * (bounds().t1 - bounds().t0));
    el.setPointerCapture(e.pointerId); to(e);
    const stop = () => { el.removeEventListener("pointermove", to); el.removeEventListener("pointerup", stop); el.removeEventListener("pointercancel", stop); };
    el.addEventListener("pointermove", to); el.addEventListener("pointerup", stop); el.addEventListener("pointercancel", stop);
  };

  const pause = (m: Member) => send(m.state === MemberState.PAUSED ? { case: "resumeMember", value: { memberId: m.id } } : { case: "pauseMember", value: { memberId: m.id, reason: "" } });
  const focus = (m: Member) => { setSolo(solo() === m.id ? "" : m.id); const r = runOf(m.id) ?? clips(m.id).at(-1); if (solo() && r) setPicked(r.id); };
  const set = (m: Member, v: { effort?: Effort; budget?: number }) => send({ case: "upsertMember", value: { memberId: m.id, config: configOf({ ...m, ...v }) } });
  const Buttons = (p: { m: Member }) => (
    <span class="ms m"><button disabled={looking() > 0 || !!p.m.parent} aria-pressed={p.m.state === MemberState.PAUSED} title={p.m.state === MemberState.PAUSED ? `Resume ${p.m.name}` : `Pause ${p.m.name}`} aria-label={`Pause ${p.m.name}`} onClick={() => pause(p.m)}>M</button>
      <button aria-pressed={solo() === p.m.id} title={`Follow only ${p.m.name}`} aria-label={`Follow only ${p.m.name}`} onClick={() => focus(p.m)}>S</button></span>
  );
  const cap = () => capToday() / 1e6;

  return (
    <main class="score">
      <div class="transport">
        <span class="keys"><button aria-label="To the start of this window" title="To the start" onClick={() => seek(bounds().t0)}>⏮</button>
          <button aria-label={playing() ? "Stop the replay" : "Replay, a minute a second"} title={playing() ? "Stop" : "Replay, a minute a second"} aria-pressed={playing()} onClick={() => play(bounds().t0)}>{playing() ? "❚❚" : "▶"}</button>
          <button class="rec" aria-label="Live" title="Live" aria-pressed={!looking()} onClick={() => seek(0)}>●</button></span>
        <span class="readout m big">{clock(now(), true)}</span>
        <span class="readout m">{tokens(Math.round(tokensPerMin()))} <i>tok/min</i></span>
        <span class="m spans2" role="radiogroup" aria-label="How much time"><For each={windows}>{([n], i) => <button role="radio" aria-checked={span() === i()} onClick={() => setSpan(i())}>{n}</button>}</For></span>
        <span class="vu" role="img" aria-label={`${money(spentToday())} of ${money(cap())} spent today`}><For each={Array.from({ length: 24 }, (_, i) => i / 24)}>{(i) => <i classList={{ on: cap() > 0 && spentToday() / cap() > i, warm: i >= 0.7, hot: i >= 0.9 }} />}</For></span>
        <span class="m">{money(spentToday())} / {money(cap())}</span>
      </div>

      <div class="arrange" style={{ "--tracks": tracks().length }}>
        <div class="heads"><div class="ruler lbl">Crew · {tracks().length} tracks</div>
          <For each={tracks()}>{(m) => (
            <div class="head" classList={{ sub: !!m.parent, dimmed: !!solo() && solo() !== m.id, target: held()?.to === m.id && held()?.run.member !== m.id, no: held()?.to === m.id && !!refuses(held()!.run, m, held()!.alt) }} style={{ "border-left-color": hueOf(m) }}>
              <b>{m.name}</b><span class="m">{money(costOf(runsToday(m.parent || m.id).filter((r) => r.member === m.id)))}</span><span class="m model">{shortModel(m.model)}</span><Buttons m={m} />
            </div>
          )}</For>
        </div>
        <div class="lanes">
          <div class="ruler" tabindex="0" role="slider" aria-label="Time. Arrows look back and forward." aria-valuenow={looking() || 0} aria-valuetext={looking() ? clock(looking(), true) : "now"} onPointerDown={scrub} onKeyDown={(e) => { const to = stepped(e.key); if (to !== undefined) { e.preventDefault(); seek(to); } }}>
            <For each={ticks(bounds().t0, bounds().t1)}>{(t) => <span class="m tick" style={{ left: `${x(t)}%` }}>{clock(t)}</span>}</For>
            <For each={marks()}>{(k) => <button class="m mark" style={{ left: `${x(k.at)}%`, background: k.colour }} title={`${clock(k.at)} ${k.text}`} onPointerDown={(e) => e.stopPropagation()} onClick={() => k.task && setOpen({ task: k.task })}>{k.text}</button>}</For>
          </div>
          <div class="field" ref={field}>
            <For each={tracks()}>{(m) => (
              <div class="lane2" classList={{ dimmed: !!solo() && solo() !== m.id, target: held()?.to === m.id && held()?.run.member !== m.id, no: held()?.to === m.id && !!refuses(held()!.run, m, held()!.alt) }}>
                <For each={clips(m.id)}>{(r) => {
                  const a = () => Math.max(0, x(r.start)), b = () => Math.min(100, x(r.end || now())), late = () => r.kind === RunKind.CODING && !!room.tasks[r.task]?.estMin && (r.end || now()) > r.start + room.tasks[r.task].estMin * MIN;
                  return (
                    <>
                      <Show when={estimate(r) > now()}><div class="ghost" style={{ left: `${b()}%`, width: `${Math.max(0, Math.min(100, x(estimate(r))) - b())}%`, "border-color": hueOf(m) }}>
                        <span class="m">{until()?.task === r.task ? `${Math.round((estimate(r) - r.start) / MIN)} min` : `until ${clock(estimate(r))}`}</span>
                        <Show when={x(estimate(r)) <= 100}><i class="grip" title="Drag to give it more time, or less" onPointerDown={stretch(r)} /></Show></div></Show>
                      <button class="clip" classList={{ live: !r.end, late: late(), picked: followed()?.id === r.id, moving: held()?.run.id === r.id }} style={{ left: `${a()}%`, width: `${b() - a()}%`, "--hue": late() ? "var(--amber)" : hueOf(m) }}
                        title={`${label(r)} · ${dur((r.end || now()) - r.start)}`} aria-label={`${m.name}: ${label(r)}`} onPointerDown={grab(r)} onClick={() => setPicked(r.id)} onDblClick={() => setOpen({ run: r.id })}>
                        <span class="title">{label(r)}</span><Wave r={r} />
                      </button>
                      <Show when={late() && due(r) > 0 && x(now()) <= 100}><i class="grip lone" style={{ left: `${until()?.task === r.task ? Math.min(100, x(until()!.at)) : x(now())}%` }} title="Past its estimate. Drag to give it more time" onPointerDown={stretch(r)} /></Show>
                    </>
                  );
                }}</For>
              </div>
            )}</For>
            <div class="playhead" classList={{ back: looking() > 0 }} style={{ left: `${x(now())}%` }} />
          </div>
        </div>
      </div>

      <Show when={ask()}>{(a) => <div class="askbar" role="alertdialog" aria-label={a().text}><span>{a().text}</span><button class="approve small" ref={(el) => queueMicrotask(() => el.focus())} onClick={async () => { const run = a().run; setAsk(null); await send(run); }}>{a().yes}</button><button class="chip" onClick={() => setAsk(null)}>Leave it</button></div>}</Show>
      <Show when={msg()}><p class="askbar err" role="alert">{msg()}<button class="chip" onClick={() => setMsg("")}>OK</button></p></Show>

      <div class="desk2">
        <div class="mixer" classList={{ off: looking() > 0 }}>
          <For each={leads()}>{(m) => <Strip m={m} dimmed={!!solo() && solo() !== m.id} set={(v) => set(m, v)}><Buttons m={m} /></Strip>}</For>
        </div>
        <div class="clippanel">
          <Show when={waiting().length}><NeedsYou /></Show>
          <Show when={followed()} fallback={<p class="dim">No runs yet.</p>}>{(r) => {
            const t = () => room.tasks[r().task], m = () => room.members[r().member];
            const others = () => leads().filter((o) => t() && o.id !== t()!.owner && o.role === room.members[t()!.owner]?.role);
            return (
              <section class="pnl clipinfo">
                <span class="lbl" style={{ color: hueOf(m()) }}>Clip · {m()?.name}</span>
                <h2>{label(r())}</h2>
                <p class="m">{clock(r().start)} → {r().end ? clock(r().end) : "now"} · {dur((r().end || now()) - r().start)} · {shortModel(r().model)}</p>
                <dl class="tallies"><div><dt class="lbl">Tokens</dt><dd class="m">{tokens(r().tokensIn + r().tokensOut)}</dd></div><div><dt class="lbl">Cost</dt><dd class="m">{money(r().cost)}</dd></div><div><dt class="lbl">Lines</dt><dd class="m"><span style={{ color: "var(--green)" }}>+{r().added}</span> <span style={{ color: "var(--red)" }}>−{r().removed}</span></dd></div></dl>
                <Show when={free(t()) && !looking()}>
                  <div class="acts"><Show when={t()!.estMin}><span class="m">{t()!.estMin} min</span><button class="chip" disabled={t()!.estMin <= 15} onClick={() => time(t()!, t()!.estMin - 15)}>−15</button><button class="chip" onClick={() => time(t()!, t()!.estMin + 15)}>+15 min</button></Show>
                    <For each={others()}>{(o) => <button class="chip" onClick={() => hand(t()!, o.id)}>Hand to {o.name}</button>}</For></div>
                </Show>
                <div class="acts"><button class="chip" onClick={() => setOpen({ run: r().id })}>Inspect or fork</button><Show when={t()}><button class="chip" onClick={() => setOpen({ task: t()!.id })}>Open {t()!.id}</button></Show></div>
                <p class="hintline">The bars are its steps, taller where it did more. Drag a clip whose task isn't over to another track to hand it over, or hold ⌥ to carry on with that track's model. Drag the end of its estimate to give it more time.</p>
              </section>
            );
          }}</Show>
        </div>
      </div>
    </main>
  );
}

// How busy a run was along its length, from the steps it took.
function Wave(p: { r: Run }) {
  const bars = createMemo(() => {
    const end = p.r.end || Math.ceil(now() / 10_000) * 10_000, long = Math.max(1, end - p.r.start), n = Math.max(6, Math.min(60, Math.round(long / 20_000))), out = Array<number>(n).fill(0);
    for (const s of p.r.steps) for (let i = Math.max(0, Math.floor(((s.at - p.r.start) / long) * n)); i <= Math.min(n - 1, Math.floor(((s.at + s.ms - p.r.start) / long) * n)); i++) out[i]++;
    const most = Math.max(...out, 1);
    return out.map((v) => 12 + (88 * v) / most);
  });
  return <span class="wave" aria-hidden="true"><For each={bars()}>{(h) => <i style={{ height: `${h}%` }} />}</For></span>;
}

const R = 17, ARC = 2 * Math.PI * R * 0.75;
// One agent on the mixer: a knob for effort, a meter for what they have spent
// of their day's budget, and a fader for the budget.
function Strip(p: { m: Member; dimmed: boolean; set: (v: { effort?: Effort; budget?: number }) => void; children: any }) {
  const spent = () => costOf(runsToday(p.m.id)), steps = () => effortsFor(p.m.model), at = () => Math.max(0, steps().findIndex(([e]) => e === p.m.effort));
  const [moving, setMoving] = createSignal<number | null>(null);
  const top = () => Math.max(20, Math.ceil(p.m.budget * 1.5)), share = () => (p.m.budget ? Math.min(1, spent() / p.m.budget) : 0);
  const turn = (by: number) => { const to = steps()[at() + by]; if (to && !looking()) p.set({ effort: to[0] }); };
  createEffect(on(() => p.m.budget, () => setMoving(null)));
  return (
    <section class="strip2" classList={{ dimmed: p.dimmed }} style={{ "--hue": hueOf(p.m) }} aria-label={p.m.name}>
      <b>{p.m.name}</b>
      <div class="knob" role="slider" tabindex="0" aria-label={`${p.m.name}'s effort`} aria-valuemin="0" aria-valuemax={steps().length - 1} aria-valuenow={at()} aria-valuetext={steps()[at()][1]}
        onKeyDown={(e) => { const by = { ArrowUp: 1, ArrowRight: 1, ArrowDown: -1, ArrowLeft: -1 }[e.key]; if (by) { e.preventDefault(); turn(by); } }}>
        <button class="m" tabindex="-1" aria-label="Less effort" disabled={at() === 0} onClick={() => turn(-1)}>−</button>
        <svg viewBox="0 0 44 40" aria-hidden="true"><g transform="rotate(135 22 22)" fill="none" stroke-width="5"><circle cx="22" cy="22" r={R} stroke="var(--line)" stroke-dasharray={`${ARC} 999`} /><circle cx="22" cy="22" r={R} stroke="var(--hue)" stroke-dasharray={`${(ARC * (at() + 1)) / steps().length} 999`} /></g></svg>
        <button class="m" tabindex="-1" aria-label="More effort" disabled={at() === steps().length - 1} onClick={() => turn(1)}>+</button>
      </div>
      <span class="m small">effort {steps()[at()][1]}</span>
      <div class="channel">
        <span class="meter" role="img" aria-label={`${money(spent())} spent today`}><i style={{ height: `${share() * 100}%`, background: share() > 0.85 ? "var(--amber)" : "var(--hue)" }} /></span>
        <input type="range" min="0" max={top()} step="0.5" value={p.m.budget} disabled={looking() > 0} aria-label={`${p.m.name}'s budget for a day, in dollars`} aria-valuetext={money(moving() ?? p.m.budget)}
          onInput={(e) => setMoving(Number(e.currentTarget.value))} onChange={(e) => p.set({ budget: Number(e.currentTarget.value) })} />
      </div>
      <span class="m">{money(spent())}</span>
      <span class="m small" classList={{ moved: moving() !== null }}>{(moving() ?? p.m.budget) ? `of ${money(moving() ?? p.m.budget)} a day` : "no budget"}</span>
      {p.children}
    </section>
  );
}
