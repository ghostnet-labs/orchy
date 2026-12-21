import { For, Show, createSignal, onCleanup, onMount } from "solid-js";
import { place, rooms, switchRoom } from "../lib/conn";
import { room } from "../lib/state";
import { away, home, setView, view } from "../lib/view";

// The top row is orchy's: every room (⌘0), a tab for each (⌘1–⌘9) with its
// decisions waiting and whether it is behind or paused, a new one, and the
// settings that hold for all of them. What belongs to the room on screen is in
// the row under it (RoomBar.tsx).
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
    <header class="tabs">
      <div class="brand">
        <svg width="20" height="20" viewBox="0 0 20 20" fill="none" aria-hidden="true">
          <circle cx="10" cy="10" r="2.5" fill="var(--lime)" /><circle cx="10" cy="10" r="8" stroke="var(--fg)" stroke-width="1.2" /><circle cx="18" cy="10" r="1.6" fill="var(--fg)" />
        </svg>
        orchy
      </div>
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
      <button class="roomtab allset" aria-pressed={view() === "app" || view() === "devices"} onClick={() => setView("app")} title="For every room, and for this Mac"><svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4" /></svg>orchy settings</button>
    </header>
  );
}
