import { For, Show, createEffect, createSignal, on, onCleanup, onMount } from "solid-js";
import { Role, TaskState } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { clock, hueOf } from "../lib/look";
import { nameOf, room, travel } from "../lib/state";
import { panel } from "../lib/steps";
import { setOpen } from "./Detail";
import { Said, focusComposer } from "./Stream";

const key = (id: string) => `orchy-seen-${id}`;
const [shown, setShown] = createSignal(false);
export const [since, setSince] = createSignal(0);
const [asked, setAsked] = createSignal(0); // the newest event when the Director was asked

/** How much of note has happened since the person last had this room in view. */
export const missed = () => room.rows.filter((r) => r.seq > since() && r.actor !== "you" && r.kind !== "HEARTBEAT" && r.kind !== "STATUS").length;
export const openBrief = () => setShown(true);

// Remembers, in this browser, how far the person has seen each room: what was
// there when they left it or looked away.
export function keepSeen() {
  const save = (id = room.id) => { if (id && room.loaded && id === room.id) localStorage.setItem(key(id), String(room.lastSeq)); };
  createEffect(on(() => [room.id, room.loaded] as const, ([id, loaded]) => { if (id && loaded) { setSince(Number(localStorage.getItem(key(id)) ?? 0) || Number(room.lastSeq)); setShown(false); setAsked(0); } }));
  onMount(() => {
    const look = () => { if (document.hidden) save(); else if (room.loaded) setSince(Number(localStorage.getItem(key(room.id)) ?? 0)); };
    const bye = () => save();
    document.addEventListener("visibilitychange", look);
    addEventListener("pagehide", bye);
    onCleanup(() => { document.removeEventListener("visibilitychange", look); removeEventListener("pagehide", bye); });
  });
}

// Brief me: the Director's catch-up since you last looked, what was decided
// without you, with a way to undo or discuss each, and what got finished.
export default function Brief() {
  panel("brief", shown, setShown, false);
  const from = () => room.rows.find((r) => r.seq > since())?.at;
  const digest = () => asked() ? room.rows.filter((r) => r.kind === "DIGEST" && r.seq > asked()).at(-1) : undefined;
  const decisions = () => room.decisions.filter((d) => d.seq > since() && d.actor !== "you");
  const done = () => room.taskOrder.map((id) => room.tasks[id]).filter((t) => t.state === TaskState.DONE && (t.moves.at(-1) ?? 0) >= (from() ?? Infinity));
  onMount(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape" && shown()) setShown(false); };
    addEventListener("keydown", esc);
    onCleanup(() => removeEventListener("keydown", esc));
  });
  const ask = async () => { const seq = Number(room.lastSeq); const r = await command({ case: "briefMe", value: { sinceSeq: BigInt(since()) } }); if (r.ok) setAsked(seq); };
  const say = (text: string) => { setShown(false); focusComposer(text); };
  const go = (at: number) => { setShown(false); travel(at); };
  return (
    <Show when={shown()}>
      <div class="scrim" onClick={() => setShown(false)} />
      <aside class="drawer" role="dialog" aria-modal="true" aria-label="Since you last looked">
        <button class="close" aria-label="Close" onClick={() => setShown(false)}>×</button>
        <header><span class="m id">{room.name}</span><h2>Since you last looked</h2>
          <p class="m facts">{from() ? `from ${new Date(from()!).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit", hour12: false })}` : "nothing new"}</p></header>
        <section>
          <Show when={digest()} fallback={
            <Show when={asked()} fallback={<button class="approve" style={{ flex: "none" }} ref={(el) => queueMicrotask(() => el.focus())} onClick={ask}>Have {Object.values(room.members).find((m) => m.role === Role.DIRECTOR && !m.left)?.name ?? "the Director"} catch me up</button>}>
              <p class="dim">Writing it…</p>
            </Show>
          }>{(d) => <div class="x saying"><Said text={d().text} /></div>}</Show>
        </section>
        <Show when={decisions().length}>
          <section><span class="lbl">Decided without you</span>
            <For each={decisions()}>{(d) => (
              <article class="decided"><p><b style={{ color: hueOf(room.members[d.actor]) }}>{nameOf(room, d.actor)}</b> {d.what}<br /><span class="dim">{d.why}</span></p>
                <div><button class="chip" onClick={() => say(`@${nameOf(room, d.actor).toLowerCase()} Undo this decision: “${d.what}”. Instead: `)}>Undo</button>
                  <button class="chip" onClick={() => say(`@${nameOf(room, d.actor).toLowerCase()} About your decision “${d.what}”: `)}>Discuss</button>
                  <button class="chip" onClick={() => go(d.at)}>See {clock(d.at)}</button></div>
              </article>
            )}</For>
          </section>
        </Show>
        <Show when={done().length}>
          <section><span class="lbl">Finished</span>
            <For each={done()}>{(t) => <button class="runline" style={{ "grid-template-columns": "46px 1fr auto" }} onClick={() => { setShown(false); setOpen({ task: t.id }); }}><span class="m">{t.id}</span><span>{t.title}</span><span class="m">{clock(t.moves.at(-1)!)}</span></button>}</For>
          </section>
        </Show>
      </aside>
    </Show>
  );
}
