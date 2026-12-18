import { For, Show } from "solid-js";
import { MemberState, TaskState } from "../gen/orchy/v1/common_pb";
import { agents, goalTasks, now, progressOf, runOf, spentToday } from "../lib/derive";
import { clock, hueOf, money, roleName, shortModel, stateName } from "../lib/look";
import { room } from "../lib/state";

// Crew progress: bar, state and ETA per agent.
export function CrewProgress() {
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Crew progress">
      <div class="pnl-head" style={{ "margin-bottom": "4px" }}><span class="lbl">Crew progress</span><span class="m" style={{ "font-size": "10.5px", color: "var(--muted)" }}>task · eta</span></div>
      <For each={agents()}>{(m) => {
        const run = () => runOf(m.id);
        const task = () => (run() ? room.tasks[run()!.task] : undefined);
        const st = () => room.status[m.id];
        const prog = () => progressOf(m.id);
        const what = () =>
          m.state === MemberState.WAITING_ON_YOU ? "waiting on you"
          : task() ? `${task()!.id} ${task()!.title}`
          : stateName[m.state];
        const eta = () =>
          m.state === MemberState.WAITING_ON_YOU ? { t: "you", c: "var(--lime)" }
          : task()?.behindMin ? { t: `+${task()!.behindMin}m`, c: "var(--amber)" }
          : st()?.eta && run() ? { t: clock(st()!.eta), c: "var(--fg-3)" }
          : { t: "—", c: "var(--faint)" };
        const colour = () => (prog().over ? "#FFB224" : hueOf(m));
        return (
          <div class="crew-row" title={`${m.name} · ${roleName[m.role]} · ${shortModel(m.model)}`}>
            <span class={`tile ${m.state === MemberState.WORKING ? "breathe" : ""}`} style={{ background: hueOf(m) }}>{m.name[0]}</span>
            <div class="crew-top">
              <span class="crew-name">{m.name} <span style={{ color: "var(--muted)", "font-weight": 400 }}>· {roleName[m.role]}</span></span>
              <span class="crew-task">{what()}</span>
            </div>
            <span class="m" style={{ "font-size": "11px", "text-align": "right", color: eta().c }}>{eta().t}</span>
            <span class="bar crew-bar"><span class={run() ? "run" : "grow"} style={{ width: `${Math.round(prog().p * 100)}%`, "background-color": colour() }} /></span>
          </div>
        );
      }}</For>
    </section>
  );
}

const columns: [TaskState, string][] = [
  [TaskState.DOING, "doing"], [TaskState.REVIEW, "review"], [TaskState.BLOCKED, "blocked"], [TaskState.TODO, "todo"], [TaskState.DONE, "done"],
];

// Task board for the active goal, and older tasks whose pull request is still open.
export function Board() {
  const shown = () => {
    const now = goalTasks();
    const older = room.taskOrder.map((id) => room.tasks[id]).filter((t) => t && !now.includes(t) && (t.pr?.state === "open" || t.pr?.state === "failing"));
    return [...older, ...now];
  };
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Tasks">
      <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Tasks</span><span class="m" style={{ "font-size": "10.5px", color: "var(--muted)" }}>{room.goal?.title ?? "no active goal"}</span></div>
      <div class="board">
        <For each={columns}>{([state, label]) => {
          const tasks = () => shown().filter((t) => t.state === state);
          return (
            <Show when={tasks().length}>
              <div class="board-col">
                <span class="lbl" style={{ "font-size": "9.5px", "padding-top": "3px" }}>{label} {tasks().length}</span>
                <div>
                  <For each={tasks()}>{(t) => (
                    <div class="task" title={t.files.join(", ")}>
                      <span class="m">{t.id}</span>
                      <span style={{ color: state === TaskState.DONE ? "var(--muted)" : undefined }}>{t.title}</span>
                      <Show when={t.behindMin > 0}><span class="m" style={{ color: "var(--amber)" }}>+{t.behindMin}m</span></Show>
                      <Show when={t.pr}>{(pr) => (
                        <a class={`m prchip ${pr().state}`} href={pr().url} target="_blank" rel="noreferrer" title={`Pull request ${pr().state}`}>#{pr().url.split("/").pop()} {pr().state}</a>
                      )}</Show>
                      <span class="m" style={{ "margin-left": "auto" }}>{room.members[t.owner]?.name ?? ""}</span>
                    </div>
                  )}</For>
                </div>
              </div>
            </Show>
          );
        }}</For>
      </div>
    </section>
  );
}

// The Queue: your objectives after the active goal, in order.
export function Queue() {
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Queue">
      <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Queue</span><span class="m" style={{ "font-size": "10.5px", color: "var(--muted)" }}>{room.queue.length} waiting</span></div>
      <Show when={room.queue.length} fallback={<p style={{ margin: 0, "font-size": "12px", color: "var(--fg-3)" }}>Empty. Pick Queue in the composer to add work after the active goal.</p>}>
        <ol style={{ margin: 0, padding: 0, "list-style": "none", display: "grid", gap: "4px" }}>
          <For each={room.queue}>{(q, i) => (
            <li class="task"><span class="m">#{i() + 2}</span><span>{q.text}</span></li>
          )}</For>
        </ol>
      </Show>
    </section>
  );
}

// Spend: today against the room's cap, the burn rate, and who spent it.
export function Spend() {
  const byAgent = () => {
    const out: Record<string, number> = {};
    for (const id of room.runOrder) { const r = room.runs[id]; out[r.member] = (out[r.member] ?? 0) + r.cost; }
    return agents().map((m) => ({ m, usd: out[m.id] ?? 0 }));
  };
  const cap = () => room.capMicros / 1e6;
  // Burn rate over the last hour, in dollars per hour.
  const burn = () => room.runOrder.reduce((s, id) => (room.runs[id].end > now() - 3_600_000 ? s + room.runs[id].cost : s), 0);
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Spend">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">Spend today</span>
        <span class="m" style={{ "font-size": "11px", color: "var(--fg-3)" }}>{money(burn())}/h</span>
      </div>
      <div class="m" style={{ display: "flex", "align-items": "baseline", gap: "6px", "margin-bottom": "8px" }}>
        <span style={{ "font-size": "20px" }}>{money(spentToday())}</span>
        <span style={{ color: "var(--muted)" }}>of {money(cap())}</span>
      </div>
      <span class="bar" style={{ "margin-bottom": "10px" }}><span class="grow" style={{ width: `${cap() ? Math.min(100, (100 * spentToday()) / cap()) : 0}%`, background: "var(--lime)" }} /></span>
      <For each={byAgent()}>{({ m, usd }) => (
        <div class="task" style={{ "justify-content": "space-between" }}>
          <span style={{ color: hueOf(m) }}>{m.name}</span>
          <span class="m" style={{ color: "var(--fg-3)", "font-size": "11px" }}>{shortModel(m.model)} · {money(usd)}</span>
        </div>
      )}</For>
    </section>
  );
}
