import { For, Show, createSignal, onCleanup, onMount } from "solid-js";
import { command, place, rooms, switchRoom } from "../lib/conn";
import { room } from "../lib/state";
import { home, isScreen, screens, setView, view, type Screen, type View } from "../lib/view";
import { browserWaits, hasBrowser } from "./Browser";

// On a page that isn't about one room.
const away = () => view() === "new" || view() === "fleet";

const views: [View, string][] = [["web", "Browser"], ["work", "Work"], ["costs", "Spend and models"], ["crew", "Crew"], ["settings", "Settings"]];

// Mission control's tab, with an arrow beside it that opens a menu of the
// ways it can look (lib/view.ts). The menu is placed on the page itself, as the
// tab row scrolls sideways when narrow and would cut it off.
function MissionTab() {
  const [open, setOpen] = createSignal(false);
  const [at, setAt] = createSignal({ top: 0, left: 0 });
  let arrow!: HTMLButtonElement, menu: HTMLDivElement | undefined;
  const items = () => [...(menu?.querySelectorAll<HTMLButtonElement>("button") ?? [])];
  const show = (focusFirst: boolean) => {
    const r = arrow.getBoundingClientRect();
    const w = Math.min(270, innerWidth - 16); // as wide as .mcmenu; under the arrow, but always on screen
    setAt({ top: r.bottom + 6, left: Math.min(Math.max(8, r.right - w), innerWidth - w - 8) });
    setOpen(true);
    if (focusFirst) queueMicrotask(() => (items().find((b) => b.getAttribute("aria-checked") === "true") ?? items()[0])?.focus());
  };
  const close = (refocus = false) => { setOpen(false); if (refocus) arrow.focus(); };
  const pick = (v: Screen) => { setView(v); close(true); };
  onMount(() => {
    const away = (e: PointerEvent) => { if (open() && !menu?.contains(e.target as Node) && !arrow.contains(e.target as Node)) close(); };
    const gone = () => close();
    addEventListener("pointerdown", away);
    addEventListener("resize", gone);
    onCleanup(() => { removeEventListener("pointerdown", away); removeEventListener("resize", gone); });
  });
  const keys = (e: KeyboardEvent) => {
    const all = items(), i = all.indexOf(document.activeElement as HTMLButtonElement);
    const go = (n: number) => { e.preventDefault(); all[(n + all.length) % all.length]?.focus(); };
    if (e.key === "ArrowDown") go(i + 1);
    else if (e.key === "ArrowUp") go(i - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(all.length - 1);
    else if (e.key === "Escape") { e.preventDefault(); close(true); }
    else if (e.key === "Tab") close();
  };
  const on = () => isScreen(view());
  return (
    <span class="mc" classList={{ on: on() }}>
      <button role="tab" aria-selected={on()} onClick={() => setView(home())}>
        Mission control<Show when={home() !== "mission"}><span class="mcnow"> · {screens[home()].label}</span></Show>
      </button>
      <button ref={arrow} class="mcarrow" aria-label="How Mission control looks" aria-haspopup="menu" aria-expanded={open()}
        onClick={() => (open() ? close() : show(false))} onKeyDown={(e) => { if (e.key === "ArrowDown") { e.preventDefault(); show(true); } }} />
      <Show when={open()}>
        <div ref={menu} class="mcmenu" role="menu" aria-label="How Mission control looks" style={{ top: `${at().top}px`, left: `${at().left}px` }} onKeyDown={keys}>
          <For each={Object.entries(screens)}>{([v, s]) => (
            <button role="menuitemradio" aria-checked={home() === v} onClick={() => pick(v as Screen)}><b>{s.label}</b><span>{s.about}</span></button>
          )}</For>
        </div>
      </Show>
    </span>
  );
}

// Room tabs (⌘1–⌘9), each with its decisions waiting and whether it is behind
// or paused, and the views of the room on screen.
export default function Tabs() {
  onMount(() => {
    const key = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
      const n = Number(e.key);
      const target = rooms()[n - 1];
      if (e.key === "0") { e.preventDefault(); setView("fleet"); }
      if (n >= 1 && n <= 9 && target) { e.preventDefault(); switchRoom(target.id); if (away()) setView(home()); }
    };
    addEventListener("keydown", key);
    onCleanup(() => removeEventListener("keydown", key));
  });
  // A room's tab is dragged along the row to its place; the others make way.
  const [held, setHeld] = createSignal<{ id: string; by: number; to: number; width: number } | null>(null);
  let dragged = false; // so that letting go doesn't also open the room
  const grab = (e: PointerEvent, id: string) => {
    dragged = false;
    if (e.button !== 0 || e.pointerType === "touch" || rooms().length < 2) return;
    const row = (e.currentTarget as HTMLElement).parentElement!;
    const boxes = [...row.querySelectorAll<HTMLElement>("[role=tab]")].map((el) => el.getBoundingClientRect());
    const from = rooms().findIndex((r) => r.id === id), mine = boxes[from];
    const move = (m: PointerEvent) => {
      const by = Math.max(boxes[0].left - mine.left, Math.min(boxes.at(-1)!.right - mine.right, m.clientX - e.clientX));
      if (!held() && Math.abs(m.clientX - e.clientX) < 5) return;
      dragged = true;
      // One is passed once the edge that leads is over its middle.
      const to = boxes.filter((b, i) => i !== from && b.left + b.width / 2 < (i < from ? mine.left : mine.right) + by).length;
      setHeld({ id, by, to, width: mine.width + 2 });
    };
    const done = (keep: boolean) => {
      const h = held();
      stop.abort(); setHeld(null);
      if (keep && h && h.to !== from) place(id, h.to);
    };
    const stop = new AbortController(), on = { signal: stop.signal };
    addEventListener("pointermove", move, on); addEventListener("pointerup", () => done(true), on); addEventListener("pointercancel", () => done(false), on);
    addEventListener("keydown", (k) => { if (k.key === "Escape") { k.stopPropagation(); done(false); } }, { ...on, capture: true });
  };
  const shift = (id: string, i: number) => {
    const h = held();
    if (!h) return undefined;
    if (h.id === id) return `translateX(${h.by}px)`;
    const from = rooms().findIndex((r) => r.id === h.id);
    return i > from && i <= h.to ? `translateX(${-h.width}px)` : i < from && i >= h.to ? `translateX(${h.width}px)` : "translateX(0)";
  };
  const elsewhere = () => rooms().filter((r) => r.id !== room.id).reduce((n, r) => n + r.needs, 0);
  return (
    <nav class="tabs" aria-label="Rooms and views">
      <div class="roomtabs" role="tablist" aria-label="Rooms">
        <button class="roomtab all" aria-pressed={view() === "fleet"} onClick={() => setView("fleet")}>All rooms<span class="m key">⌘0</span></button>
        <For each={rooms()}>{(r, i) => (
          <button role="tab" aria-selected={r.id === room.id && !away()} class="roomtab" classList={{ held: held()?.id === r.id, makeway: !!held() && held()!.id !== r.id }} onPointerDown={(e) => grab(e, r.id)} onClick={() => { if (dragged) return; switchRoom(r.id); if (away()) setView(home()); }}
            style={{ transform: shift(r.id, i()), "border-top-color": r.id === room.id && !away() ? r.colour : "transparent", opacity: r.paused ? 0.55 : 1 }}
            title={(r.goal ? `${r.name}: ${r.goal}` : r.name) + (rooms().length > 1 ? "\nDrag to reorder. The first room gets the shared daily cap first." : "")}>
            <span class="swatch" style={{ background: r.colour }} />
            {r.name}
            <Show when={r.needs}><span class="needsbadge m">{r.needs}</span></Show>
            <Show when={r.paused}><span class="m flag">paused</span></Show>
            <Show when={!r.paused && r.behind}><span class="m flag" style={{ color: "var(--amber)" }}>behind</span></Show>
            <span class="m key">⌘{i() + 1}</span>
          </button>
        )}</For>
        <button class="roomtab" aria-pressed={view() === "new"} onClick={() => setView(view() === "new" ? home() : "new")} title="Make a new room">+ New room</button>
      </div>
      <Show when={elsewhere()}>
        <span class="m elsewhere">{elsewhere()} waiting in other rooms</span>
      </Show>
      <Show when={rooms().length > 1}>
        <button class="m pauseall" onClick={() => command(rooms().every((r) => r.paused) ? { case: "resumeAll", value: {} } : { case: "pauseAll", value: {} })}>
          {rooms().every((r) => r.paused) ? "Resume all" : "Pause all"}
        </button>
      </Show>
      <div class="viewbar">
      <div class="views" role="tablist" aria-label="Views">
        <MissionTab />
        <For each={views.filter(([v]) => v !== "web" || hasBrowser())}>{([v, label]) => (
          <button role="tab" aria-selected={view() === v} onClick={() => setView(v)}>{label}<Show when={v === "web" && browserWaits()}><span class="webdot" style={{ background: "var(--lime)", "margin-left": "6px" }} title="You have it" /></Show></button>
        )}</For>
      </div>
      </div>
    </nav>
  );
}
