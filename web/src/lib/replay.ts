// Looking back along the room's time: how much of it is on screen, and replay.
import { createSignal } from "solid-js";
import { now } from "./derive";
import { looking, oldest, room, travel, type Run } from "./state";

const MIN = 60_000;
/** Name and length. Fit is the latest stretch of work, however long that is. */
export const windows: [string, number][] = [["Fit", 0], ["15m", 15 * MIN], ["1h", 60 * MIN], ["6h", 360 * MIN], ["24h", 1440 * MIN]];
const [span, keepSpan] = createSignal(Math.max(0, windows.findIndex(([n]) => n === (localStorage.getItem("orchy-window") ?? "Fit"))));
const [playing, setPlaying] = createSignal(false);
export { span, playing };
export const setSpan = (i: number) => { keepSpan(i); localStorage.setItem("orchy-window", windows[i][0]); };

/** From when to when a timeline of these runs shows. */
export function stretch(runs: Run[]): { t0: number; t1: number } {
  let w = windows[span()][1], t1 = now();
  if (!w) {
    // Back from the last run to the first with an hour's rest before it.
    let from = t1;
    const last = Math.max(0, ...runs.map((r) => r.end || t1));
    if (last && t1 - last > 10 * MIN) from = t1 = last;
    for (const r of [...runs].reverse()) { if (from - (r.end || from) > 60 * MIN) break; from = Math.min(from, r.start); }
    w = Math.max(5 * MIN, (t1 - from) * 1.02);
  }
  t1 += w * 0.06;
  return { t0: t1 - w * 1.06, t1 };
}

/** The stretch on screen, which holds still while looking back. */
export function inView(runs = () => room.runOrder.map((id) => room.runs[id])) {
  let held = { t0: 0, t1: 0 }, over = -1;
  return () => {
    if (!looking() || over !== span()) [held, over] = [stretch(runs()), span()];
    return held;
  };
}

/** Shows the room at a time, stopping any replay; now or later is live. */
export const seek = (t: number) => { setPlaying(false); travel(!t || t >= Date.now() ? 0 : Math.max(oldest(), t)); };
/** Starts replay from where you are looking, or from a time; or stops it. */
export function play(from: number) {
  if (playing()) { setPlaying(false); return; }
  if (!looking()) travel(Math.max(oldest(), from));
  setPlaying(true);
}
// Replay runs a minute of the room in a second.
setInterval(() => {
  if (!playing()) return;
  const to = (looking() || Date.now()) + 6_000;
  if (to >= Date.now()) seek(0); else travel(to);
}, 100);
/** The times along an arrow key's press. */
export const stepped = (key: string, length: number) => {
  const step = length / 60, at = looking() || Date.now();
  return { ArrowLeft: at - step, ArrowRight: at + step, Home: 0 }[key];
};

/** The hours and minutes to write between two times, eight at most, on the hour in the person's own time. */
export function ticks(t0: number, t1: number) {
  const every = MIN * ([1, 2, 5, 10, 15, 30, 60, 120, 240, 480].find((m) => (t1 - t0) / MIN / m <= 8) ?? 1440), off = new Date(t0).getTimezoneOffset() * MIN, out: number[] = [];
  for (let t = Math.ceil((t0 - off) / every) * every + off; t < t1; t += every) out.push(t);
  return out;
}
