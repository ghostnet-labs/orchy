import { For, Show, onCleanup, onMount } from "solid-js";
import { command, rooms, switchRoom } from "../lib/conn";
import { room } from "../lib/state";
import { home, isScreen, screens, setView, view, type Screen, type View } from "../lib/view";
import { browserWaits, hasBrowser } from "./Browser";
import { openCustomize } from "./Customize";

// On a page that isn't about one room.
const away = () => view() === "new" || view() === "fleet";

const views: [View, string][] = [["mission", "Mission control"], ["web", "Browser"], ["work", "Work"], ["costs", "Spend and models"], ["crew", "Crew"], ["settings", "Settings"]];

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
  const elsewhere = () => rooms().filter((r) => r.id !== room.id).reduce((n, r) => n + r.needs, 0);
  return (
    <nav class="tabs" aria-label="Rooms and views">
      <div class="roomtabs" role="tablist" aria-label="Rooms">
        <button class="roomtab" aria-pressed={view() === "fleet"} onClick={() => setView("fleet")}>All rooms <span class="m key">⌘0</span></button>
        <For each={rooms()}>{(r, i) => (
          <button role="tab" aria-selected={r.id === room.id && !away()} class="roomtab" onClick={() => { switchRoom(r.id); if (away()) setView(home()); }}
            style={{ "border-top-color": r.id === room.id && !away() ? r.colour : "transparent", opacity: r.paused ? 0.55 : 1 }}
            title={r.goal ? `${r.name}: ${r.goal}` : r.name}>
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
      <Show when={isScreen(view())}>
        <label class="layout" title={screens[view() as Screen].about}><span class="lbl">View</span>
          <select aria-label="View" onChange={(e) => setView(e.currentTarget.value as Screen)}>
            <For each={Object.entries(screens)}>{([v, s]) => <option value={v} selected={view() === v}>{s.label}</option>}</For>
          </select>
        </label>
      </Show>
      <div class="views" role="tablist" aria-label="Views">
        <For each={views.filter(([v]) => v !== "web" || hasBrowser())}>{([v, label]) => (
          <button role="tab" aria-selected={view() === v || (v === "mission" && isScreen(view()))} onClick={() => setView(v === "mission" ? home() : v)}>{label}<Show when={v === "web" && browserWaits()}><span class="webdot" style={{ background: "var(--lime)", "margin-left": "6px" }} title="You have it" /></Show></button>
        )}</For>
        <button class="tune" aria-label="Customize" title="Theme, text size and cards" onClick={openCustomize}>◐</button>
      </div>
      </div>
    </nav>
  );
}
