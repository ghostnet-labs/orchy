import { For, Match, Show, Switch, createSignal } from "solid-js";
import { look, change, type Card } from "../lib/theme";
import { Board, CrewProgress, Spend } from "./Crew";
import KeyUsage from "./KeyUsage";
import { Noticed, Queue } from "./Queue";
import Recorder from "./Recorder";
import { LiveRun, NeedsYou } from "./Right";
import { Stream } from "./Stream";

function One(p: { card: Card }) {
  return (
    <Switch>
      <Match when={p.card === "crew"}><CrewProgress /></Match><Match when={p.card === "tasks"}><Board /></Match><Match when={p.card === "queue"}><Queue /></Match>
      <Match when={p.card === "noticed"}><Noticed /></Match><Match when={p.card === "spend"}><Spend /></Match><Match when={p.card === "usage"}><KeyUsage /></Match>
      <Match when={p.card === "recorder"}><Recorder /></Match><Match when={p.card === "room"}><Stream /></Match>
      <Match when={p.card === "needs"}><NeedsYou /></Match><Match when={p.card === "run"}><LiveRun /></Match>
    </Switch>
  );
}

// Mission control's three columns, as the person arranged them. The outer two
// have a width; dragging the gap beside one changes it.
export default function Columns() {
  const [widths, setWidths] = createSignal<[number, number] | null>(null);
  const at = () => widths() ?? look().widths;
  const cols = () => look().columns.map((c) => c.filter((x) => !look().hidden.includes(x)));
  const size = (n: number) => Math.max(220, Math.min(760, n));
  const drag = (side: 0 | 1) => (e: PointerEvent) => {
    const from = e.clientX, was = at(), el = e.currentTarget as HTMLElement, zoom = look().size / 100;
    el.setPointerCapture(e.pointerId);
    const move = (m: PointerEvent) => { const by = (m.clientX - from) / zoom; setWidths(side === 0 ? [size(was[0] + by), was[1]] : [was[0], size(was[1] - by)]); };
    const up = () => { el.removeEventListener("pointermove", move); el.removeEventListener("pointerup", up); if (widths()) change({ widths: widths()! }); setWidths(null); };
    el.addEventListener("pointermove", move); el.addEventListener("pointerup", up);
  };
  const nudge = (side: 0 | 1) => (e: KeyboardEvent) => {
    const by = { ArrowLeft: -20, ArrowRight: 20 }[e.key];
    if (!by) return;
    e.preventDefault();
    const w = at();
    change({ widths: side === 0 ? [size(w[0] + by), w[1]] : [w[0], size(w[1] - by)] });
  };
  const gutter = (side: 0 | 1) => <div class="gutter" role="separator" aria-orientation="vertical" aria-label="Resize the columns" aria-valuenow={at()[side]} tabindex="0" onPointerDown={drag(side)} onKeyDown={nudge(side)} />;
  return (
    <main class="cols" style={{ "--left": cols()[0].length ? `${at()[0]}px` : "0px", "--right": cols()[2].length ? `${at()[1]}px` : "0px" }}>
      <div class="col"><For each={cols()[0]}>{(c) => <One card={c} />}</For></div>
      <Show when={cols()[0].length} fallback={<span />}>{gutter(0)}</Show>
      <div class="col"><For each={cols()[1]}>{(c) => <One card={c} />}</For></div>
      <Show when={cols()[2].length} fallback={<span />}>{gutter(1)}</Show>
      <div class="col right"><For each={cols()[2]}>{(c) => <One card={c} />}</For></div>
    </main>
  );
}
