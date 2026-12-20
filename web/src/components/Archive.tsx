import { For, Show, createSignal } from "solid-js";
import { archived, command, rooms } from "../lib/conn";
import { room } from "../lib/state";
import { setView } from "../lib/view";

// Putting the room on screen away: its crew stops and its tab goes.
export function PutAway() {
  const [sure, setSure] = createSignal(false);
  const [msg, setMsg] = createSignal("");
  async function go() {
    const r = await command({ case: "archiveRoom", value: {} });
    setSure(false);
    setMsg(r.ok ? "" : r.message);
    if (r.ok) setView(rooms().length ? "mission" : "new");
  }
  return (
    <section class="pnl card" aria-label="Archive this room">
      <span class="lbl" style={{ color: "var(--fg)" }}>Archive</span>
      <p class="hintline" style={{ margin: 0 }}>Stops {room.name}'s crew and takes its tab away. Its record and work are kept, and restoring it carries on where it was. Archived rooms are listed under New room.</p>
      <div class="card-foot">
        <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
        <span style={{ flex: 1 }} />
        <Show when={sure()} fallback={<button class="chip" onClick={() => setSure(true)}>Archive {room.name}</button>}>
          <button class="chip danger" onClick={go}>Stop the crew and archive</button>
          <button class="chip" onClick={() => setSure(false)}>Keep</button>
        </Show>
      </div>
    </section>
  );
}

// The archived rooms: restore one, or delete it by typing its name.
export function Archived() {
  const [deleting, setDeleting] = createSignal("");
  const [typed, setTyped] = createSignal("");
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
                <button class="chip danger" onClick={() => { setDeleting(r.id); setTyped(""); setMsg(""); }}>Delete…</button>
              </span>
            }>
              <form class="deleting" onSubmit={(e) => { e.preventDefault(); run(r.id, { case: "deleteRoom", value: { name: r.name } }); }}>
                <span class="hintline">This removes its record, its VM and any branch you haven't fetched, for good. Type <b>{r.name}</b> to confirm.</span>
                <input aria-label={`Type ${r.name} to delete it`} autocomplete="off" autocapitalize="none" autocorrect="off" ref={(el) => queueMicrotask(() => el.focus())} onInput={(e) => setTyped(e.currentTarget.value)} />
                <button class="chip danger" disabled={typed().trim().toLowerCase() !== r.name.toLowerCase()}>Delete it</button>
                <button type="button" class="chip" onClick={() => setDeleting("")}>Keep</button>
              </form>
            </Show>
          </div>
        )}</For>
        <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
      </section>
    </Show>
  );
}
