import { For, Show, createMemo, createSignal, onCleanup, onMount } from "solid-js";
import { TaskState } from "../gen/orchy/v1/common_pb";
import { archived, command, rooms, search, switchRoom, type Found } from "../lib/conn";
import { agents } from "../lib/derive";
import { clock, money } from "../lib/look";
import { room, travel } from "../lib/state";
import { asOne, panel } from "../lib/steps";
import { all as themes, setTheme } from "../lib/theme";
import { openBrief } from "./Brief";
import { openCustomize } from "./Customize";
import { setOpen } from "./Detail";
import { focusComposer } from "./Stream";
import { home, screens, setView, small, type Screen, type View } from "../lib/view";

// What a phone has in place of Mission control's screens.
const pocket: [View, string][] = [["mission", "Now"], ["chat", "Chat"], ["tasks", "Tasks"], ["queue", "Queue"], ["team", "Crew: list"], ["desks", "Crew: desks"], ["constellation", "Crew: graph"], ["cockpit", "Crew: gauges"], ["recorder", "Replay"]];

type Item = { group: string; label: string; note?: string; run: () => void };
const [shown, setShown] = createSignal(false);
export const openPalette = () => setShown(true);

// ⌘K: every room, view, action, agent and task, and whatever was said in any
// room, archived ones included.
export default function Palette() {
  const [q, setQ] = createSignal("");
  const [at, setAt] = createSignal(0);
  const [found, setFound] = createSignal<Found[]>([]);
  let was: Element | null = null, timer: number | undefined;
  const close = () => { setShown(false); setQ(""); setFound([]); setAt(0); (was as HTMLElement)?.focus?.(); };
  panel("find", shown, (v) => { if (!v) close(); }, false);
  onMount(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); if (shown()) close(); else { was = document.activeElement; setShown(true); } }
    };
    addEventListener("keydown", key);
    onCleanup(() => { removeEventListener("keydown", key); clearTimeout(timer); });
  });
  const go = (id: string) => asOne(() => { switchRoom(id); setView(home()); });
  const items = createMemo<Item[]>(() => {
    const all: Item[] = [
      ...rooms().filter((r) => r.id !== room.id).map((r) => ({ group: "Rooms", label: r.name, note: r.needs ? `${r.needs} waiting on you` : r.goal, run: () => go(r.id) })),
      { group: "Go to", label: "All rooms", run: () => setView("fleet") },
      ...(small() ? pocket.map(([v, label]) => ({ group: "Go to", label, run: () => setView(v) })) : Object.entries(screens).map(([v, s]) => ({ group: "Go to", label: v === "mission" ? "Mission control" : s.label, note: s.about, run: () => setView(v as Screen) }))),
      { group: "Go to", label: "Work: the task graph", run: () => setView("work") },
      { group: "Go to", label: "Spend and models", run: () => setView("costs") },
      { group: "Go to", label: small() ? "Edit the crew" : "Crew", run: () => setView("crew") },
      { group: "Go to", label: small() ? "Room settings" : "Settings", run: () => setView("settings") },
      ...(small() ? [{ group: "Go to", label: "orchy settings", note: "every room's cap, keys", run: () => setView("app") }, { group: "Go to", label: "Phone and other devices", run: () => setView("devices") }] : []),
      { group: "Go to", label: "New room", run: () => setView("new") },
      { group: "Do", label: room.paused ? `Resume ${room.name}` : `Pause ${room.name}`, run: () => command(room.paused ? { case: "resumeRoom", value: {} } : { case: "pauseRoom", value: { reason: "" } }) },
      { group: "Do", label: "Customize", note: "theme, text size, cards", run: openCustomize },
      ...Object.keys(themes()).map((t) => ({ group: "Do", label: `Theme: ${t}`, run: () => setTheme(t) })),
      { group: "Do", label: "Brief me", note: "since you last looked", run: openBrief },
      ...room.queue.map((q) => ({ group: "Queue", label: q.text, note: "do it now", run: () => command({ case: "queueMarkUrgent", value: { itemId: q.id } }) })),
      { group: "Do", label: "Pause every room", run: () => command({ case: "pauseAll", value: {} }) },
      { group: "Do", label: "Resume every room", run: () => command({ case: "resumeAll", value: {} }) },
      ...agents().map((m) => ({ group: "Ask", label: m.name, note: "write to them", run: () => focusComposer(`@${m.name.toLowerCase()} `) })),
      ...[...room.taskOrder].reverse().map((id) => room.tasks[id]).map((t) => ({ group: "Tasks", label: `${t.id} ${t.title}`, note: TaskState[t.state].toLowerCase(), run: () => setOpen({ task: t.id }) })),
    ];
    if (q().trim()) all.push(
      ...[...room.decisions].reverse().map((d) => ({ group: "Decisions", label: d.what, note: "see it then", run: () => { setView(home()); travel(d.at); } })),
      ...[...room.runOrder].reverse().slice(0, 200).map((id) => room.runs[id]).map((r) => ({ group: "Runs", label: `${room.members[r.member]?.name ?? r.member} ${r.task || "turn"}`, note: `${clock(r.start)} · ${money(r.cost)}`, run: () => setOpen({ run: r.id }) })),
    );
    const words = q().toLowerCase().split(/\s+/).filter(Boolean);
    const fits = all.filter((x) => words.every((w) => `${x.group} ${x.label}`.toLowerCase().includes(w)));
    return [...(words.length ? fits : fits.filter((x) => !["Tasks", "Runs", "Decisions", "Queue"].includes(x.group))), ...found().map((f) => ({
      group: "Said", label: f.text.replace(/\s+/g, " ").slice(0, 110), note: `${f.actor} in ${f.name}, ${new Date(f.at).toLocaleDateString([], { day: "numeric", month: "short" })} ${clock(Date.parse(f.at))}`,
      run: () => (archived().some((r) => r.id === f.room) ? setView("new") : go(f.room)),
    }))];
  });
  const type = (s: string) => {
    setQ(s); setAt(0); clearTimeout(timer);
    if (s.trim().length < 2) { setFound([]); return; }
    timer = window.setTimeout(async () => { const got = await search(s); if (q() === s) setFound(got.slice(0, 12)); }, 150);
  };
  const choose = (i: number) => { const x = items()[i]; if (x) { close(); x.run(); } };
  const keys = (e: KeyboardEvent) => {
    const n = items().length;
    if (e.key === "Escape") close();
    else if (e.key === "ArrowDown") setAt((at() + 1) % Math.max(1, n));
    else if (e.key === "ArrowUp") setAt((at() - 1 + n) % Math.max(1, n));
    else if (e.key === "Enter") choose(at());
    else return;
    e.preventDefault(); e.stopPropagation();
    document.getElementById(`p-${at()}`)?.scrollIntoView({ block: "nearest" });
  };
  return (
    <Show when={shown()}>
      <div class="scrim" onClick={close} />
      <div class="palette" role="dialog" aria-modal="true" aria-label="Find anything">
        <input ref={(el) => queueMicrotask(() => el.focus())} placeholder="Find a room, task or action, or anything said" autocomplete="off" autocapitalize="none" role="combobox" aria-expanded="true" aria-controls="palette-list" aria-activedescendant={`p-${at()}`}
          value={q()} onInput={(e) => type(e.currentTarget.value)} onKeyDown={keys} />
        <div id="palette-list" role="listbox">
          <For each={items()} fallback={<p class="dim">Nothing matches.</p>}>{(x, i) => (
            <>
              <Show when={i() === 0 || items()[i() - 1].group !== x.group}><span class="lbl">{x.group}</span></Show>
              <button id={`p-${i()}`} role="option" aria-selected={at() === i()} tabindex="-1" onMouseMove={() => setAt(i())} onClick={() => choose(i())}><span>{x.label}</span><Show when={x.note}><span class="m">{x.note}</span></Show></button>
            </>
          )}</For>
        </div>
      </div>
    </Show>
  );
}
