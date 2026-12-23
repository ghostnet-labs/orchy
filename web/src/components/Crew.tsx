import { For, Show } from "solid-js";
import { MemberState, Role, TaskState } from "../gen/orchy/v1/common_pb";
import { agents, capToday, contextOf, goalClosed, goalSpent, goalTasks, now, progressOf, runOf, spentToday, tokensPerMin } from "../lib/derive";
import { clock, hueOf, kilo, money, modelName, roleName, stateName, tokens } from "../lib/look";
import { room } from "../lib/state";
import { openCrew } from "../lib/view";
import { setOpen } from "./Detail";
import Graph from "./Graph";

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

// Crew progress: bar, state and ETA per agent.
export function CrewProgress() {
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Crew progress">
      <div class="pnl-head" style={{ "margin-bottom": "4px" }}><span class="lbl">Crew progress</span><span class="m" style={{ "font-size": "11.5px", color: "var(--muted)" }}>task · eta</span></div>
      <Graph />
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
        const busy = () => !!run() || m.state === MemberState.WAITING_ON_YOU; // one line is enough for the rest
        const colour = () => (prog().over ? "var(--amber)" : hueOf(m));
        return (
          <div class="crew-row" classList={{ one: !busy(), idle: !busy() && m.state !== MemberState.THINKING }} title={`${m.name} · ${roleName[m.role]} · ${modelName(m.model)}`}>
            <span class={`tile ${m.state === MemberState.WORKING ? "breathe" : ""}`} style={{ background: hueOf(m) }}>{m.name[0]}</span>
            <div class="crew-top">
              <button class="crew-name opens" title={`${m.name}'s settings: model, effort, budget`} onClick={() => openCrew(m.id)}>{m.name} <span style={{ color: "var(--muted)", "font-weight": 400 }}>· {roleName[m.role]}</span></button>
              <span class="crew-task">{what()}</span>
            </div>
            <span class="m" style={{ "font-size": "12px", "text-align": "right", color: eta().c }}>{eta().t}</span>
            <Show when={busy()}><span class="bar crew-bar"><span class={run() ? "run" : "grow"} style={{ width: `${Math.round(prog().p * 100)}%`, "background-color": colour() }} /></span>
            <ContextBar id={m.id} /></Show>
          </div>
        );
      }}</For>
    </section>
  );
}

const columns: [TaskState, string][] = [
  [TaskState.DOING, "Doing"], [TaskState.REVIEW, "Review"], [TaskState.BLOCKED, "Blocked"], [TaskState.TODO, "To do"], [TaskState.DONE, "Done"],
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
      <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Tasks</span><span class="m" style={{ "font-size": "11.5px", color: "var(--muted)" }}>{room.goal ? `${goalClosed() ? "last goal · " : ""}${money(goalSpent())}${room.goal.budget ? ` of ${money(room.goal.budget)}` : ""}` : "no active goal"}</span></div>
      <div class="board">
        <For each={columns}>{([state, label]) => {
          const tasks = () => shown().filter((t) => t.state === state);
          return (
            <Show when={tasks().length}>
              <div class="board-col">
                <span class="lbl" style={{ "font-size": "12px", "padding-top": "2px" }}>{label} {tasks().length}</span>
                <div>
                  <For each={tasks()}>{(t) => (
                    <div class="task" title={t.files.join(", ")}>
                      <span class="m">{t.id}</span>
                      <span class="what"><button class="opens" style={{ color: state === TaskState.DONE ? "var(--fg-3)" : undefined }} onClick={() => setOpen({ task: t.id })}>{t.title}</button>
                      <Show when={t.pr}>{(pr) => (
                        <a class={`m prchip ${pr().state}`} href={pr().url} target="_blank" rel="noreferrer" title={`Pull request ${pr().state}`}>#{pr().url.split("/").pop()} {pr().state}</a>
                      )}</Show></span>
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
