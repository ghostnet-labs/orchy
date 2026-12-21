// Going back on a phone: each page, panel and switch of room is a step in the
// browser's history, so that a swipe from the edge undoes the last one. Nothing
// here runs on a wider screen, where everything is a click away.
import { createEffect, on, type Accessor } from "solid-js";

type Step = { undo: () => void; name: string; gone: boolean };
const phone = matchMedia("(max-width: 600px)");
const steps: Step[] = [];
let undoing = false;
let gathered: (() => void)[] | null = null;

history.replaceState({ step: 0 }, "");

/** Takes a step that `undo` takes back. */
export function step(undo: () => void, name = "page") {
  if (!phone.matches || undoing) return;
  if (gathered) { gathered.push(undo); return; }
  steps.push({ undo, name, gone: false });
  history.pushState({ step: steps.length }, "");
}

/** Makes what `f` does one step. */
export function asOne(f: () => void) {
  if (gathered) return f();
  const all: (() => void)[] = (gathered = []);
  try { f(); } finally { gathered = null; }
  if (all.length) step(() => all.reverse().forEach((undo) => undo()));
}

/** Opening a panel, or changing what it shows, is a step; shutting it some other way uses up its steps. */
export function panel<T>(name: string, shown: Accessor<T>, show: (v: T) => void, shut: T) {
  createEffect(on(shown, (v, was) => {
    if (v) step(() => show(was || shut), name);
    else steps.forEach((s) => { if (s.name === name) s.gone = true; });
  }, { defer: true }));
}

addEventListener("popstate", (e) => {
  const to = (e.state as { step?: number } | null)?.step ?? 0;
  if (to > steps.length) return history.back(); // forward again: there is nothing to redo
  if (to === steps.length) return;
  const s = steps.pop()!;
  if (s.gone) return history.back();
  undoing = true;
  try { s.undo(); } finally { undoing = false; }
});
