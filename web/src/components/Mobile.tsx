import { For, Show, createEffect, createSignal, on, onCleanup, onMount, type JSX } from "solid-js";
import { MemberState, Role, TaskState } from "../gen/orchy/v1/common_pb";
import { command, online, rooms, switchRoom, type Action } from "../lib/conn";
import { agents, capToday, followed, goalEta, goalOver, goalTasks, nextOf, now, progressOf, runOf, setPicked, spentToday } from "../lib/derive";
import { clock, hueOf, money, plural, roleName, stateName } from "../lib/look";
import { looking, room, travel, type Member } from "../lib/state";
import { back, home, onPocket, over, openTab, setView, setWatching, tab, tabs, view, watching, type Tab, type View } from "../lib/view";
import { missed, openBrief } from "./Brief";
import { browserWaits, hasBrowser } from "./Browser";
import { Changes } from "./Changes";
import { Board } from "./Crew";
import { openCustomize } from "./Customize";
import { open as detail } from "./Detail";
import { openPalette } from "./Palette";
import { PhoneSetup } from "./Phone";
import { asOne, panel } from "../lib/steps";
import { tell, toast } from "../lib/toast";
import { Noticed, Queue } from "./Queue";
import Recorder from "./Recorder";
import { LiveRun, NeedsYou } from "./Right";
import { FilterPick, Stream, focusComposer } from "./Stream";

const paths = {
  now: "M3 12h4l3-8 4 16 3-8h4", chat: "M4 5h16v11H9l-5 4z", work: "M4 6h2M4 12h2M4 18h2M10 6h10M10 12h10M10 18h10",
  crew: "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c0-3.6 2.9-6 6.5-6s6.5 2.4 6.5 6M16 4.5a3.5 3.5 0 0 1 0 6.5M18 14.5c2.2.8 3.5 2.8 3.5 5.5",
  more: "M4 7h16M4 12h16M4 17h16", find: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM16.2 16.2L21 21", back: "M15 5l-7 7 7 7", down: "M6 9l6 6 6-6", right: "M9 5l7 7-7 7", close: "M6 6l12 12M18 6L6 18",
  spend: "M12 3v18M16.5 7.5C16 6 14.3 5.2 12 5.2c-2.6 0-4.5 1.2-4.5 3.2 0 4.4 9.5 2.2 9.5 6.8 0 2-2 3.4-5 3.4-2.6 0-4.5-1-5-2.8", replay: "M4 12a8 8 0 1 0 2.6-5.9M4 4v4.5h4.5M12 8v4.5l3 2",
  settings: "M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4", pause: "M9 5v14M15 5v14", play: "M7 5l12 7-12 7z", add: "M12 5v14M5 12h14", rooms: "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z",
  look: "M12 4a8 8 0 1 0 0 16zM12 4a8 8 0 0 1 0 16", devices: "M8 3h8v18H8zM11 18h2", edit: "M4 20h4L19 9l-4-4L4 16z", web: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM4 12h16M12 4c5 5 5 11 0 16M12 4c-5 5-5 11 0 16",
};
const Icon = (p: { n: keyof typeof paths }) => <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d={paths[p.n]} /></svg>;

const names: Partial<Record<View, string>> = {
  chat: "Chat", more: "More", recorder: "Replay", costs: "Spend and models", crew: "Edit the crew", settings: "Room settings", app: "orchy settings", devices: "Phone and other devices", fleet: "All rooms", new: "New room", web: "Browser",
};
const tabNames: Record<Tab, string> = { now: "Now", chat: "Chat", work: "Work", crew: "Crew", more: "More" };
const segments: Partial<Record<Tab, [View, string][]>> = {
  work: [["tasks", "Tasks"], ["queue", "Queue"], ["work", "Graph"]],
  crew: [["team", "List"], ["desks", "Desks"], ["constellation", "Graph"], ["cockpit", "Gauges"]],
};

const waitingElsewhere = () => rooms().filter((r) => r.id !== room.id && r.needs);
const elsewhere = () => waitingElsewhere().reduce((n, r) => n + r.needs, 0);
const here = () => rooms().find((r) => r.id === room.id)?.needs ?? 0;
const pause = async () => { const was = room.paused, r = await command(was ? { case: "resumeRoom", value: {} } : { case: "pauseRoom", value: { reason: "" } }); tell(r.ok ? `${room.name} ${was ? "carries on" : "is paused"}` : r.message); };
const allPaused = () => rooms().every((r) => r.paused);
const pauseAll = async () => { const was = allPaused(), r = await command({ case: was ? "resumeAll" : "pauseAll", value: {} } as Action); tell(r.ok ? (was ? "Every room carries on" : "Every room is paused") : r.message); };
const director = () => agents().find((m) => m.role === Role.DIRECTOR)?.name ?? "the Director";

