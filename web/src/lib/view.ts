// Which page is on screen, and the screens a room can be shown on.
import { createSignal } from "solid-js";

export type Screen = "mission" | "focus" | "cockpit" | "constellation" | "score" | "briefing" | "desks";
export type View = Screen | "fleet" | "web" | "work" | "costs" | "crew" | "settings" | "new";
/** A room's screens: its name in the switcher, what it is for, and the theme it starts in if not yours. */
export const screens: Record<Screen, { label: string; about: string; theme?: string }> = {
  mission: { label: "All", about: "everything at once" },
  focus: { label: "Focus", about: "the run you follow, large" },
  cockpit: { label: "Cockpit", about: "five gauges and a card for each agent" },
  constellation: { label: "Constellation", about: "the crew as a live graph", theme: "blueprint" },
  score: { label: "Score", about: "tracks, and a mixer for effort and budgets", theme: "graphite" },
  briefing: { label: "Briefing", about: "the front page of what you missed", theme: "paper" },
  desks: { label: "Desks", about: "a column for each agent", theme: "swiss" },
};
export const isScreen = (v: View): v is Screen => v in screens;

const KEY = "orchy-screen";
const kept = localStorage.getItem(KEY) as View | null;
const [home, setHome] = createSignal<Screen>(kept && isScreen(kept) ? kept : "mission");
const [now, setNow] = createSignal<View>(home());
export const view = now;
/** The screen a room opens on: the one last picked, in this browser. */
export { home };
export function setView(v: View) {
  if (isScreen(v)) { setHome(v); localStorage.setItem(KEY, v); }
  setNow(v);
}
