import { For, Index, Show, createSignal } from "solid-js";
import { command } from "../lib/conn";
import { room, type Repeat } from "../lib/state";
import { money } from "../lib/look";

const names = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const week = [1, 2, 3, 4, 5, 6, 0];
const time = (minute: number) => `${String(Math.floor(minute / 60)).padStart(2, "0")}:${String(minute % 60).padStart(2, "0")}`;
const when = (r: Repeat) => {
  const on = week.filter((d) => r.days.includes(d));
  const days = on.length === 7 ? "Every day" : on.join() === "1,2,3,4,5" ? "Weekdays" : on.length === 1 ? `Every ${names[on[0]]}` : on.map((d) => names[d].slice(0, 3)).join(", ");
  return `${days} at ${time(r.minute)}`;
};

const save = (r: Repeat) => command({ case: "setRepeat", value: { repeat: { repeatId: r.id, text: r.text, days: r.days, minute: r.minute, budget: { micros: BigInt(Math.round(r.usd * 1e6)) }, off: r.off, openPr: r.openPr } } });

/** Work that goes on the Queue by itself, on the days you choose. */
export default function Repeats() {
  const [open, setOpen] = createSignal<Repeat | null>(null);
  const [wrong, setWrong] = createSignal("");
  const edit = (r: Repeat | null) => { setWrong(""); setOpen(r && { ...r }); };
  const run = async (r: Promise<{ ok: boolean; message: string }>) => { const got = await r; setWrong(got.ok ? "" : got.message); return got.ok; };
  return (
    <div class="repeats">
      <Show when={room.repeats.length}><h4>Repeats</h4></Show>
      <For each={room.repeats}>{(r) => (
        <div class="repeat" classList={{ off: r.off }}>
          <button class="what" title="Change it" onClick={() => edit(open()?.id === r.id ? null : r)}>{r.text}<span class="m where">{when(r)}, up to {money(r.usd)}{r.openPr ? ", opens its pull request" : ""}</span></button>
          <button class="switch" role="switch" aria-checked={!r.off} aria-label={`“${r.text}” repeats`} onClick={() => run(save({ ...r, off: !r.off }))}><span /></button>
        </div>
      )}</For>
      <Show when={open()} fallback={<button class="linkish addrep" onClick={() => edit({ id: "", text: "", days: [1], minute: 540, usd: 5, off: false, openPr: false })}>+ Repeat something</button>}>{(r) => (
        <form class="repform" onSubmit={async (e) => { e.preventDefault(); if (await run(save(r()))) setOpen(null); }}>
          <textarea rows="2" aria-label="What to do each time" placeholder="Update the dependencies and open a pull request" value={r().text} ref={(el) => queueMicrotask(() => el.focus())} onInput={(e) => setOpen({ ...r(), text: e.currentTarget.value })} />
          <div class="weekdays" role="group" aria-label="Days"><Index each={week}>{(d) => (
            <button type="button" aria-pressed={r().days.includes(d())} aria-label={names[d()]} title={names[d()]} onClick={() => setOpen({ ...r(), days: r().days.includes(d()) ? r().days.filter((x) => x !== d()) : [...r().days, d()] })}>{names[d()][0]}</button>
          )}</Index></div>
          <div class="two">
            <label>At<input type="time" required value={time(r().minute)} onInput={(e) => { const [h, m] = e.currentTarget.value.split(":").map(Number); if (m >= 0) setOpen({ ...r(), minute: h * 60 + m }); }} /></label>
            <label>Up to, in dollars<input type="number" inputmode="decimal" min="0.5" step="0.5" required value={r().usd || ""} onInput={(e) => setOpen({ ...r(), usd: Number(e.currentTarget.value) })} /></label>
          </div>
          <Show when={room.repo}><label class="tick"><input type="checkbox" checked={r().openPr} onChange={(e) => setOpen({ ...r(), openPr: e.currentTarget.checked })} /><span>Open its pull request without asking, if a Reviewer passes the work and every check they ran is clean</span></label></Show>
          <p class="hintline">It goes on the Queue by itself and spends up to this each time, also while you're away. {r().openPr ? "Merging is still yours to do." : "You still approve what goes out."}</p>
          <div class="acts"><button class="chip go">{r().id ? "Save" : "Repeat it"}</button><button type="button" class="chip" onClick={() => edit(null)}>Cancel</button>
            <Show when={r().id}><button type="button" class="chip danger" onClick={async () => { if (await run(command({ case: "removeRepeat", value: { repeatId: r().id } }))) setOpen(null); }}>Remove</button></Show></div>
        </form>
      )}</Show>
      <Show when={wrong()}><span class="fielderr" role="alert">{wrong()}</span></Show>
    </div>
  );
}
