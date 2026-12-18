import { createEffect, createSignal, onCleanup, onMount } from "solid-js";
import { agents, now, setPicked, followed } from "../lib/derive";
import { clock, hueOf } from "../lib/look";
import { room, type Run } from "../lib/state";

const WINDOW = 60 * 60_000; // one hour
const LANE = 28, NAMES = 96, TICKS = 16;

// Flight recorder: each agent's runs over the last hour on Canvas, with the
// now line and hatching where a run went past its task's estimate. Click a run
// to follow it in the live run panel.
export default function Recorder() {
  let canvas!: HTMLCanvasElement;
  const [width, setWidth] = createSignal(600);
  let hits: { x0: number; x1: number; y0: number; y1: number; id: string }[] = [];

  onMount(() => {
    const ro = new ResizeObserver(([e]) => setWidth(Math.floor(e.contentRect.width)));
    ro.observe(canvas);
    onCleanup(() => ro.disconnect());
  });

  createEffect(() => {
    const lanes = agents();
    const t1 = now() + WINDOW * 0.06, t0 = t1 - WINDOW;
    const w = width(), h = TICKS + lanes.length * LANE + 2;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = w * dpr; canvas.height = h * dpr; canvas.style.height = `${h}px`;
    const g = canvas.getContext("2d")!;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const x = (t: number) => NAMES + ((t - t0) / (t1 - t0)) * (w - NAMES);
    const mono = "10px 'Geist Mono Variable', ui-monospace, monospace";

    // Ticks every ten minutes.
    g.font = mono; g.fillStyle = "#838A95"; g.textAlign = "center";
    for (let t = Math.ceil(t0 / 600_000) * 600_000; t < t1; t += 600_000) g.fillText(clock(t), x(t), 10);

    hits = [];
    const follow = followed()?.id;
    lanes.forEach((m, i) => {
      const y = TICKS + i * LANE;
      g.strokeStyle = "#181B20"; g.beginPath(); g.moveTo(0, y + 0.5); g.lineTo(w, y + 0.5); g.stroke();
      g.font = "500 11.5px 'Geist Variable', system-ui"; g.textAlign = "left"; g.fillStyle = hueOf(m);
      g.fillText(m.name, 0, y + 18);
      const runs = room.runOrder.map((id) => room.runs[id]).filter((r: Run) => r.member === m.id && (r.end === 0 || r.end > t0));
      for (const r of runs) {
        const end = r.end || now();
        const a = Math.max(x(r.start), NAMES), b = Math.max(x(end), a + 3);
        const task = room.tasks[r.task];
        const estEnd = task?.estMin ? r.start + task.estMin * 60_000 : Infinity;
        const over = (task?.behindMin ?? 0) > 0 || end > estEnd;
        const c = hueOf(m);
        g.fillStyle = c + (r.end ? "2E" : "66"); g.strokeStyle = c + "88";
        g.beginPath(); g.roundRect(a, y + 6, b - a, 16, 3); g.fill(); g.stroke();
        if (over) { // hatching marks the overrun
          g.save(); g.beginPath(); g.roundRect(a, y + 6, b - a, 16, 3); g.clip();
          g.strokeStyle = "#FFB22499"; g.lineWidth = 2;
          for (let s = a - 16; s < b; s += 6) { g.beginPath(); g.moveTo(s, y + 22); g.lineTo(s + 16, y + 6); g.stroke(); }
          g.restore();
        }
        if (r.id === follow) { g.strokeStyle = "#D4FF3F"; g.lineWidth = 1.5; g.beginPath(); g.roundRect(a - 1, y + 5, b - a + 2, 18, 4); g.stroke(); g.lineWidth = 1; }
        if (b - a > 34) {
          g.fillStyle = "#E6E8EB"; g.font = "10px 'Geist Variable', system-ui";
          g.save(); g.beginPath(); g.rect(a, y, b - a - 4, LANE); g.clip();
          g.fillText(task ? `${task.id} ${task.title}` : r.model, a + 5, y + 18); g.restore();
        }
        hits.push({ x0: a, x1: b, y0: y + 4, y1: y + 24, id: r.id });
      }
    });
    // The now line.
    const nx = Math.round(x(now())) + 0.5;
    g.strokeStyle = "#D4FF3F"; g.shadowColor = "#D4FF3F"; g.shadowBlur = 8;
    g.beginPath(); g.moveTo(nx, TICKS - 2); g.lineTo(nx, h); g.stroke(); g.shadowBlur = 0;
  });

  const click = (e: MouseEvent) => {
    const r = canvas.getBoundingClientRect();
    const px = e.clientX - r.left, py = e.clientY - r.top;
    const hit = hits.find((h) => px >= h.x0 && px <= h.x1 && py >= h.y0 && py <= h.y1);
    if (hit) setPicked(hit.id);
  };

  return (
    <section class="pnl recorder" style={{ padding: "12px 14px" }} aria-label="Flight recorder">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">Flight recorder</span>
        <span class="m" style={{ "font-size": "11px", color: "var(--muted)" }}>last hour · click a run to follow it</span>
      </div>
      <canvas ref={canvas} onClick={click} role="img" aria-label={`Runs over the last hour for ${agents().map((a) => a.name).join(", ")}`} />
    </section>
  );
}
