import { For, Show, createMemo, createSignal, onCleanup, onMount } from "solid-js";
import { TaskState } from "../gen/orchy/v1/common_pb";
import { online } from "../lib/conn";
import { capToday, goalEta, goalTasks, now, spentToday } from "../lib/derive";
import { clock, money } from "../lib/look";
import { home, isScreen, screens, setView, view, type Screen, type View } from "../lib/view";
import { browserWaits, hasBrowser } from "./Browser";
import { looking, room } from "../lib/state";
import { missed, openBrief } from "./Brief";

const segColour: Record<number, string> = {
  [TaskState.DONE]: "var(--green)", [TaskState.REVIEW]: "var(--violet)", [TaskState.DOING]: "var(--amber)",
  [TaskState.BLOCKED]: "var(--red)", [TaskState.TODO]: "transparent",
};

const views: [View, string][] = [["web", "Browser"], ["work", "Work"], ["costs", "Spend and models"], ["crew", "Crew"], ["settings", "Room settings"]];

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

// The room on screen: the ways to look at it, its goal, what it spends, and
// what is new in it. A page that isn't about one room goes without.
export default function RoomBar() {
  const done = createMemo(() => goalTasks().filter((t) => t.state === TaskState.DONE).length);
  const pct = () => (goalTasks().length ? Math.round((100 * done()) / goalTasks().length) : 0);
  const cap = () => capToday() / 1e6;
  const capPct = () => (cap() ? Math.min(100, (100 * spentToday()) / cap()) : 0);

  return (
    <nav class="top" aria-label={room.name}>
      <div class={`live m ${online() ? "" : "off"}`} role="status">
        <span class={`dot ${online() && !room.paused ? "pulse" : ""}`} />
        {looking() ? "THEN" : !online() ? "OFFLINE" : room.paused ? "PAUSED" : "LIVE"} {clock(now(), true)}
      </div>
      <div class="views" role="tablist" aria-label="Views">
        <MissionTab />
        <For each={views.filter(([v]) => v !== "web" || hasBrowser())}>{([v, label]) => (
          <button role="tab" aria-selected={view() === v} onClick={() => setView(v)}>{label}<Show when={v === "web" && browserWaits()}><span class="webdot" style={{ background: "var(--lime)", "margin-left": "6px" }} title="You have it" /></Show></button>
        )}</For>
      </div>
      <div class="aside">
      <Show when={room.goal}>
        <div class="goal" title={room.goal!.title} aria-label={`Goal ${room.goal!.title}, ${pct()}% done`}>
          <span style={{ "font-weight": 600 }}>{room.goal!.title}</span>
          <div class="segs">
            <For each={goalTasks()}>{(t) => (
              <span class="seg" title={`${t.id} ${t.title}`} style={{ background: t.state === TaskState.DOING && t.behindMin > 0 ? "color-mix(in srgb, var(--amber) 20%, transparent)" : undefined }}>
                <span class={t.state === TaskState.DOING ? "run" : "grow"} style={{
                  width: t.state === TaskState.TODO ? "0%" : t.state === TaskState.DOING ? "60%" : "100%",
                  "background-color": segColour[t.state] ?? "transparent",
                }} />
              </span>
            )}</For>
          </div>
          <span class="m" style={{ "font-size": "12.5px", color: "var(--fg-3)" }}>{pct()}%{goalEta() ? ` · ${goalEta() > now() ? "ready" : "was due"} ${clock(goalEta())}` : ""}</span>
        </div>
      </Show>
      <button class="meters" onClick={() => setView("costs")} title="Spend and models">
        Today <b>{money(spentToday())}</b><span class="dim">of {money(cap())}</span>
        <span class="bar" style={{ width: "72px" }}><span class="grow" style={{ width: `${capPct()}%`, background: capPct() > 85 ? "var(--amber)" : "var(--lime)" }} /></span>
      </button>
      <Show when={room.id}><button class="chip" onClick={openBrief} title="What happened since you last looked">Brief me<Show when={missed()}><span class="m count">{missed()}</span></Show></button></Show>
      </div>
    </nav>
  );
}
