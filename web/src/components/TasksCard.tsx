import { For, Show, createSignal } from "solid-js";
import { TaskState } from "../gen/orchy/v1/common_pb";
import { now, running, setPicked } from "../lib/derive";
import { clock, dur, hueOf, money } from "../lib/look";
import { inView, play, playing, seek, setSpan, span, stepped, ticks, windows } from "../lib/replay";
import { looking, room, type Run, type Task } from "../lib/state";
import { PrChip, goalMoney, shownTasks } from "./Crew";
import { setOpen } from "./Detail";
import { QueueList, queueNote } from "./Queue";

const states: Record<number, [string, string]> = {
  [TaskState.TODO]: ["to do", "var(--muted)"], [TaskState.DOING]: ["doing", "var(--fg-2)"], [TaskState.REVIEW]: ["in review", "var(--violet)"], [TaskState.BLOCKED]: ["blocked", "var(--red)"], [TaskState.DONE]: ["✓ done", "var(--green)"],
};
const FEW = 3; // finished tasks shown before they share a line

// The goal's tasks, each with the runs on it along one stretch of time, and
// under them the Queue. Click a run to see it under its agent; drag along the
// times to see the room as it was then.
export function TasksCard() {
  const [all, setAll] = createSignal(false);
  const finished = () => shownTasks().filter((t) => t.state === TaskState.DONE);
  const folded = () => finished().length > FEW && !all();
  const tasks = () => (folded() ? shownTasks().filter((t) => t.state !== TaskState.DONE) : shownTasks());
  const runs = () => room.runOrder.map((id) => room.runs[id]);
  const others = () => runs().filter((r) => r.goal === room.goal?.id && !room.tasks[r.task]);
  const shown = () => runs().filter((r) => shownTasks().some((t) => t.id === r.task) || others().includes(r));
  const view = inView(shown);
  const x = (t: number) => { const { t0, t1 } = view(); return Math.max(0, Math.min(100, (100 * (t - t0)) / (t1 - t0))); };
  const inside = (r: Run) => (r.end || now()) > view().t0 && r.start < view().t1;

  let axis!: HTMLDivElement;
  const scrub = (e: PointerEvent) => { const b = axis.getBoundingClientRect(), { t0, t1 } = view(); seek(t0 + (Math.max(0, Math.min(1, (e.clientX - b.left) / b.width))) * (t1 - t0)); };
  const keys = (e: KeyboardEvent) => { const to = stepped(e.key, view().t1 - view().t0); if (to !== undefined) { seek(to); e.preventDefault(); } };

  const Lane = (p: { of: Run[]; t?: Task }) => (
    <div class="tlane"><For each={p.of.filter(inside)}>{(r) => {
      const till = () => r.end || now(), late = () => !!p.t && (p.t.behindMin > 0 || (p.t.estMin > 0 && till() > r.start + p.t.estMin * 60_000));
      return <button tabindex="-1" classList={{ late: late(), going: running(r) }} style={{ left: `${x(r.start)}%`, width: `${x(till()) - x(r.start)}%`, "--c": hueOf(room.members[r.member]) }}
        title={`${room.members[r.member]?.name ?? r.member}, ${clock(r.start)}, ${dur(till() - r.start)}, ${money(r.cost)}${late() ? ", past its estimate" : ""}`} onClick={() => setPicked(r.id)} />;
    }}</For></div>
  );
  const One = (p: { t: Task }) => {
    const of = () => runs().filter((r) => r.task === p.t.id), took = () => of().reduce((n, r) => n + (r.end || now()) - r.start, 0);
    const late = () => p.t.behindMin > 0 && p.t.state !== TaskState.DONE;
    return (
      <div class="tline" title={p.t.files.join(", ")}>
        <div><button class="opens" onClick={() => setOpen({ task: p.t.id })}><span class="m">{p.t.id}</span> {p.t.title}</button><PrChip t={p.t} />
          <span class="who"><span style={{ color: hueOf(room.members[p.t.owner]) }}>{room.members[p.t.owner]?.name}</span> <span style={{ color: states[p.t.state]?.[1] }}>{states[p.t.state]?.[0]}</span></span>
          <span class="m ttime" classList={{ late: late() }}>{late() ? `+${p.t.behindMin}m` : took() ? dur(took()) : "–"}</span></div>
        <Lane of={of()} t={p.t} />
      </div>
    );
  };

  return (
    <section class="pnl taskscard" aria-label="Tasks and Queue">
      <div class="pnl-head"><span class="lbl">Tasks</span>
        <Show when={room.runOrder.length}><span class="recbar">
          <Show when={looking()}><button class="m back" onClick={() => seek(0)}>{clock(looking(), true)} · back to now</button></Show>
          <button class="m" onClick={() => play(view().t0)} aria-pressed={playing()} title="A minute of the room a second">{playing() ? "❚❚ pause" : "▶ replay"}</button>
          <select class="m" aria-label="How far back" value={span()} onChange={(e) => setSpan(Number(e.currentTarget.value))}><For each={windows}>{([name], i) => <option value={i()}>{name}</option>}</For></select>
        </span></Show>
      </div>
      <div class="goalof"><span title={room.goal?.title}>{room.goal?.title ?? "Say what you want done, in the room."}</span><span class="m sum">{goalMoney()}</span></div>
      <Show when={shownTasks().length || others().length} fallback={<Show when={room.goal}><p class="hintline">Being planned.</p></Show>}>
        <div class="lanes" classList={{ then: !!looking() }} style={{ "--now": now() > view().t1 ? "-999px" : `${x(now())}%` }}>
          <div class="axis m" ref={axis} role="slider" tabindex="0" aria-label="Time. Arrows look back and forward." aria-valuetext={looking() ? clock(looking(), true) : "now"} aria-valuenow={looking() || 0}
            onKeyDown={keys} onPointerDown={(e) => { axis.setPointerCapture(e.pointerId); scrub(e); }} onPointerMove={(e) => axis.hasPointerCapture(e.pointerId) && scrub(e)}>
            <For each={ticks(view().t0, view().t1).filter((t) => x(t) > 4 && x(t) < 90)}>{(t) => <span style={{ left: `${x(t)}%` }}>{clock(t)}</span>}</For>
          </div>
          <Show when={finished().length > FEW}><button class="folded" aria-expanded={!folded()} onClick={() => setAll(!all())}>{folded() ? `✓ ${finished().length} done` : "Fold what is done"}</button></Show>
          <For each={tasks()}>{(t) => <One t={t} />}</For>
          <Show when={others().length}><div class="tline"><div><span class="rest">Planning and the rest</span><span class="m ttime">{dur(others().reduce((n, r) => n + (r.end || now()) - r.start, 0))}</span></div><Lane of={others()} /></div></Show>
        </div>
        <Show when={!shown().some(inside)}><p class="hintline">Nothing ran in this time.</p></Show>
      </Show>
      <div class="upnext">
        <div class="pnl-head"><span class="lbl">Up next</span><span class="m sum">{queueNote()}</span></div>
        <QueueList />
      </div>
    </section>
  );
}
