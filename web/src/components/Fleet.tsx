import { asOne } from "../lib/steps";
import { For, Show, createResource, createSignal, onCleanup } from "solid-js";
import { ApprovalAnswer } from "../gen/orchy/v1/events_pb";
import { MemberState } from "../gen/orchy/v1/common_pb";
import { cap, command, place, rooms, switchRoom, type Action, type RoomSummary } from "../lib/conn";
import { now } from "../lib/derive";
import { ago, dur, hue, money, stateName } from "../lib/look";
import { answerCard } from "../lib/phone";
import KeyUsage from "./KeyUsage";
import { small, home, setView } from "../lib/view";

// Every room at once (⌘0): how each is doing, what it costs, and every decision
// waiting on you, answerable here.
export default function Fleet() {
  const [all, { refetch }] = createResource(cap);
  const timer = setInterval(refetch, 10_000);
  onCleanup(() => clearInterval(timer));
  const [dragging, setDragging] = createSignal("");
  // The arrow keys do what dragging does. The row is made anew where it lands, so it gets the focus back.
  const move = async (e: KeyboardEvent, id: string, at: number) => {
    const to = at + (e.key === "ArrowUp" ? -1 : e.key === "ArrowDown" ? 1 : 0);
    if (to === at || to < 0 || to >= rooms().length) return;
    e.preventDefault();
    await place(id, to);
    document.querySelectorAll<HTMLElement>(".fleet .rank")[to]?.focus();
  };
  const enter = (id: string) => asOne(() => { switchRoom(id); setView(home()); });
  const sum = (f: (r: RoomSummary) => number) => rooms().reduce((n, r) => n + f(r), 0);
  const limit = () => all()?.today ?? 0;
  const spent = () => all()?.spent || sum((r) => r.spent);
  // What was spent today in rooms that aren't in the list: deleted, or put away.
  const gone = () => Object.entries(all()?.rooms ?? {}).reduce((n, [id, usd]) => (rooms().some((r) => r.id === id) ? n : n + usd), 0);
  const hour = () => sum((r) => r.hour);
  // When the cap is reached if the last hour goes on; only worth saying for today.
  const capAt = () => {
    const left = limit() - (spent()), h = hour();
    if (!limit() || h <= 0) return "";
    if (left <= 0) return "reached";
    const t = now() + (left / h) * 3_600_000;
    return t < new Date(now()).setHours(24, 0, 0, 0) ? `reached about ${new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })}` : "";
  };
  const tiles = () => [
    { k: "Rooms live", v: String(rooms().filter((r) => !r.paused).length), n: `of ${rooms().length}` },
    { k: "Agents at work", v: String(sum((r) => r.busy)), n: `of ${sum((r) => r.crew.length)}` },
    { k: "Needs you", v: String(sum((r) => r.needs)), n: "", hot: sum((r) => r.needs) > 0 },
    { k: "Behind", v: String(rooms().filter((r) => r.behind).length), n: rooms().some((r) => r.behind) ? "past an estimate" : "all on track" },
    { k: "Spent today", v: money(spent()), n: `${limit() ? `of ${money(limit())}${capAt() ? `, ${capAt()}` : ""}` : `${money(hour())} in the last hour`}${gone() >= 0.005 ? `, ${money(gone())} in rooms put away or deleted` : ""}` },
  ];
  const allPaused = () => rooms().every((r) => r.paused);
  const [pauseWrong, setPauseWrong] = createSignal("");
  const run = async (a: Action, id?: string) => { const r = await command(a, id); setPauseWrong(r.ok ? "" : r.message); };
  const inbox = () => rooms().flatMap((r) => r.waiting.map((c) => ({ ...c, room: r }))).sort((a, b) => a.at.localeCompare(b.at));
  const [wrong, setWrong] = createSignal("");
  const answer = async (c: ReturnType<typeof inbox>[number], a: ApprovalAnswer, chosenOption = c.recommended) => setWrong(await answerCard(c.room.id, c.id, a, chosenOption));
  return (
    <main class="fleet">
      <div class="tiles"><For each={tiles()}>{(t) => (
        <div class="pnl tile2" classList={{ hot: t.hot }}><span class="lbl">{t.k}</span><span class="m big">{t.v}</span><span class="m note">{t.n}</span></div>
      )}</For></div>
      <div class="fleetcols">
        <section class="pnl" aria-label="Rooms">
          <div class="pnl-head"><span class="lbl">Rooms</span><Show when={rooms().length}><button class="chip" onClick={() => run(allPaused() ? { case: "resumeAll", value: {} } : { case: "pauseAll", value: {} })}>{allPaused() ? "Resume all" : "Pause all"}</button></Show></div>
          <Show when={rooms().length > 1}><p class="hintline fhint">{small() ? "Use the arrows" : "Drag"} to put first what matters most. It keeps 30% of the cap across rooms.</p></Show>
          <Show when={pauseWrong()}><span class="fielderr" role="alert">{pauseWrong()}</span></Show>
          <div class="froom fhead" aria-hidden="true"><span /><span>Room</span><span>Tasks done</span><span>Crew</span><span>Last active</span><span class="num">Spent today</span><span class="num">Now</span><span /></div>
          <For each={rooms()}>{(r, i) => (
            <div class="froom" classList={{ over: dragging() !== "" && dragging() !== r.id, paused: r.paused }} draggable={rooms().length > 1}
              onDragStart={() => setDragging(r.id)} onDragEnd={() => setDragging("")} onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => { e.preventDefault(); const id = dragging(); setDragging(""); if (id && id !== r.id) place(id, i()); }}>
              <Show when={!small() && rooms().length > 1} fallback={<span class="m rank">{r.priority || (rooms().length > 1 ? "–" : "")}</span>}>
                <button class="m rank" title="Drag, or press ↑ or ↓, to move it" aria-label={`Move ${r.name}: press the up or down arrow key`} onKeyDown={(e) => move(e, r.id, i())}>{r.priority || "–"}</button></Show>
              <button class="fname" onClick={() => enter(r.id)}><span class="swatch" style={{ background: r.colour }} /><b>{r.name}</b>
                <span class="dim">{r.goal || "no goal"}</span></button>
              <div class="fgoal" title={`${r.done} of ${r.total} tasks done`}>
                <div class="segs"><For each={Array.from({ length: r.total })}>{(_, n) => <span class="seg"><span style={{ width: n() < r.done ? "100%" : "0%", background: "var(--green)" }} /></span>}</For></div>
                <span class="m">{r.total ? `${r.done}/${r.total}` : ""}</span>
              </div>
              <div class="fcrew"><For each={r.crew}>{(a) => (
                <span class="tile" title={`${a.name}: ${stateName[a.state]}`} style={{ background: hue(a.role), opacity: [MemberState.WORKING, MemberState.THINKING, MemberState.WAITING_ON_YOU].includes(a.state) ? 1 : 0.35 }}>{a.name[0]}</span>
              )}</For></div>
              <span class="fago">{r.busy ? "now" : Date.parse(r.active) > 0 ? ago(now() - Date.parse(r.active)) : "not yet"}</span>
              <span class="m fspend">{money(r.spent)}<span class="dim">/{money(r.cap)}</span></span>
              <span class="m fstate" style={{ color: r.needs ? "var(--lime)" : r.behind ? "var(--amber)" : "var(--muted)" }}>{r.paused ? "paused" : r.needs ? `${r.needs} for you` : r.behind ? "behind" : r.busy ? "working" : "idle"}</span>
              <button class="chip fpause" aria-label={`${r.paused ? "Resume" : "Pause"} ${r.name}`} onClick={() => run(r.paused ? { case: "resumeRoom", value: {} } : { case: "pauseRoom", value: { reason: "" } }, r.id)}>{r.paused ? "Resume" : "Pause"}</button>
              <Show when={small() && rooms().length > 1}><span class="fmove">
                <button aria-label={`Move ${r.name} up`} disabled={i() === 0} onClick={() => place(r.id, i() - 1)}>↑</button>
                <button aria-label={`Move ${r.name} down`} disabled={i() === rooms().length - 1} onClick={() => place(r.id, i() + 1)}>↓</button>
              </span></Show>
            </div>
          )}</For>
        </section>
        <div class="fside">
          <section class="pnl needs" classList={{ calm: !inbox().length }} aria-label="Needs you, every room">
            <div class="pnl-head"><span class="lbl">Needs you · {inbox().length}</span></div>
            <For each={inbox()} fallback={<p class="dim" style={{ margin: "10px 0 0" }}>Nothing is waiting on you in any room.</p>}>{(c) => (
              <article class="fcard">
                <div class="m"><span class="swatch" style={{ background: c.room.colour }} /> {c.room.name} · {c.by} · {dur(now() - Date.parse(c.at))}</div>
                <p>{c.summary}</p>
                <div class="answers">
                  <Show when={!c.pr} fallback={<button class="approve small" onClick={() => enter(c.room.id)}>Read it first</button>}>
                    <button class="approve small" onClick={() => answer(c, ApprovalAnswer.APPROVE)}>{c.options?.[c.recommended] || "Approve"}</button>
                    <For each={(c.options ?? []).map((text, i) => ({ text, i })).filter((o) => o.i !== c.recommended)}>{(o) => <button class="chip" onClick={() => answer(c, ApprovalAnswer.CHOOSE_OPTION, o.i)}>{o.text}</button>}</For>
                  </Show>
                  <button class="chip" onClick={() => answer(c, ApprovalAnswer.HOLD)}>Hold</button>
                </div>
              </article>
            )}</For>
            <Show when={wrong()}><p class="fielderr" role="alert">{wrong()}</p></Show>
          </section>
          <KeyUsage />
        </div>
      </div>
    </main>
  );
}
