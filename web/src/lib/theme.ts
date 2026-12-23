// How this browser shows orchy: its theme, text size, spacing, and where each
// card is, for every room or for one.
import { createEffect, createMemo, createSignal } from "solid-js";
import themes from "../../../design/themes.json";
import { room } from "./state";

export type Colours = Record<string, string>;
const [own, setOwn] = createSignal<Colours | null>(null);
export const all = createMemo<Record<string, Colours>>(() => (own() ? { ...themes, yours: { ...themes.graphite, ...own()! } } : themes));

export type Card = "crew" | "tasks" | "changes" | "noticed" | "room" | "needs";
export const cards: Record<Card, string> = { crew: "Crew", tasks: "Tasks and Queue", changes: "Files changed", noticed: "Noticed", room: "Room", needs: "Needs you" };
export type Look = { theme: string; size: number; compact: boolean; columns: Card[][]; hidden: Card[]; widths: [number, number]; arranged: number };
export const usual: Look = {
  theme: "graphite", size: 100, compact: false, hidden: [], widths: [430, 300],
  columns: [["crew", "needs", "tasks", "noticed"], ["room"], ["changes"]],
  arranged: 2, // one more each time the usual places change, so that everyone gets them
};

const KEY = "orchy-look";
const read = (k: string): Partial<Look> => { try { return JSON.parse(localStorage.getItem(k) ?? "{}"); } catch { return {}; } };
// A card added since the layout was saved shows up where it usually is, and
// one orchy no longer has is left out.
function whole(l: Partial<Look>): Look {
  if (l.arranged !== usual.arranged) l = { ...l, columns: usual.columns, widths: usual.widths, arranged: usual.arranged };
  const out = { ...usual, ...l, columns: (l.columns ?? usual.columns).map((c) => c.filter((x) => x in cards)), hidden: (l.hidden ?? []).filter((x) => x in cards) };
  delete (out as { screens?: unknown }).screens; // the themes screens once had of their own
  usual.columns.forEach((c, i) => c.forEach((x) => { if (!out.columns.some((y) => y.includes(x))) out.columns[i].push(x); }));
  return out;
}
const [every, setEvery] = createSignal(read(KEY));
const [mine, setMine] = createSignal<Partial<Look> | null>(null);
export const look = createMemo(() => whole(mine() ?? every()));
/** Whether the room on screen has a look of its own. */
export const ownLook = () => mine() !== null;

export function change(v: Partial<Look>) {
  const x = { ...look(), ...v };
  if (mine()) { setMine(x); localStorage.setItem(`${KEY}-${room.id}`, JSON.stringify(x)); }
  else { setEvery(x); localStorage.setItem(KEY, JSON.stringify(x)); }
}
/** Gives this room a look of its own, or goes back to the one for every room. */
export function apart(on: boolean) {
  if (on) { const x = look(); setMine(x); localStorage.setItem(`${KEY}-${room.id}`, JSON.stringify(x)); } else { setMine(null); localStorage.removeItem(`${KEY}-${room.id}`); }
}

// Every screen is in the person's theme.
export const theme = () => look().theme;
export const setTheme = (name: string) => change({ theme: name });
export const colours = createMemo(() => all()[theme()] ?? themes.graphite);
const light = (hex: string) => { const n = parseInt(hex.slice(1), 16); return (n >> 16) * 0.3 + ((n >> 8) & 255) * 0.59 + (n & 255) * 0.11 > 128; };

export function applyLook() {
  fetch("/api/theme").then((r) => (r.ok ? r.json() : null)).then((x) => x && Object.keys(x).length && setOwn(x)).catch(() => {});
  createEffect(() => { const k = `${KEY}-${room.id}`; setMine(localStorage.getItem(k) ? read(k) : null); });
  createEffect(() => {
    const root = document.documentElement, c = colours();
    for (const k of ["sans", "radius"]) root.style.removeProperty(`--${k}`);
    for (const [k, v] of Object.entries(c)) root.style.setProperty(`--${k}`, v);
    root.style.colorScheme = light(c.bg) ? "light" : "dark";
    document.querySelector<HTMLMetaElement>("meta[name=theme-color]")!.content = c.bg; // for the bars around the page
    root.style.setProperty("--zoom", String(look().size / 100));
    root.classList.toggle("compact", look().compact);
  });
}
