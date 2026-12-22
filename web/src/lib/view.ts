// Which page is on screen, and the screens a room can be shown on.
import { createSignal } from "solid-js";
import { step } from "./steps";

export type Screen = "mission" | "cockpit" | "constellation" | "desks";
/** Pages only a phone has: a card or two of Mission control each, and the menu. */
type Pocket = "chat" | "tasks" | "queue" | "team" | "recorder" | "more" | "app" | "devices";
const pocket: View[] = ["chat", "tasks", "queue", "team", "recorder", "more"], parts: View[] = ["app", "devices"]; // orchy's own settings, one page where there is room for it
export type View = Screen | Pocket | "fleet" | "web" | "work" | "costs" | "settings" | "new";
/** A room's screens: its name in the switcher, and what it is for. */
export const screens: Record<Screen, { label: string; about: string }> = {
  mission: { label: "All", about: "everything at once" },
  cockpit: { label: "Cockpit", about: "five gauges and a card for each agent" },
  constellation: { label: "Constellation", about: "the crew as a live graph" },
  desks: { label: "Desks", about: "a column for each agent" },
};
export const isScreen = (v: View): v is Screen => v in screens;

// A phone has one page at a time and five tabs to get to them; anything wider
// has Mission control (Mobile.tsx, styled in mobile.css to the same width).
const phone = matchMedia("(max-width: 600px)");
const [small, setSmall] = createSignal(phone.matches);
export { small };
phone.addEventListener("change", (e) => { // a window made narrower, or a phone turned on its side
  setSmall(e.matches);
  setPart("");
  if (e.matches) setView(view()); else if (pocket.includes(view())) setNow(home());
});

const KEY = "orchy-screen";
const kept = localStorage.getItem(KEY) as View | null;
const [picked, setPicked] = createSignal<Screen>(kept && isScreen(kept) ? kept : "mission");
/** The screen a room opens on: the one last picked, in this browser; on a phone, Now. */
export const home = (): Screen => (small() ? "mission" : picked());
const [now, setNow] = createSignal<View>(home());
export const view = now;

export type Tab = "now" | "chat" | "work" | "crew" | "more";
/** The pages under each of a phone's tabs. Any other page opens over the tab it was reached from. */
export const tabs: Record<Tab, View[]> = {
  now: ["mission"], chat: ["chat"], work: ["tasks", "queue", "work"], crew: ["team", "desks", "constellation", "cockpit"], more: ["more"],
};
const tabOf = (v: View) => (Object.keys(tabs) as Tab[]).find((t) => tabs[t].includes(v));
const [under, setUnder] = createSignal<View>("mission");
export const tab = () => tabOf(view()) ?? tabOf(under())!;
/** Whether the page is over a tab, with a way back to it. */
export const over = () => !tabOf(view());
export const back = () => {
  if (part() && part() !== root) return openPart(part().split("/").slice(0, -1).join("/"));
  const was = now(); step(() => setNow(was)); setNow(under());
};
/** The open section of a settings page, by its name, and what is open in it: "Crew/kai". A phone has a list of them first, which is "". */
export const [part, setPart] = createSignal("");
export const openPart = (name: string) => { const was = part(); if (name !== was) { step(() => setPart(was)); setPart(name); } };
// Each tab opens on the page last seen under it.
const last: Partial<Record<Tab, View>> = {};
export const openTab = (t: Tab) => setView(last[t] ?? tabs[t][0]);

export function setView(v: View) {
  if (v === now()) return;
  if (small()) {
    const was = now(), base = under(), at = part();
    step(() => { setUnder(base); setNow(was); setPart(at); });
    setPart(""); root = "";
    const t = tabOf(v); if (t) { last[t] = v; setUnder(v); }
  }
  else if (isScreen(v)) { setPicked(v); localStorage.setItem(KEY, v); }
  setNow(v);
}

/** The crew's settings, or one member's. Going back from there leads to where one was, not to the other settings. */
let root = "";
export function openCrew(who = "") { setView("settings"); setPart(root = who ? `Crew/${who}` : "Crew"); }

/** orchy's settings from the Mac's menu, and from there back to where one was. */
let before: View = "mission";
export function flipSettings() {
  if (!parts.includes(now())) { before = now(); setView("app"); }
  else if (small()) back();
  else setView(before);
}

/** On a page that isn't about one room. */
export const away = () => ["new", "fleet", ...parts].includes(view());

/** Whether the page is one of the phone's own, Now included. */
export const onPocket = () => view() === "mission" || pocket.includes(view());
/** Whose run is up over a phone's page, if anyone's. */
export const [watching, setWatching] = createSignal("");
