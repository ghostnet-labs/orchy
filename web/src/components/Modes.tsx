import { For, Show } from "solid-js";
import { MemberState, TaskState } from "../gen/orchy/v1/common_pb";
import { agents, capToday, goalSpent, goalTasks, nextOf, now, progressOf, runOf, spentToday } from "../lib/derive";
import { dur, hueOf, money, plural, roleName, shortModel, stateName } from "../lib/look";
import { room } from "../lib/state";
import { setOpen } from "./Detail";
import { NeedsYou } from "./Right";

const R = 46, ROUND = 2 * Math.PI * R;
function Gauge(p: { label: string; value: string; of: string; share: number; colour: string }) {
  // Three quarters of a circle, opening downward.
  const arc = (x: number) => `${Math.max(0, Math.min(1, x)) * ROUND * 0.75} ${ROUND}`;
  return (
    <div class="pnl gauge">
      <svg viewBox="0 0 120 108" role="img" aria-label={`${p.label}: ${p.value} ${p.of}`}>
        <g transform="rotate(135 60 58)" fill="none" stroke-width="8" stroke-linecap="round"><circle cx="60" cy="58" r={R} stroke="var(--line)" stroke-dasharray={arc(1)} /><circle cx="60" cy="58" r={R} stroke={p.colour} stroke-dasharray={arc(p.share)} opacity={p.share > 0.005 ? 1 : 0} /></g>
        <text x="60" y="62" class="m">{p.value}</text><text x="60" y="78" class="m of">{p.of}</text>
      </svg>
      <span class="lbl">{p.label}</span>
    </div>
  );
}

// Cockpit: the room in five gauges, and a card for each agent.
export function Cockpit() {
  const done = () => goalTasks().filter((t) => t.state === TaskState.DONE).length;
  const cap = () => capToday() / 1e6;
  const warn = (x: number) => (x > 0.85 ? "var(--amber)" : "var(--lime)");
  const busy = () => agents().filter((m) => m.state === MemberState.WORKING || m.state === MemberState.THINKING).length;
  const behind = () => goalTasks().filter((t) => t.behindMin > 0 && t.state !== TaskState.DONE).length;
  return (
    <main class="cockpit">
      <div class="gauges">
        <Gauge label="Goal" value={goalTasks().length ? `${Math.round((100 * done()) / goalTasks().length)}%` : "–"} of={`${done()} of ${goalTasks().length}`} share={goalTasks().length ? done() / goalTasks().length : 0} colour="var(--green)" />
        <Gauge label="Spent today" value={money(spentToday())} of={`of ${money(cap())}`} share={cap() ? spentToday() / cap() : 0} colour={warn(cap() ? spentToday() / cap() : 0)} />
        <Gauge label="Goal's budget" value={money(goalSpent())} of={room.goal?.budget ? `of ${money(room.goal.budget)}` : "no budget"} share={room.goal?.budget ? goalSpent() / room.goal.budget : 0} colour={warn(room.goal?.budget ? goalSpent() / room.goal.budget : 0)} />
        <Gauge label="At work" value={String(busy())} of={`of ${agents().length}`} share={agents().length ? busy() / agents().length : 0} colour="var(--blue)" />
        <Gauge label="Behind" value={String(behind())} of={`of ${plural(goalTasks().length, "task")}`} share={goalTasks().length ? behind() / goalTasks().length : 0} colour="var(--amber)" />
      </div>
      <div class="crewcards">
        <For each={agents()}>{(m) => {
          const run = () => runOf(m.id), task = () => room.tasks[run()?.task ?? ""];
          return (
            <section class="pnl crewcard" style={{ "border-top-color": hueOf(m) }} aria-label={m.name}>
              <header><span class={`tile big ${run() ? "breathe" : ""}`} style={{ background: hueOf(m) }}>{m.name[0]}</span>
                <div><b>{m.name}</b><span class="m">{roleName[m.role]} · {shortModel(m.model)}</span></div><span class="m state">{stateName[m.state]}</span></header>
              <p>{task() ? `${task()!.id} ${task()!.title}` : run() ? "Taking a turn" : m.state === MemberState.WAITING_ON_YOU ? "Waiting for your answer" : nextOf(m.id) ? `Next: ${nextOf(m.id)}` : "Free"}</p>
              <Show when={run()}><span class="bar"><span class="run" style={{ width: `${Math.round(progressOf(m.id).p * 100)}%`, "background-color": progressOf(m.id).over ? "var(--amber)" : hueOf(m) }} /></span>
              <footer class="m"><span>{dur(now() - run()!.start)}</span><button class="opens" onClick={() => setOpen({ run: run()!.id })}>{run()!.steps.at(-1)?.tool ?? "started"}</button></footer></Show>
            </section>
          );
        }}</For>
      </div>
      <NeedsYou />
    </main>
  );
}
