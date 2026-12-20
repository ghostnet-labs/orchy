import { For, Show, createEffect, createSignal, on } from "solid-js";
import { archived, command, rooms } from "../lib/conn";
import { room } from "../lib/state";
import { setView } from "../lib/view";

// Putting the room on screen away: its crew stops and its tab goes.
export function PutAway() {
  const [ask, setAsk] = createSignal<"" | "archive" | "delete">("");
  const [msg, setMsg] = createSignal("");
  createEffect(on(() => room.id, () => setAsk(""))); // what was asked was about another room
  const leave = () => setView(rooms().length ? "mission" : "new");
  async function archive() {
    const r = await command({ case: "archiveRoom", value: {} });
    setAsk("");
    setMsg(r.ok ? "" : r.message);
    if (r.ok) leave();
  }
  async function remove() {
    const name = room.name;
    const r = await command({ case: "deleteRoom", value: { name } });
    setAsk("");
    setMsg(r.ok ? "" : `${name} wasn't deleted: ${r.message}`);
    if (r.ok) leave();
  }
  return (
    <section class="pnl card" aria-label="Archive or delete this room">
      <span class="lbl" style={{ color: "var(--fg)" }}>Archive or delete</span>
      <p class="hintline" style={{ margin: 0 }}>Archiving stops {room.name}'s crew and takes its tab away. Its record and work are kept, and restoring it from New room carries on where it was. Deleting it is for good, on every device.</p>
      <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
      <Show when={ask() === "delete"} fallback={
        <div class="card-foot">
          <span style={{ flex: 1 }} />
          <Show when={ask() === "archive"} fallback={<>
            <button class="chip" onClick={() => setAsk("archive")}>Archive {room.name}</button>
            <button class="chip danger" onClick={() => setAsk("delete")}>Delete…</button>
          </>}>
            <button class="chip danger" onClick={archive}>Stop the crew and archive</button>
            <button class="chip" onClick={() => setAsk("")}>Keep</button>
          </Show>
        </div>
      }>
        <Deleting name={room.name} onDelete={remove} onKeep={() => setAsk("")} />
      </Show>
    </section>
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