// Opens a room on the tab you are on, or on Now from a page that was the other room's.
const enter = (id: string) => { const stay = !over() && tab() !== "more"; asOne(() => { switchRoom(id); if (!stay) setView(home()); }); };

// What rises from the bottom, over the page.
function Sheet(p: { label: string; close: () => void; children: JSX.Element }) {
  onMount(() => {
    const was = document.activeElement as HTMLElement | null;
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape" && !detail()) p.close(); };
    addEventListener("keydown", esc);
    onCleanup(() => { removeEventListener("keydown", esc); was?.focus?.({ preventScroll: true }); });
  });
  // It follows a finger pulling its top down, and shuts if pulled far enough.
  let sheet!: HTMLElement;
  const grab = (e: PointerEvent) => {
    if ((e.target as Element).closest("button")) return;
    const el = e.currentTarget as HTMLElement, from = e.clientY;
    el.setPointerCapture(e.pointerId);
    const move = (m: PointerEvent) => { sheet.style.transform = `translateY(${Math.max(0, m.clientY - from)}px)`; };
    const up = (m: PointerEvent) => {
      el.removeEventListener("pointermove", move); el.removeEventListener("pointerup", up); el.removeEventListener("pointercancel", up);
      if (m.clientY - from > 80) p.close(); else sheet.style.transform = "";
    };
    el.addEventListener("pointermove", move); el.addEventListener("pointerup", up); el.addEventListener("pointercancel", up);
  };
  return (
    <>
      <div class="scrim low" onClick={p.close} />
      <aside class="sheet" ref={sheet} role="dialog" aria-modal="true" aria-label={p.label}>
        <header onPointerDown={grab}><h2>{p.label}</h2><button class="icbtn" aria-label="Close" ref={(el) => queueMicrotask(() => el.focus())} onClick={p.close}><Icon n="close" /></button></header>
        {p.children}
      </aside>
    </>
  );
}

// Drops from the room's name, over the page. The name again, or anywhere else, shuts it.
function RoomMenu(p: { close: () => void }) {
  const go = (f: () => void) => { p.close(); f(); };
  onMount(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape") p.close(); };
    addEventListener("keydown", esc);
    onCleanup(() => removeEventListener("keydown", esc));
  });
  return (
    <nav class="roommenu" id="rooms" aria-label="Rooms">
      <For each={rooms()}>{(r) => (
        <button class="mrow" aria-current={r.id === room.id ? "true" : undefined} onClick={() => go(() => enter(r.id))}>
          <span class="swatch" style={{ background: r.colour }} />
          <span class="grow2"><b>{r.name}</b><span class="note one">{r.goal || "No goal"}</span></span>
          <Show when={r.needs}><span class="needsbadge">{r.needs}</span></Show>
          <span class="note" classList={{ warn: r.paused || r.behind }}>{r.paused ? "Paused" : r.behind ? "Behind" : r.busy ? "Working" : "Idle"}</span>
        </button>
      )}</For>
      <Row n="rooms" label="All rooms" go={() => go(() => setView("fleet"))} />
      <Row n="add" label="New room" go={() => go(() => setView("new"))} />
    </nav>
  );
}

// An agent's run, live, and the ways to change it.
function Watch() {
  const who = () => room.members[watching()];
  createEffect(on(() => room.id, () => setWatching(""), { defer: true }));
  return (
    <Sheet label={who()?.name ?? "Live run"} close={() => setWatching("")}>
      <Show when={followed()?.member === watching()} fallback={<>
        <p class="note">{roleName[who()?.role ?? 0]}. They haven't been needed yet.</p>
        <button class="chip" onClick={() => focusComposer(`@${who()!.name.toLowerCase()} `)}>Message {who()?.name}</button></>}><LiveRun /></Show>
    </Sheet>
  );
}

