import { For, Show, createSignal } from "solid-js";
import type { Action } from "../lib/conn";
import { command } from "../lib/conn";
import { room } from "../lib/state";

// The Queue: work waiting behind the active goal, in your order, and yours to
// change. The first starts by itself when the goal ends.
export function Queue() {
  const [editing, setEditing] = createSignal("");
  const [failed, setFailed] = createSignal("");
  let add!: HTMLInputElement;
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
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Queue">
      <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Queue</span><span class="m" style={{ "font-size": "10.5px", color: "var(--muted)" }}>{room.queue.length ? `${room.queue.length} waiting` : "after this goal"}</span></div>
      <ol class="queue">
        <For each={room.queue}>{(q, i) => (
          <li classList={{ urgent: q.urgent }}>
            <span class="m place">{q.urgent ? "!" : i() + 1}</span>
            <Show when={editing() === q.id} fallback={<button class="qtext" title="Change it" onClick={() => setEditing(q.id)}>{q.text}</button>}>
              <input value={q.text} aria-label="Queue item" ref={(el) => queueMicrotask(() => { el.focus(); el.select(); })}
                onBlur={(e) => editing() === q.id && edit(q.id, q.text, e.currentTarget.value)}
                onKeyDown={(e) => { if (e.key === "Enter") edit(q.id, q.text, e.currentTarget.value); if (e.key === "Escape") setEditing(""); }} />
            </Show>
            <span class="qacts">
              <button title="Up" aria-label={`Move “${q.text}” up`} disabled={i() === 0} onClick={() => move(i(), i() - 1)}>↑</button>
              <button title="Down" aria-label={`Move “${q.text}” down`} disabled={i() === room.queue.length - 1} onClick={() => move(i(), i() + 1)}>↓</button>
              <Show when={!q.urgent}><button class="now" title="Urgent: sets the goal aside for this" aria-label={`Mark “${q.text}” urgent`} onClick={() => run({ case: "queueMarkUrgent", value: { itemId: q.id } })}>now</button></Show>
              <button class="drop" title="Take it off" aria-label={`Take “${q.text}” off the Queue`} onClick={() => run({ case: "queueCancel", value: { itemId: q.id } })}>×</button>
            </span>
          </li>
        )}</For>
      </ol>
      <form onSubmit={submit} class="qadd">
        <input ref={add} placeholder="Add work for later" aria-label="Add to the Queue" autocomplete="off" />
      </form>
      <Show when={failed()}><span class="fielderr" role="alert">{failed()}</span></Show>
    </section>
  );
}

// What the crew noticed on the way and left alone, for you or the Director to
// take up or drop.
export function Noticed() {
  return (
    <Show when={room.notices.length}>
      <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Noticed">
        <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Noticed</span><span class="m" style={{ "font-size": "10.5px", color: "var(--muted)" }}>left alone for now</span></div>
        <ul class="queue">
          <For each={room.notices}>{(n) => (
            <li>
              <span class="qtext">{n.what}<Show when={n.where}><span class="m where">{n.where}</span></Show></span>
              <span class="qacts">
                <button class="now" title="Have the crew do it" aria-label={`Do “${n.what}”`} onClick={() => command({ case: "promoteNotice", value: { noticeId: n.id } })}>do it</button>
                <button class="drop" title="Drop it" aria-label={`Drop “${n.what}”`} onClick={() => command({ case: "dismissNotice", value: { noticeId: n.id } })}>×</button>
              </span>
            </li>
          )}</For>
        </ul>
      </section>
    </Show>
  );
}
