import { For, Show, createSignal } from "solid-js";
import type { Action } from "../lib/conn";
import { command, rooms } from "../lib/conn";
import { goalClosed } from "../lib/derive";
import { room } from "../lib/state";
import Repeats from "./Repeats";
import { small } from "../lib/view";

/** How much waits, or when what you add would start. */
export const queueNote = () => (room.queue.length ? `${room.queue.length} waiting` : goalClosed() ? "starts at once" : "after this goal");

// The Queue on a phone, where it has a page of its own.
export const Queue = () => (
  <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Queue">
    <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Queue</span><span class="m" style={{ "font-size": "11.5px", color: "var(--muted)" }}>{queueNote()}</span></div>
    <QueueList />
  </section>
);

// Work waiting behind the active goal, in your order, and yours to change. The
// first starts by itself when the goal ends.
export function QueueList() {
  const [editing, setEditing] = createSignal("");
  const [opened, setOpened] = createSignal(""); // on a phone, the one whose controls are out
  const [failed, setFailed] = createSignal("");
  let add!: HTMLInputElement;
  // Rooms on a goal that isn't over yet.
  const others = () => rooms().filter((r) => r.id !== room.id && r.goal && r.open);
  const run = async (a: Action) => { const r = await command(a); setFailed(r.ok ? "" : r.message); return r.ok; };
  const move = (from: number, to: number) => {
    const ids = room.queue.map((q) => q.id);
    ids.splice(to, 0, ...ids.splice(from, 1));
    return run({ case: "queueReorder", value: { itemIds: ids } });
  };
  async function edit(id: string, was: string, text: string) {
    setEditing("");
    if (text.trim() && text.trim() !== was) await run({ case: "queueEdit", value: { itemId: id, text } });
  }
  async function submit(e: Event) {
    e.preventDefault();
    if (add.value.trim() && await run({ case: "queueAdd", value: { text: add.value } })) add.value = "";
  }
  return (
    <>
      <ol class="queue">
        <For each={room.queue}>{(q, i) => (
          <li classList={{ urgent: q.urgent }}>
            <span class="m place">{q.urgent ? "!" : i() + 1}</span>
            <Show when={editing() === q.id} fallback={<button class="qtext" title="Change it" aria-expanded={small() ? opened() === q.id : undefined} onClick={() => (small() ? setOpened(opened() === q.id ? "" : q.id) : setEditing(q.id))}><span>{q.text}<Show when={q.after}>{(a) => <span class="m where">after “{a().title}” in {a().name}</span>}</Show></span><Show when={small()}><span class="more" classList={{ up: opened() === q.id }} /></Show></button>}>
              <input value={q.text} aria-label="Queue item" ref={(el) => queueMicrotask(() => { el.focus(); el.select(); })}
                onBlur={(e) => editing() === q.id && edit(q.id, q.text, e.currentTarget.value)}
                onKeyDown={(e) => { if (e.key === "Enter") edit(q.id, q.text, e.currentTarget.value); if (e.key === "Escape") setEditing(""); }} />
            </Show>
            <Show when={!small() || opened() === q.id}><span class="qacts">
              <button title="Up" aria-label={`Move “${q.text}” up`} disabled={i() === 0} onClick={() => move(i(), i() - 1)}>↑<span class="word">Up</span></button>
              <button title="Down" aria-label={`Move “${q.text}” down`} disabled={i() === room.queue.length - 1} onClick={() => move(i(), i() + 1)}>↓<span class="word">Down</span></button>
              <Show when={small()}><button onClick={() => setEditing(q.id)}>Edit</button></Show>
              <Show when={q.after} fallback={<Show when={others().length && !q.urgent}>
                <select class="m after" aria-label={`Have “${q.text}” wait for another room`} title="Wait for another room's goal" onChange={(e) => { if (e.currentTarget.value) run({ case: "queueHold", value: { itemId: q.id, roomId: e.currentTarget.value } }); e.currentTarget.value = ""; }}>
                  <option value="">{small() ? "After a room…" : "after…"}</option><For each={others()}>{(r) => <option value={r.id}>{r.goal}, in {r.name}</option>}</For>
                </select></Show>}>
                <button title="Don't wait for the other room" onClick={() => run({ case: "queueHold", value: { itemId: q.id, roomId: "" } })}>don't wait</button>
              </Show>
              <Show when={!q.urgent}><button class="now" title="Urgent: sets the goal aside for this" aria-label={`Mark “${q.text}” urgent`} onClick={() => run({ case: "queueMarkUrgent", value: { itemId: q.id } })}>{small() ? "Do it now" : "now"}</button></Show>
              <button class="drop" title="Take it off" aria-label={`Take “${q.text}” off the Queue`} onClick={() => run({ case: "queueCancel", value: { itemId: q.id } })}>{small() ? "Remove" : "×"}</button>
            </span></Show>
          </li>
        )}</For>
      </ol>
      <form onSubmit={submit} class="qadd">
        <input ref={add} placeholder="Add work for later" aria-label="Add to the Queue" autocomplete="off" />
      </form>
      <Show when={failed()}><span class="fielderr" role="alert">{failed()}</span></Show>
      <Repeats />
    </>
  );
}

// What the crew noticed on the way and left alone, for you or the Director to
// take up or drop.
export function Noticed() {
  return (
    <Show when={room.notices.length}>
      <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Noticed">
        <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Noticed</span><span class="m" style={{ "font-size": "11.5px", color: "var(--muted)" }}>left alone for now</span></div>
        <ul class="queue">
          <For each={room.notices}>{(n) => (
            <li>
              <span class="qtext">{n.what}<Show when={n.where}><span class="m where">{n.where}</span></Show></span>
              <span class="qacts">
                <button class="now" title="Have the crew do it" aria-label={`Do “${n.what}”`} onClick={() => command({ case: "promoteNotice", value: { noticeId: n.id } })}>{small() ? "Do it" : "do it"}</button>
                <button class="drop" title="Drop it" aria-label={`Drop “${n.what}”`} onClick={() => command({ case: "dismissNotice", value: { noticeId: n.id } })}>{small() ? "Drop it" : "×"}</button>
              </span>
            </li>
          )}</For>
        </ul>
      </section>
    </Show>
  );
}
