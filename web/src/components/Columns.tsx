import { For, Match, Show, Switch, createSignal } from "solid-js";
import { goalTasks } from "../lib/derive";
import { room } from "../lib/state";
import { look, change, type Card } from "../lib/theme";
import { Changes } from "./Changes";
import { CrewCard } from "./CrewCard";
import { Noticed } from "./Queue";
import { NeedsYou } from "./Right";
import { Stream } from "./Stream";
import { TasksCard } from "./TasksCard";

function One(p: { card: Card }) {
  return (
    <Switch>
      <Match when={p.card === "crew"}><CrewCard /></Match><Match when={p.card === "room"}><Stream /></Match><Match when={p.card === "needs"}><NeedsYou /></Match>
      <Match when={p.card === "tasks"}><TasksCard /></Match><Match when={p.card === "changes"}><Changes /></Match><Match when={p.card === "noticed"}><Noticed /></Match>
    </Switch>
  );
}

// What each column needs to be readable: the outer two, and the middle one, which
// they may never squeeze past it (.cols in styles.css has the middle's too).
const least = [300, 300], middle = 420, most = 760;

// Mission control's three columns, as the person arranged them. The outer two
// have a width; dragging the gap beside one changes it.
export default function Columns() {
  const [widths, setWidths] = createSignal<[number, number] | null>(null);
  const at = () => widths() ?? look().widths;
  // These two show only with something in them, and a column of nothing else closes.
  const empty = (x: Card) => (x === "changes" ? !goalTasks().some((t) => t.changed.length) : x === "noticed" && !room.notices.length);
  const cols = () => look().columns.map((c) => c.filter((x) => !look().hidden.includes(x) && !empty(x)));
  let main!: HTMLElement;
  // As wide as asked, within what the other two leave.
  const size = (side: 0 | 1, n: number) => {
    const other = cols()[side ? 0 : 2].length ? Math.max(least[1 - side], at()[1 - side]) : 0;
    return Math.round(Math.max(least[side], Math.min(most, main.clientWidth - 48 - middle - other, n)));
  };
  const drag = (side: 0 | 1) => (e: PointerEvent) => {
    const from = e.clientX, was = at().map((w, i) => Math.max(least[i], w)) as [number, number], el = e.currentTarget as HTMLElement, zoom = look().size / 100;
    el.setPointerCapture(e.pointerId);
    const move = (m: PointerEvent) => { const by = (m.clientX - from) / zoom; setWidths(side === 0 ? [size(0, was[0] + by), was[1]] : [was[0], size(1, was[1] - by)]); };
    const up = () => { el.removeEventListener("pointermove", move); el.removeEventListener("pointerup", up); if (widths()) change({ widths: widths()! }); setWidths(null); };
    el.addEventListener("pointermove", move); el.addEventListener("pointerup", up);
  };
  const nudge = (side: 0 | 1) => (e: KeyboardEvent) => {
    const by = { ArrowLeft: -20, ArrowRight: 20 }[e.key];
    if (!by) return;
    e.preventDefault();
    const w = at();
    change({ widths: side === 0 ? [size(0, w[0] + by), w[1]] : [w[0], size(1, w[1] - by)] });
  };
  const gutter = (side: 0 | 1) => <div class="gutter" role="separator" aria-orientation="vertical" aria-label="Resize the columns" aria-valuenow={Math.max(least[side], at()[side])} aria-valuemin={least[side]} aria-valuemax={most} tabindex="0" onPointerDown={drag(side)} onKeyDown={nudge(side)} />;
  return (
    <main class="cols" ref={main} style={{ "--left": cols()[0].length ? `minmax(${least[0]}px, ${at()[0]}px) 12px` : "0px 0px", "--right": cols()[2].length ? `12px minmax(${least[1]}px, ${at()[1]}px)` : "0px 0px" }}>
      <div class="col"><For each={cols()[0]}>{(c) => <One card={c} />}</For></div>
      <Show when={cols()[0].length} fallback={<span />}>{gutter(0)}</Show>
      <div class="col"><For each={cols()[1]}>{(c) => <One card={c} />}</For></div>
      <Show when={cols()[2].length} fallback={<span />}>{gutter(1)}</Show>
      <div class="col right"><For each={cols()[2]}>{(c) => <One card={c} />}</For></div>
    </main>
  );
}