// Each agent, what they are on and how it goes. Tap one to watch their run.
function Team() {
  const watch = (m: Member) => {
    const run = runOf(m.id) ?? room.runOrder.map((id) => room.runs[id]).filter((r) => r.member === m.id).at(-1);
    setPicked(run?.id ?? "");
    setWatching(m.id);
  };
  return (
    <section class="rows" aria-label="Crew">
      <For each={agents()} fallback={<p class="note pad">Nobody is in this room yet.</p>}>{(m) => {
        const task = () => room.tasks[runOf(m.id)?.task ?? ""], prog = () => progressOf(m.id);
        const state = () => (m.state === MemberState.WAITING_ON_YOU ? { t: "Needs you", c: "var(--lime)" } : task()?.behindMin ? { t: `+${task()!.behindMin} min`, c: "var(--amber)" } : { t: stateName[m.state], c: runOf(m.id) ? "var(--green)" : "var(--fg-3)" });
        const doing = () => (m.state === MemberState.WAITING_ON_YOU ? "Waiting for your answer" : task() ? `${task()!.id} ${task()!.title}` : nextOf(m.id) ? `Next: ${nextOf(m.id)}` : roleName[m.role]);
        const eta = () => (runOf(m.id) && room.status[m.id]?.eta ? `${room.status[m.id]!.eta > now() ? "Ready" : "Was due"} ${clock(room.status[m.id]!.eta)}` : "");
        return (
          <button class="mrow" onClick={() => watch(m)}>
            <span class="tile" classList={{ breathe: m.state === MemberState.WORKING }} style={{ background: hueOf(m) }}>{m.name[0]}</span>
            <span class="grow2"><b>{m.name}</b><span class="note one">{doing()}</span>
              <Show when={runOf(m.id) && prog().p}><span class="bar"><span class="run" style={{ width: `${Math.round(prog().p * 100)}%`, "background-color": prog().over ? "var(--amber)" : hueOf(m) }} /></span></Show></span>
            <span class="note ends2"><span style={{ color: state().c }}>{state().t}</span><Show when={eta()}><span>{eta()}</span></Show></span>
          </button>
        );
      }}</For>
    </section>
  );
}

const colour: Record<number, string> = { [TaskState.DONE]: "var(--green)", [TaskState.REVIEW]: "var(--violet)", [TaskState.DOING]: "var(--amber)", [TaskState.BLOCKED]: "var(--red)" };
function GoalCard() {
  const done = () => goalTasks().filter((t) => t.state === TaskState.DONE).length;
  const late = () => Math.max(0, ...goalTasks().filter((t) => t.state !== TaskState.DONE).map((t) => t.behindMin));
  return (
    <Show when={room.goal} fallback={
      <section class="pnl goalcard" aria-label="Goal"><b>No goal yet</b><span class="note">Tell {director()} what you want done.</span><button class="chip" onClick={() => focusComposer("")}>Ask for something</button></section>
    }>
      <section class="pnl goalcard" aria-label="Goal">
        <button class="cover" aria-label="See its tasks" onClick={() => setView("tasks")} />
        <div class="split"><span class="lbl">{goalOver() ? "Last goal" : "Goal"}</span><Show when={goalTasks().length}><span class="note" style={{ color: late() ? "var(--amber)" : "var(--green)" }}>{goalOver() ? "Done" : late() ? `${late()} min behind` : "On time"}</span></Show><span class="more on" /></div>
        <h2>{room.goal!.title}</h2>
        <div class="segs" aria-hidden="true"><For each={goalTasks()}>{(t) => <span class="seg"><span classList={{ run: t.state === TaskState.DOING }} style={{ width: t.state === TaskState.TODO ? "0%" : "100%", "background-color": colour[t.state] }} /></span>}</For></div>
        <span class="note">{goalTasks().length ? `${done()} of ${plural(goalTasks().length, "task")} done` : "Being planned"}{goalEta() ? `, ${goalEta() > now() ? "ready about" : "was due about"} ${clock(goalEta())}` : ""}</span>
      </section>
    </Show>
  );
}

// The page a phone opens on: what waits for you, then how it goes.
function Now() {
  const other = () => (waitingElsewhere().length === 1 ? waitingElsewhere()[0] : undefined);
  return (
    <>
      <PhoneSetup />
      <Show when={room.paused}><section class="pnl goalcard"><b>{room.name} is paused</b><span class="note">Nothing runs until you resume it.</span><button class="chip" onClick={pause}>Resume</button></section></Show>
      <NeedsYou />
      <Show when={elsewhere()}><button class="mrow alone" onClick={() => (other() ? enter(other()!.id) : setView("fleet"))}><span class="needsbadge">{elsewhere()}</span><span class="grow2">Waiting in {other()?.name ?? "other rooms"}</span><Icon n="right" /></button></Show>
      <GoalCard />
      <Team />
      <button class="mrow alone" onClick={openBrief}><span class="grow2">Since you last looked<span class="note">{missed() ? `${missed()} new` : "Nothing new"}</span></span><Icon n="right" /></button>
    </>
  );
}

