import { For, Show, createEffect, createSignal, on } from "solid-js";
import { archived, command, refreshRooms, rooms } from "../lib/conn";
import { room } from "../lib/state";
import { setView } from "../lib/view";
import { Cell } from "./Sect";

// Putting the room on screen away: its crew stops and its tab goes.
export function PutAway() {
  const [ask, setAsk] = createSignal<"" | "archive" | "delete">("");
  const [msg, setMsg] = createSignal("");
  createEffect(on(() => room.id, () => setAsk(""))); // what was asked was about another room
  const leave = () => setView(rooms().length ? "mission" : "new");
  async function archive() {
    const r = await command({ case: "archiveRoom", value: {} });
    if (r.ok) await refreshRooms(); // where to go next depends on what is left
    setAsk("");
    setMsg(r.ok ? "" : r.message);
    if (r.ok) leave();
  }
  async function remove() {
    const name = room.name;
    const r = await command({ case: "deleteRoom", value: { name } });
    if (r.ok) await refreshRooms();
    setAsk("");
    setMsg(r.ok ? "" : `${name} wasn't deleted: ${r.message}`);
    if (r.ok) leave();
  }
  return (
    <>
      <Show when={ask() === "delete"} fallback={<>
        <Cell label="Archive" help={`Stops ${room.name}'s crew and takes its tab away. Everything is kept, and New room can restore it.`}>
          <Show when={ask() === "archive"} fallback={<button class="chip" onClick={() => setAsk("archive")}>Archive {room.name}</button>}>
            <button class="chip danger" onClick={archive}>Stop the crew and archive</button><button class="chip" onClick={() => setAsk("")}>Keep</button></Show>
        </Cell>
        <Cell label="Delete" help="Its record, its VM and its work, for good, on every device."><button class="chip danger" onClick={() => setAsk("delete")}>Delete…</button></Cell>
      </>}>
        <div class="cell wide"><Deleting name={room.name} onDelete={remove} onKeep={() => setAsk("")} /></div>
      </Show>
      <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
    </>
  );
}

// Deleting a room takes typing its name, and then some seconds, for its VM.
function Deleting(p: { name: string; onDelete: () => Promise<void>; onKeep: () => void }) {
  const [typed, setTyped] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const go = async () => { setBusy(true); await p.onDelete(); setBusy(false); };
  return (
    <form class="deleting" onSubmit={(e) => { e.preventDefault(); go(); }}>
      <span class="hintline">This removes its record, its VM and any branch you haven't fetched, for good. Type <b>{p.name}</b> to confirm.</span>
      <input aria-label={`Type ${p.name} to delete it`} autocomplete="off" autocapitalize="none" autocorrect="off" ref={(el) => queueMicrotask(() => el.focus())} onInput={(e) => setTyped(e.currentTarget.value)} />
      <button class="chip danger" disabled={busy() || typed().trim().toLowerCase() !== p.name.toLowerCase()}>{busy() ? "Deleting…" : "Delete it"}</button>
      <Show when={!busy()}><button type="button" class="chip" onClick={p.onKeep}>Keep</button></Show>
    </form>
  );
}

// The archived rooms: restore one, or delete it by typing its name.
export function Archived() {
  const [deleting, setDeleting] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const run = async (id: string, action: Parameters<typeof command>[0]) => {
    const r = await command(action, id);
    if (r.ok) await refreshRooms(); // the row goes with the room, not before it
    setMsg(r.ok ? "" : r.message);
    if (r.ok) setDeleting("");
  };
  return (
    <Show when={archived().length}>
      <section class="pnl card archived" aria-label="Archived rooms">
        <span class="lbl" style={{ color: "var(--fg)" }}>Archived rooms</span>
        <For each={archived()}>{(r) => (
          <div class="keyrow">
            <span style={{ display: "flex", gap: "8px", "align-items": "center" }}><span class="swatch" style={{ background: r.colour }} />{r.name}</span>
            <Show when={deleting() === r.id} fallback={
              <span style={{ display: "flex", gap: "6px" }}>
                <button class="chip" onClick={() => run(r.id, { case: "restoreRoom", value: {} })}>Restore</button>
                <button class="chip danger" onClick={() => { setDeleting(r.id); setMsg(""); }}>Delete…</button>
              </span>
            }>
              <Deleting name={r.name} onDelete={() => run(r.id, { case: "deleteRoom", value: { name: r.name } })} onKeep={() => setDeleting("")} />
            </Show>
          </div>
        )}</For>
        <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
      </section>
    </Show>
  );
}
