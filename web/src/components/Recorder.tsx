import { For, Show, createEffect, createSignal, onCleanup, onMount } from "solid-js";
import { Role } from "../gen/orchy/v1/common_pb";
import { agents, now, setPicked, followed } from "../lib/derive";
import { clock, hueOf } from "../lib/look";
import { looking, oldest, room, travel, type Run } from "../lib/state";
import { colours } from "../lib/theme";

const MIN = 60_000;
const windows: [string, number, number][] = [["15m", 15 * MIN, 2 * MIN], ["1h", 60 * MIN, 10 * MIN], ["6h", 360 * MIN, 60 * MIN], ["24h", 1440 * MIN, 240 * MIN]];
const LANE = 28, NAMES = 96, TICKS = 16;
const [span, setSpan] = createSignal(Math.max(0, windows.findIndex(([n]) => n === (localStorage.getItem("orchy-window") ?? "1h"))));
const [playing, setPlaying] = createSignal(false);

// Flight recorder: each agent's runs on Canvas, consults as arcs between them,
// with the now line and hatching where a run went past its task's estimate.
// Click a run to follow it; drag along the times to see the room as it was then.
export default function Recorder() {
  let canvas!: HTMLCanvasElement;
  const [width, setWidth] = createSignal(600);
  let hits: { x0: number; x1: number; y0: number; y1: number; id: string }[] = [];
  let end = 0; // the right edge holds still while looking back
  const real = () => Date.now();
  const bounds = () => {
    const w = windows[span()][1];
    const right = looking() && end ? end : now() + w * 0.06;
    if (!looking()) end = right;
    return { t0: right - w, t1: right };
  };

  onMount(() => {
    const ro = new ResizeObserver(([e]) => setWidth(Math.floor(e.contentRect.width)));
    ro.observe(canvas);
    // Replay runs a minute of the room in a second.
    const play = setInterval(() => {
      if (!playing()) return;
      const to = (looking() || real()) + 6_000;
      if (to >= real()) { setPlaying(false); travel(0); } else travel(to);
    }, 100);
    onCleanup(() => { ro.disconnect(); clearInterval(play); });
  });

  createEffect(() => {
    const theme = colours();
    const { t0, t1 } = bounds();
    // Helpers keep their lane for as long as something they did is in view.
    const seen = new Set(room.runOrder.map((id) => room.runs[id]).filter((r) => !r.end || r.end > t0).map((r) => r.member));
    const lanes = room.order.map((id) => room.members[id]).filter((m) => m && m.role !== Role.PERSON && (!m.left || (m.parent && seen.has(m.id))));
    const w = width(), h = TICKS + lanes.length * LANE + 2;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = w * dpr; canvas.height = h * dpr; canvas.style.height = `${h}px`;
    const g = canvas.getContext("2d")!;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const x = (t: number) => NAMES + ((t - t0) / (t1 - t0)) * (w - NAMES);

    const every = windows[span()][2];
    g.font = "10px 'Geist Mono Variable', ui-monospace, monospace"; g.fillStyle = theme.muted; g.textAlign = "center";
    // On the hour in the person's own time, whatever its offset.
    const off = new Date(t0).getTimezoneOffset() * MIN;
    for (let t = Math.ceil((t0 - off) / every) * every + off; t < t1; t += every) g.fillText(clock(t), x(t), 10);

    hits = [];
    const follow = followed()?.id;
    const lane: Record<string, number> = {};
    lanes.forEach((m, i) => {
      const y = TICKS + i * LANE;
      lane[m.id] = y + 14;
      g.strokeStyle = theme["line-soft"]; g.beginPath(); g.moveTo(0, y + 0.5); g.lineTo(w, y + 0.5); g.stroke();
      g.font = "500 11.5px 'Geist Variable', system-ui"; g.textAlign = "left"; g.fillStyle = hueOf(m);
      g.fillText(m.name, 0, y + 18);
      const runs = room.runOrder.map((id) => room.runs[id]).filter((r: Run) => r.member === m.id && (r.end === 0 || r.end > t0) && r.start < t1);
      for (const r of runs) {
        const till = r.end || now();
        const a = Math.max(x(r.start), NAMES), b = Math.max(x(till), a + 3);
        const task = room.tasks[r.task];
        const estEnd = task?.estMin ? r.start + task.estMin * MIN : Infinity;
        const over = (task?.behindMin ?? 0) > 0 || till > estEnd;
        const c = hueOf(m);
        g.fillStyle = c + (r.end ? "2E" : "66"); g.strokeStyle = c + "88";
        g.beginPath(); g.roundRect(a, y + 6, b - a, 16, 3); g.fill(); g.stroke();
        if (over) { // hatching marks the overrun
          g.save(); g.beginPath(); g.roundRect(a, y + 6, b - a, 16, 3); g.clip();
          g.strokeStyle = theme.amber + "99"; g.lineWidth = 2;
          for (let s = a - 16; s < b; s += 6) { g.beginPath(); g.moveTo(s, y + 22); g.lineTo(s + 16, y + 6); g.stroke(); }
          g.restore();
        }
        if (r.id === follow) { g.strokeStyle = theme.lime; g.lineWidth = 1.5; g.beginPath(); g.roundRect(a - 1, y + 5, b - a + 2, 18, 4); g.stroke(); g.lineWidth = 1; }
        if (b - a > 34) {
          g.fillStyle = theme.fg; g.font = "10px 'Geist Variable', system-ui";
          g.save(); g.beginPath(); g.rect(a, y, b - a - 4, LANE); g.clip();
          g.fillText(task ? `${task.id} ${task.title}` : r.model, a + 5, y + 18); g.restore();
        }
        hits.push({ x0: a, x1: b, y0: y + 4, y1: y + 24, id: r.id });
      }
    });
    // Second opinions, from who asked to who was asked.
    g.strokeStyle = theme["fg-2"]; g.fillStyle = theme["fg-2"]; g.lineWidth = 1.2;
    for (const r of room.rows) {
      if (!r.to || r.at < t0 || lane[r.actor] === undefined || lane[r.to] === undefined) continue;
      const at = x(r.at), from = lane[r.actor], to = lane[r.to], out = 10 + Math.abs(to - from) / 4;
      g.beginPath(); g.moveTo(at, from); g.bezierCurveTo(at + out, from, at + out, to, at, to); g.stroke();
      g.beginPath(); g.arc(at, to, 2.5, 0, 7); g.fill();
    }
    // The now line, or where you are looking.
    const nx = Math.round(x(now())) + 0.5;
    g.strokeStyle = looking() ? theme.blue : theme.lime; g.shadowColor = g.strokeStyle; g.shadowBlur = 8; g.lineWidth = 1;
    g.beginPath(); g.moveTo(nx, 0); g.lineTo(nx, h); g.stroke(); g.shadowBlur = 0;
  });

  const at = (e: PointerEvent | MouseEvent) => { const r = canvas.getBoundingClientRect(); return { px: e.clientX - r.left, py: e.clientY - r.top }; };
  const scrub = (px: number) => {
    const { t0, t1 } = bounds(), t = t0 + ((px - NAMES) / (width() - NAMES)) * (t1 - t0);
    setPlaying(false);
    travel(t >= real() ? 0 : Math.max(oldest(), t));
  };
  let dragging = false;
  const down = (e: PointerEvent) => {
    const { px, py } = at(e);
    if (px < NAMES || py > TICKS) return;
    dragging = true; canvas.setPointerCapture(e.pointerId); scrub(px);
  };
  const move = (e: PointerEvent) => {
    const { px, py } = at(e);
    if (dragging) scrub(Math.max(NAMES, Math.min(width(), px)));
    else canvas.style.cursor = px >= NAMES && py <= TICKS ? "ew-resize" : hits.some((h) => px >= h.x0 && px <= h.x1 && py >= h.y0 && py <= h.y1) ? "pointer" : "default";
  };
  const click = (e: MouseEvent) => {
    const { px, py } = at(e);
    const hit = hits.find((h) => px >= h.x0 && px <= h.x1 && py >= h.y0 && py <= h.y1);
    if (hit) setPicked(hit.id);
  };
  const keys = (e: KeyboardEvent) => {
    const step = windows[span()][1] / 60;
    if (e.key === "ArrowLeft") travel(Math.max(oldest(), (looking() || real()) - step));
    else if (e.key === "ArrowRight") travel((looking() || real()) + step >= real() ? 0 : looking() + step);
    else if (e.key === "Home") travel(0);
    else return;
    e.preventDefault();
  };
  const play = () => {
    if (playing()) { setPlaying(false); return; }
    if (!looking()) travel(Math.max(oldest(), bounds().t0));
    setPlaying(true);
  };

  return (
    <section class="pnl recorder" style={{ padding: "12px 14px" }} aria-label="Flight recorder">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">Flight recorder</span>
        <span class="recbar">
          <button class="m" onClick={play} aria-pressed={playing()} title="A minute of the room a second">{playing() ? "❚❚ pause" : "▶ replay"}</button>
          <Show when={looking()}><button class="m back" onClick={() => { setPlaying(false); travel(0); }}>{clock(looking(), true)} · back to now</button></Show>
          <span class="m spans" role="radiogroup" aria-label="How far back"><For each={windows}>{([name], i) => <button role="radio" aria-checked={span() === i()} onClick={() => { setSpan(i()); localStorage.setItem("orchy-window", name); }}>{name}</button>}</For></span>
        </span>
      </div>
      <canvas ref={canvas} tabindex="0" onClick={click} onPointerDown={down} onPointerMove={move} onPointerUp={() => (dragging = false)} onKeyDown={keys} role="slider" aria-label={`Time, with the runs of ${agents().map((a) => a.name).join(", ")}. Arrows look back and forward.`} aria-valuetext={looking() ? clock(looking(), true) : "now"} aria-valuenow={looking() || 0} />
    </section>
  );
}