function Row(p: { n: keyof typeof paths; label: string; note?: string; dot?: boolean; go: () => void }) {
  return <button class="mrow" onClick={p.go}><Icon n={p.n} /><span class="grow2">{p.label}</span><Show when={p.dot}><span class="webdot" style={{ background: "var(--lime)" }} title="You have it" /></Show><span class="note">{p.note}</span></button>;
}

// Everything that isn't a tab.
function More() {
  return (
    <>
      <span class="lbl">In {room.name}</span>
      <section class="rows" aria-label={`In ${room.name}`}>
        <Show when={hasBrowser()}><Row n="web" label="Browser" dot={browserWaits()} go={() => setView("web")} /></Show>
        <Row n="spend" label="Spend and models" note={`${money(spentToday())} of ${money(capToday() / 1e6)}`} go={() => setView("costs")} />
        <Row n="replay" label="Replay" go={() => setView("recorder")} />
        <Row n="edit" label="Edit the crew" go={() => setView("crew")} />
        <Row n="settings" label="Room settings" go={() => setView("settings")} />
        <Row n={room.paused ? "play" : "pause"} label={room.paused ? "Resume this room" : "Pause this room"} go={pause} />
      </section>
      <span class="lbl">Every room</span>
      <section class="rows" aria-label="Every room">
        <Row n="rooms" label="All rooms" note={String(rooms().length)} go={() => setView("fleet")} />
        <Row n="add" label="New room" go={() => setView("new")} />
        <Row n="look" label="Look and text size" go={openCustomize} />
        <Row n="devices" label="Phone and other devices" go={() => setView("devices")} />
        <Row n="settings" label="orchy settings" go={() => setView("app")} />
        <Row n={allPaused() ? "play" : "pause"} label={allPaused() ? "Resume every room" : "Pause every room"} go={pauseAll} />
      </section>
    </>
  );
}

