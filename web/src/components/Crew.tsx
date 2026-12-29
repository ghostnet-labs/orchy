import { For, Show, createMemo } from "solid-js";
import { Role, TaskState } from "../gen/orchy/v1/common_pb";
import { agents, capToday, contextOf, goalClosed, goalSpent, goalTasks, now, spentToday, tokensPerMin } from "../lib/derive";
import { hueOf, kilo, money, modelName, tokens } from "../lib/look";
import { room, type Task } from "../lib/state";
import { setOpen } from "./Detail";
import { Octicon } from "./Octicon";

/** How full an agent's context is. Past the end it is summed up, and starts low again. */
export function ContextBar(p: { id: string }) {
  const at = () => contextOf(p.id);
  const full = () => (at() ? Math.min(1, at()!.used / at()!.limit) : 0);
  return (
    <Show when={at()}>
      <span class="context" title={`${kilo(Math.max(0, at()!.limit - at()!.used))} tokens left before it sums up what it knows and carries on${room.members[p.id]?.role === Role.ENGINEER ? "" : ". It starts every turn afresh"}`}>
        <span>context</span><span class="bar"><span class="grow" style={{ width: `${full() * 100}%`, background: full() > 0.8 ? "var(--amber)" : "var(--fg-3)" }} /></span><span class="m">{kilo(at()!.used)} of {kilo(at()!.limit)}</span>
      </span>
    </Show>
  );
}

const columns: [TaskState, string][] = [
  [TaskState.DOING, "Doing"], [TaskState.REVIEW, "Review"], [TaskState.BLOCKED, "Blocked"], [TaskState.TODO, "To do"], [TaskState.DONE, "Done"],
];

/** The active goal's tasks, after older ones whose pull request is still open. */
export const shownTasks = createMemo(() => {
  const now = goalTasks();
  const older = room.taskOrder.map((id) => room.tasks[id]).filter((t) => t && !now.includes(t) && (t.pr?.state === "open" || t.pr?.state === "failing"));
  return [...older, ...now];
});
export const PrChip = (p: { t: Task }) => <Show when={p.t.pr}>{(pr) => <button class={`m prchip ${pr().state}`} title="Its checks and comments" onClick={(e) => { e.stopPropagation(); setOpen({ pull: p.t.id }); }}><Octicon of={pr().state === "merged" ? "merged" : "open"} />#{pr().url.split("/").pop()} {pr().state}</button>}</Show>;
/** What the goal has cost, of what it may. */
export const goalMoney = () => (room.goal ? `${goalClosed() ? "last goal · " : ""}${money(goalSpent())}${room.goal.budget ? ` of ${money(room.goal.budget)}` : ""}` : "no active goal");

// The task board on a phone.
export function Board() {
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Tasks">
      <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Tasks</span><span class="m" style={{ "font-size": "11.5px", color: "var(--muted)" }}>{goalMoney()}</span></div>
      <div class="board">
        <For each={columns}>{([state, label]) => {
          const tasks = () => shownTasks().filter((t) => t.state === state);
          return (
            <Show when={tasks().length}>
              <div class="board-col">
                <span class="lbl" style={{ "font-size": "12px", "padding-top": "2px" }}>{label} {tasks().length}</span>
                <div>
                  <For each={tasks()}>{(t) => (
                    <div class="task" title={t.files.join(", ")}>
                      <span class="m">{t.id}</span>
                      <span class="what"><button class="opens" style={{ color: state === TaskState.DONE ? "var(--fg-3)" : undefined }} onClick={() => setOpen({ task: t.id })}>{t.title}</button>
                      <PrChip t={t} /></span>
                      <Show when={t.behindMin > 0}><span class="m" style={{ color: "var(--amber)" }}>+{t.behindMin}m</span></Show>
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

// Spend: today against the room's cap, the burn rate, and who spent it.
export function Spend() {
  const byAgent = () => {
    const out: Record<string, number> = {}, midnight = new Date(now()).setHours(0, 0, 0, 0);
    for (const id of room.runOrder) { const r = room.runs[id], who = room.members[r.member]?.parent || r.member; if (r.end >= midnight) out[who] = (out[who] ?? 0) + r.cost; }
    return agents().filter((m) => !m.parent).map((m) => ({ m, usd: out[m.id] ?? 0 }));
  };
  const cap = () => capToday() / 1e6;
  // Burn rate over the last hour, in dollars per hour.
  const burn = () => room.runOrder.reduce((s, id) => (room.runs[id].end > now() - 3_600_000 ? s + room.runs[id].cost : s), 0);
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Spend">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">Spend today</span>
        <span class="m" style={{ "font-size": "12px", color: "var(--fg-3)" }}>{money(burn())}/h · {tokens(Math.round(tokensPerMin()))} tokens/min</span>
      </div>
      <div class="m" style={{ display: "flex", "align-items": "baseline", gap: "6px", "margin-bottom": "8px" }}>
        <span style={{ "font-size": "20px" }}>{money(spentToday())}</span>
        <span style={{ color: "var(--muted)" }}>of {money(cap())}</span>
      </div>
      <span class="bar" style={{ "margin-bottom": "10px" }}><span class="grow" style={{ width: `${cap() ? Math.min(100, (100 * spentToday()) / cap()) : 0}%`, background: "var(--lime)" }} /></span>
      <For each={byAgent()}>{({ m, usd }) => (
        <div class="task" style={{ "justify-content": "space-between" }}>
          <span style={{ color: hueOf(m) }}>{m.name}</span>
          <span class="m" style={{ color: "var(--fg-3)", "font-size": "12px" }}>{modelName(m.model)} · {money(usd)}</span>
        </div>
      )}</For>
    </section>
  );
}
