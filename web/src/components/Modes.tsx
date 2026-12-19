import { For, Show } from "solid-js";
import { MemberState, TaskState } from "../gen/orchy/v1/common_pb";
import { agents, capToday, goalSpent, goalTasks, now, progressOf, runOf, setPicked, spentToday, tokensPerMin } from "../lib/derive";
import { dur, hueOf, money, roleName, shortModel, stateName, tokens } from "../lib/look";
import { room } from "../lib/state";
import { setOpen } from "./Detail";
import Recorder from "./Recorder";
import { LiveRun, NeedsYou } from "./Right";
import { stateColour } from "./Work";

// Focus: the run you follow, large, with the goal's tasks beside it and the
// last hour under it.
export function Focus() {
  return (
    <main class="focus">
      <nav class="pnl goaltree" aria-label="The goal's tasks">
        <span class="lbl">{room.goal ? "Goal" : "No goal"}</span>
        <h2>{room.goal?.title}</h2>
        <For each={goalTasks()}>{(t) => {
          const run = () => [...room.runOrder].reverse().map((id) => room.runs[id]).find((r) => r.task === t.id);
          return (
            <div class="branch"><i style={{ background: stateColour[t.state] }} />
              <button class="opens" onClick={() => (run() ? setPicked(run()!.id) : setOpen({ task: t.id }))}><span class="m">{t.id}</span> {t.title}</button>
            </div>
          );
        }}</For>
      </nav>
      <LiveRun />
      <Recorder />
    </main>
  );
}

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
        <Gauge label="Tokens a minute" value={tokens(Math.round(tokensPerMin()))} of={behind() ? `${behind()} behind` : "on track"} share={Math.min(1, tokensPerMin() / 20_000)} colour="var(--violet)" />
      </div>
      <div class="crewcards">
        <For each={agents()}>{(m) => {
          const run = () => runOf(m.id), task = () => room.tasks[run()?.task ?? ""], st = () => room.status[m.id];
          return (
            <section class="pnl crewcard" style={{ "border-top-color": hueOf(m) }} aria-label={m.name}>
              <header><span class={`tile big ${run() ? "breathe" : ""}`} style={{ background: hueOf(m) }}>{m.name[0]}</span>
                <div><b>{m.name}</b><span class="m">{roleName[m.role]} · {shortModel(m.model)}</span></div><span class="m state">{stateName[m.state]}</span></header>
              <p>{task() ? `${task()!.id} ${task()!.title}` : run() ? "Taking a turn" : st()?.next ? `Next: ${st()!.next}` : "Free"}</p>
              <span class="bar"><span class={run() ? "run" : ""} style={{ width: `${Math.round(progressOf(m.id).p * 100)}%`, "background-color": progressOf(m.id).over ? "var(--amber)" : hueOf(m) }} /></span>
              <footer class="m"><span>{run() ? dur(now() - run()!.start) : ""}</span><Show when={run()}><button class="opens" onClick={() => setOpen({ run: run()!.id })}>{run()!.steps.at(-1)?.tool ?? "started"}</button></Show></footer>
            </section>
          );
        }}</For>
      </div>
      <NeedsYou />
    </main>
  );
}