// orchy on a phone: which room and page you are on at the top, one page, and
// five tabs at the bottom. The pages every size has come in as children.
export default function Mobile(p: { children: JSX.Element }) {
  const [picking, setPicking] = createSignal(false);
  const [typing, setTyping] = createSignal(false);
  let body!: HTMLDivElement;
  // Each page is where it was left; a page opened over a tab starts at its top.
  const left: Record<string, number> = {}, place = () => `${room.id} ${view()}`;
  createEffect(on(place, (at) => body.scrollTo(0, over() ? 0 : left[at] ?? 0), { defer: true }));
  panel("watch", watching, setWatching, "");
  const go = (t: Tab) => (tab() === t && !over() ? body.scrollTo({ top: 0, behavior: "smooth" }) : openTab(t));
  // The page ends where the keyboard starts, and the tabs make room for it.
  onMount(() => {
    const v = visualViewport;
    if (!v) return;
    const fit = () => {
      if (v.scale > 1.01) return; // zoomed in by hand
      const root = document.documentElement;
      let full = root.clientHeight; // not innerHeight, which on an iPhone shrinks with the keyboard
      if (root.classList.contains("homeapp")) {
        // Once a keyboard has been up there, iOS goes on giving a shorter height
        // until the app is closed, so the tallest it has given is the screen's.
        const key = `orchy-full-${v.width}`;
        full = Math.max(v.height, Number(sessionStorage.getItem(key)));
        sessionStorage.setItem(key, String(full));
        root.style.setProperty("--full", `${full}px`);
      }
      const under = full - v.height;
      setTyping(under > 120);
      for (const [name, px] of [["--tall", v.height], ["--under", under]] as const) if (typing()) root.style.setProperty(name, `${px}px`); else root.style.removeProperty(name);
      scrollTo(0, 0);
      seen();
    };
    // What is written in stays above the keyboard; the box in the chat always is.
    const seen = () => {
      const el = document.activeElement;
      if (typing() && el?.matches("input, select, textarea") && el.id !== "composer") requestAnimationFrame(() => { el.scrollIntoView({ block: "center" }); scrollTo(0, 0); });
    };
    // Typing before the keyboard is all the way up has iOS push the page off the
    // top. It never scrolls as a whole, so it can always go back.
    const settle = () => { if (v.scale <= 1.01 && (scrollY || v.offsetTop)) scrollTo(0, 0); };
    fit();
    v.addEventListener("resize", fit);
    v.addEventListener("scroll", settle);
    addEventListener("scroll", settle);
    document.addEventListener("focusin", seen);
    onCleanup(() => {
      v.removeEventListener("resize", fit); v.removeEventListener("scroll", settle); removeEventListener("scroll", settle); document.removeEventListener("focusin", seen);
      for (const x of ["--tall", "--under", "--full"]) document.documentElement.style.removeProperty(x);
    });
  });
  const live = () => (!online() ? { t: "Offline", c: "var(--red)" } : room.paused ? { t: "Paused", c: "var(--amber)" } : { t: "Live", c: "var(--lime)" });
  const any = () => rooms().length > 0;
  const title = () => (!any() ? "New room" : names[view()] ?? tabNames[tab()]);
  return (
    <>
      <header class="mtop" classList={{ picking: picking() }}>
        <button class="mroom" onClick={() => setPicking(!picking())} disabled={!any()} aria-expanded={picking()} aria-controls="rooms" aria-label={any() ? `Switch room, now in ${room.name}` : "orchy"}>
          <Show when={any()} fallback={<b>orchy</b>}><span class="swatch" style={{ background: room.colour }} /><b class="one">{room.name}</b><Icon n="down" />
            <Show when={elsewhere()}><span class="needsbadge">{elsewhere()}</span></Show></Show>
        </button>
        <Show when={looking()} fallback={<span class="mlive" role="status" style={{ color: live().c }}>{live().t}</span>}>
          <button class="chip then" onClick={() => travel(0)}>{clock(now())}, back to now</button>
        </Show>
        <button class="icbtn" aria-label="Find" onClick={openPalette}><Icon n="find" /></button>
        <Show when={picking()}><RoomMenu close={() => setPicking(false)} /></Show>
      </header>
      <Show when={picking()}><div class="scrim low" onClick={() => setPicking(false)} /></Show>
      <div class="mhead" hidden={typing() && view() === "chat"}>
        <Show when={over() && any()}><button class="icbtn" aria-label="Back" onClick={back}><Icon n="back" /></button></Show>
        <h1>{title()}</h1>
        <Show when={view() === "chat"}><FilterPick /></Show>
      </div>
      <Show when={!over() && segments[tab()]}>{(list) => (
        <div class="segbar" role="tablist" aria-label={tabNames[tab()]}><For each={list()}>{([v, label]) => <button role="tab" aria-selected={view() === v} onClick={() => setView(v)}>{label}</button>}</For></div>
      )}</Show>
      <div class="mbody" classList={{ talking: view() === "chat" }} ref={body} onScroll={() => { left[place()] = body.scrollTop; }}>
        <Show when={any() && onPocket()} fallback={p.children}>
          <Show when={view() === "mission"}><Now /></Show>
          <Show when={view() === "chat"}><Stream /></Show>
          <Show when={view() === "tasks"}><Board /><Changes /></Show>
          <Show when={view() === "queue"}><Queue /><Noticed /></Show>
          <Show when={view() === "team"}><Team /></Show>
          <Show when={view() === "recorder"}><Recorder /><Stream quiet /></Show>
          <Show when={view() === "more"}><More /></Show>
        </Show>
        <Show when={tab() === "crew" && !over()}><button class="mrow alone" onClick={() => setView("crew")}><span class="grow2">Edit the crew<span class="note">Models, effort and instructions</span></span><Icon n="right" /></button></Show>
      </div>
      <Show when={any() && !typing()}>
        <nav class="tabbar" aria-label="Main"><For each={Object.keys(tabs) as Tab[]}>{(t) => (
          <button aria-current={tab() === t ? "page" : undefined} onClick={() => go(t)}>
            <Icon n={t} />{tabNames[t]}<Show when={t === "now" && here()}><span class="needsbadge">{here()}</span></Show>
          </button>
        )}</For></nav>
      </Show>
      <Show when={watching()}><Watch /></Show>
      <div class="toast" classList={{ up: !!toast() }} role="status">{toast()}</div>
    </>
  );
}
