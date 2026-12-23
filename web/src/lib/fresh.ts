// A page can stay open for weeks while orchyd is updated under it. Once orchyd
// has another page this one reloads by itself, when nobody would notice: with
// nothing half written, and out of sight or left alone for a while.
import { createEffect, createSignal, onCleanup } from "solid-js";
import { openCrew, part, setPart, setView, view, type View } from "./view";

const [next, setNext] = createSignal(""); // the files of the page orchyd has now, if it is another
export const outdated = () => next() !== "";

export async function lookForNew() {
  const files = (d: Document) => [...d.querySelectorAll("script[type=module][src], link[rel=stylesheet]")].map((x) => x.getAttribute("src") ?? x.getAttribute("href")).join(" ");
  const page = await fetch("/", { cache: "no-store" }).then((r) => (r.ok ? r.text() : ""), () => "");
  const theirs = files(new DOMParser().parseFromString(page, "text/html"));
  if (theirs) setNext(theirs === files(document) ? "" : theirs);
}

const holds = new Set<() => boolean>();
/** Has the page stay as it is for as long as `f` says something would be lost. */
export const hold = (f: () => boolean) => { holds.add(f); return () => holds.delete(f); };
/** The same, for as long as a component is there. */
export const holdHere = (f: () => boolean) => onCleanup(hold(f));

// Whatever was typed into a field that is still there. A part that knows what of
// its own isn't saved says so itself, and is marked data-knows.
const typed = new Set<HTMLInputElement>();
addEventListener("input", (e) => { const el = e.target as HTMLInputElement; if (!el.closest?.("[data-knows]")) typed.add(el); }, true);
hold(() => {
  for (const el of typed) if (!el.isConnected || !el.value) typed.delete(el);
  return typed.size > 0;
});

let last = Date.now();
for (const what of ["pointerdown", "pointermove", "keydown", "wheel", "touchmove"]) addEventListener(what, () => { last = Date.now(); }, { capture: true, passive: true });

const KEY = "orchy-fresh"; // what was reloaded for and from where, for the page that comes
const alone = () => (document.querySelector("[role=dialog], [role=menu]") || !getSelection()?.isCollapsed ? 300_000 : 20_000);
const safe = () => ![...holds].some((f) => f()) && (document.hidden || Date.now() - last > alone());

const place = () => (part() ? `${view()}/${part()}` : view()); // on a settings page, with its open section
export function reload() {
  sessionStorage.setItem(KEY, JSON.stringify({ for: next(), view: place() }));
  location.reload();
}

/** Reloads once it can, and puts the page back where it was after having done so. */
export function keepFresh() {
  const was: { for: string; view: string } | null = JSON.parse(sessionStorage.getItem(KEY) ?? "null");
  sessionStorage.removeItem(KEY);
  // The Mac's window goes on in the new app, which gets the page in its address.
  const url = new URL(location.href), told = url.searchParams.get("view");
  if (told) { url.searchParams.delete("view"); history.replaceState(history.state, "", url); }
  createEffect(() => { document.documentElement.dataset.view = place(); });
  const [page, ...section] = (was?.view ?? told ?? "").split("/");
  if (page === "crew") openCrew(); // from before it was in Room settings
  else if (page && page !== "cockpit") setView(page as View); // which was a screen until 2026-12-22
  if (section.length) setPart(section.join("/"));
  createEffect(() => {
    // One that comes back as it was isn't tried again.
    if (!outdated() || next() === was?.for) return;
    const look = () => { if (safe()) reload(); };
    const timer = setInterval(look, 2000);
    document.addEventListener("visibilitychange", look);
    onCleanup(() => { clearInterval(timer); document.removeEventListener("visibilitychange", look); });
  });
}
