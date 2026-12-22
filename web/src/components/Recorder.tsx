import { For, Show, createEffect, createSignal, onCleanup, onMount } from "solid-js";
import { Role } from "../gen/orchy/v1/common_pb";
import { agents, now, setPicked, followed } from "../lib/derive";
import { clock, dayOf, hueOf, modelName } from "../lib/look";
import { play, playing, seek, setSpan, span, stepped, ticks, windows } from "../lib/replay";
import { looking, room, type Run } from "../lib/state";
import { small } from "../lib/view";
import { colours } from "../lib/theme";
import { setOpen as openDetail } from "./Detail";

const MIN = 60_000;
const LANE = 28, TICKS = 16;
// Shut, it is one thin lane for the whole crew; open, a lane for each agent.
const [wanted, setWanted] = createSignal(localStorage.getItem("orchy-recorder") === "open");
const open = () => small() || wanted(); // a page of its own on a phone
const toggle = () => { setWanted(!wanted()); localStorage.setItem("orchy-recorder", wanted() ? "open" : "shut"); };

// Flight recorder: each agent's runs on Canvas, consults as arcs between them,
// with the now line and hatching where a run went past its task's estimate.
// Click a run to follow it; drag along the times to see the room as it was then.
export default function Recorder() {
  let canvas!: HTMLCanvasElement;
  const [width, setWidth] = createSignal(600);
  let hits: { x0: number; x1: number; y0: number; y1: number; id: string }[] = [];
  const [hatched, setHatched] = createSignal(false), [empty, setEmpty] = createSignal(false);
  let end = 0; // the right edge holds still while looking back
  const names = () => (open() ? 96 : 0);
  const laneHeight = () => (open() ? LANE : 20);
  const lastRun = () => Math.max(0, ...room.runOrder.map((id) => room.runs[id].start));
  const bounds = () => {
    const w = windows[span()][1];
    const right = looking() && end ? end : now() + w * 0.06;
    if (!looking()) end = right;
    return { t0: right - w, t1: right };
  };

  onMount(() => {
    const ro = new ResizeObserver(([e]) => setWidth(Math.floor(e.contentRect.width)));
    ro.observe(canvas);
    onCleanup(() => ro.disconnect());
  });

  createEffect(() => {
    const theme = colours();
    const { t0, t1 } = bounds();
    // Helpers keep their lane for as long as something they did is in view.
    const seen = new Set(room.runOrder.map((id) => room.runs[id]).filter((r) => !r.end || r.end > t0).map((r) => r.member));
    const lanes = room.order.map((id) => room.members[id]).filter((m) => m && m.role !== Role.PERSON && (!m.left || (m.parent && seen.has(m.id))));
    const NAMES = names(), L = laneHeight(), rows = open() ? lanes.length : 1;
    const w = width(), h = TICKS + rows * L + 2;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = w * dpr; canvas.height = h * dpr; canvas.style.height = `${h}px`;
    const g = canvas.getContext("2d")!;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const x = (t: number) => NAMES + ((t - t0) / (t1 - t0)) * (w - NAMES);

    g.font = "11px 'Geist Mono Variable', ui-monospace, monospace"; g.fillStyle = theme.muted; g.textAlign = "center";
    let past = NAMES - 20; // where the last time ends, so that none run together or over the names
    for (const t of ticks(t0, t1)) if (x(t) - 17 > past + 8 && x(t) + 17 < w) { g.fillText(clock(t), x(t), 10); past = x(t) + 17; }

    hits = [];
    let late = false;
    const follow = followed()?.id;
    const lane: Record<string, number> = {};
    const top = L === LANE ? 6 : 3, tall = L === LANE ? 16 : 14;
    lanes.forEach((m, i) => {
      const y = TICKS + (open() ? i : 0) * L;
      lane[m.id] = y + 14;
      if (open() || i === 0) { g.strokeStyle = theme["line-soft"]; g.beginPath(); g.moveTo(0, y + 0.5); g.lineTo(w, y + 0.5); g.stroke(); }
      if (open()) { g.font = "500 12.5px 'Geist Variable', system-ui"; g.textAlign = "left"; g.fillStyle = hueOf(m); g.fillText(m.name, 0, y + 18); }
      const runs = room.runOrder.map((id) => room.runs[id]).filter((r: Run) => r.member === m.id && (r.end === 0 || r.end > t0) && r.start < t1);
      for (const r of runs) {
        const till = r.end || now();
        const a = Math.max(x(r.start), NAMES), b = Math.max(x(till), a + 3);
        const task = room.tasks[r.task];
        const estEnd = task?.estMin ? r.start + task.estMin * MIN : Infinity;
        const over = (task?.behindMin ?? 0) > 0 || till > estEnd;
        const c = hueOf(m);
        g.fillStyle = c + (r.end ? "2E" : "66"); g.strokeStyle = c + "88";
        g.beginPath(); g.roundRect(a, y + top, b - a, tall, 3); g.fill(); g.stroke();
        late ||= over;
        if (over) { // hatching marks the overrun
          g.save(); g.beginPath(); g.roundRect(a, y + top, b - a, tall, 3); g.clip();
          g.strokeStyle = theme.amber + "99"; g.lineWidth = 2;
          for (let s = a - 16; s < b; s += 6) { g.beginPath(); g.moveTo(s, y + top + tall); g.lineTo(s + 16, y + top); g.stroke(); }
          g.restore();
        }
        if (r.id === follow) { g.strokeStyle = theme.lime; g.lineWidth = 1.5; g.beginPath(); g.roundRect(a - 1, y + top - 1, b - a + 2, tall + 2, 4); g.stroke(); g.lineWidth = 1; }
        if (open() && b - a > 34) {
          g.fillStyle = theme.fg; g.font = "11px 'Geist Variable', system-ui";
          g.save(); g.beginPath(); g.rect(a, y, b - a - 4, LANE); g.clip();
          g.fillText(task ? `${task.id} ${task.title}` : modelName(r.model), a + 5, y + 18); g.restore();
        }
        hits.push({ x0: a, x1: b, y0: y + top - 2, y1: y + top + tall + 2, id: r.id });
      }
    });
    // Second opinions, from who asked to who was asked.
    g.strokeStyle = theme["fg-2"]; g.fillStyle = theme["fg-2"]; g.lineWidth = 1.2;
    for (const r of open() ? room.rows : []) {
      if (!r.to || r.at < t0 || lane[r.actor] === undefined || lane[r.to] === undefined) continue;
      const at = x(r.at), from = lane[r.actor], to = lane[r.to], out = 10 + Math.abs(to - from) / 4;
      g.beginPath(); g.moveTo(at, from); g.bezierCurveTo(at + out, from, at + out, to, at, to); g.stroke();
      g.beginPath(); g.arc(at, to, 2.5, 0, 7); g.fill();
    }
    setHatched(late); setEmpty(!hits.length);
    // The now line, or where you are looking. It starts under the times, which it would cross out.
    const nx = Math.round(x(now())) + 0.5;
    g.strokeStyle = looking() ? theme.blue : theme.lime; g.shadowColor = g.strokeStyle; g.shadowBlur = 8; g.lineWidth = 1;
    g.beginPath(); g.moveTo(nx, TICKS); g.lineTo(nx, h); g.stroke(); g.shadowBlur = 0;
  });

  const at = (e: PointerEvent | MouseEvent) => { const r = canvas.getBoundingClientRect(); return { px: e.clientX - r.left, py: e.clientY - r.top }; };
  const scrub = (px: number) => {
    const { t0, t1 } = bounds();
    seek(t0 + ((px - names()) / (width() - names())) * (t1 - t0));
  };
  let dragging = false, touched = NaN; // where a finger came down
  const down = (e: PointerEvent) => {
    const { px, py } = at(e);
    if (e.pointerType === "touch") { touched = px; return; }
    if (px < names() || py > TICKS) return;
    dragging = true; canvas.setPointerCapture(e.pointerId); scrub(px);
  };
  const move = (e: PointerEvent) => {
    const { px, py } = at(e);
    // The times are too thin for a finger, so it may drag anywhere; a tap still picks a run.
    if (e.pointerType === "touch" && !dragging && Math.abs(px - touched) > 8) { dragging = true; canvas.setPointerCapture(e.pointerId); }
    if (dragging) scrub(Math.max(names(), Math.min(width(), px)));
    else canvas.style.cursor = px >= names() && py <= TICKS ? "ew-resize" : hits.some((h) => px >= h.x0 && px <= h.x1 && py >= h.y0 && py <= h.y1) ? "pointer" : "default";
  };
  const lift = () => { dragging = false; touched = NaN; };
  const click = (e: MouseEvent) => {
    const { px, py } = at(e);
    const hit = hits.find((h) => px >= h.x0 && px <= h.x1 && py >= h.y0 && py <= h.y1);
    if (hit) { setPicked(hit.id); if (small()) openDetail({ run: hit.id }); } // no live run panel beside it there
  };
  const keys = (e: KeyboardEvent) => {
    const to = stepped(e.key);
    if (to === undefined) return;
    seek(to);
    e.preventDefault();
  };

  return (
    <section class="pnl recorder" style={{ padding: "12px 14px" }} aria-label="Flight recorder">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">Flight recorder</span>
        <span class="recbar">
          <button class="m" onClick={() => play(bounds().t0)} aria-pressed={playing()} title="A minute of the room a second">{playing() ? "❚❚ pause" : "▶ replay"}</button>
          <Show when={looking()}><button class="m back" onClick={() => seek(0)}>{clock(looking(), true)} · back to now</button></Show>
          <button class="m roomy" onClick={toggle} aria-expanded={open()} title={open() ? "One thin lane for the whole crew" : "A lane for each agent"}>{open() ? "Collapse" : "Expand"}</button>
          <span class="m spans" role="radiogroup" aria-label="How far back"><For each={windows}>{([name], i) => <button role="radio" aria-checked={span() === i()} onClick={() => setSpan(i())}>{name}</button>}</For></span>
        </span>
      </div>
      <canvas ref={canvas} tabindex="0" onClick={click} onPointerDown={down} onPointerMove={move} onPointerUp={lift} onPointerCancel={lift} onKeyDown={keys} role="slider" aria-label={`Time, with the runs of ${agents().map((a) => a.name).join(", ")}. Arrows look back and forward.`} aria-valuetext={looking() ? clock(looking(), true) : "now"} aria-valuenow={looking() || 0} />
      <Show when={empty()}><p class="hintline rechint">{lastRun() ? `Nothing ran in this time. The last run was ${dayOf(lastRun())} at ${clock(lastRun())}.` : "Nothing has run yet."}</p></Show>
      <Show when={hatched()}><p class="hintline rechint">Striped: past its estimate</p></Show>
    </section>
  );
}
