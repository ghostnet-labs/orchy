// Looking back along the room's time: how much of it is on screen, and replay.
import { createSignal } from "solid-js";
import { looking, oldest, travel } from "./state";

const MIN = 60_000;
/** Name, length, and the distance between the times written along it. */
export const windows: [string, number, number][] = [["15m", 15 * MIN, 2 * MIN], ["1h", 60 * MIN, 10 * MIN], ["6h", 360 * MIN, 60 * MIN], ["24h", 1440 * MIN, 240 * MIN]];
const [span, keepSpan] = createSignal(Math.max(0, windows.findIndex(([n]) => n === (localStorage.getItem("orchy-window") ?? "1h"))));
const [playing, setPlaying] = createSignal(false);
export { span, playing };
export const setSpan = (i: number) => { keepSpan(i); localStorage.setItem("orchy-window", windows[i][0]); };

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
export const stepped = (key: string) => {
  const step = windows[span()][1] / 60, at = looking() || Date.now();
  return { ArrowLeft: at - step, ArrowRight: at + step, Home: 0 }[key];
};

/** The hours and minutes to write between two times, on the hour in the person's own time. */
export function ticks(t0: number, t1: number) {
  const every = windows[span()][2], off = new Date(t0).getTimezoneOffset() * MIN, out: number[] = [];
  for (let t = Math.ceil((t0 - off) / every) * every + off; t < t1; t += every) out.push(t);
  return out;
}
