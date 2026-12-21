import { For, Show, createSignal } from "solid-js";
import { MemberState, MessageKind, TaskState } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { agents, capToday, costOf, goalTasks, leads, now, progressOf, runOf, runsToday, spentToday, tokensOf, waiting } from "../lib/derive";
import { clock, dayOf, dur, hueOf, money, roleName, shortModel, stateName, tokens } from "../lib/look";
import { room, type Member, type Task } from "../lib/state";
import { setOpen } from "./Detail";
import { NeedsYou } from "./Right";

const stages: [string, TaskState][] = [["To do", TaskState.TODO], ["Doing", TaskState.DOING], ["Stuck", TaskState.BLOCKED], ["Review", TaskState.REVIEW], ["Done", TaskState.DONE]];

// Desks: the work as a line across the top, and under it a column for each
// agent, with what they are on, what they did, and a box to write to them.
export default function Desks() {
  const yours = (t: Task) => waiting().some((a) => a.task === t.id);
  return (
    <main class="desks">
      <div class="pipeline">
        <section><header><span>Queued</span><b class="m">{room.queue.length}</b></header>
          <div><For each={room.queue.slice(0, 4)}>{(q) => <span class="m ticket" title={q.text}>{q.text}</span>}</For></div></section>
        <For each={stages}>{([label, state]) => {
          const tasks = () => goalTasks().filter((t) => t.state === state);
          return (
            <Show when={state !== TaskState.BLOCKED || tasks().length}>
              <section><header><span>{label}</span><b class="m">{tasks().length}</b></header>
                <div><For each={tasks()}>{(t) => (
                  <button class="m ticket" classList={{ done: state === TaskState.DONE, late: t.behindMin > 0 || state === TaskState.BLOCKED, you: yours(t) }} title={t.title} onClick={() => setOpen({ task: t.id })}>{t.id}{t.behindMin > 0 ? ` +${t.behindMin}m` : ""}{yours(t) ? " → you" : ""}</button>
                )}</For></div></section>
            </Show>
          );
        }}</For>
        <div class="till m"><b>{money(spentToday())}</b><span>of {money(capToday() / 1e6)} today</span></div>
      </div>
      <div class="floor">
        <For each={leads()}>{(m) => <Desk m={m} />}</For>
      </div>
      <Show when={waiting().length}><NeedsYou /></Show>
    </main>
  );
}

// An entry on one line: no markdown, and a list's items apart.
const plain = (t: string) => t.replace(/\n\s*[-*•]\s+/g, " • ").replace(/[*`]/g, "");

function Desk(p: { m: Member }) {
  const m = () => p.m, run = () => runOf(m().id), st = () => room.status[m().id];
  const helpers = () => agents().filter((x) => x.parent === m().id);
  const task = () => room.tasks[run()?.task ?? ""];
  const asks = () => waiting().find((a) => a.actor === m().id);
  const prog = () => progressOf(m().id);
  const log = () => room.rows.filter((r) => r.actor === m().id && (r.lead || r.text) && r.kind !== "HEARTBEAT").slice(-7).reverse();
  const runs = () => runsToday(m().id);
  const badge = () => ({ [MemberState.WORKING]: "var(--green)", [MemberState.THINKING]: "var(--blue)", [MemberState.WAITING_ON_YOU]: "var(--lime)" }[m().state as number]);
  const since = () => Math.max(0, ...runs().map((r) => r.end));
  const [msg, setMsg] = createSignal("");
  async function send(e: Event) {
    e.preventDefault();
    const box = (e.currentTarget as HTMLFormElement).elements[0] as HTMLInputElement, text = box.value.trim();
    if (!text) return;
    const r = await command({ case: "sendMessage", value: { kind: MessageKind.CHAT, text: `@${m().name.toLowerCase()} ${text}` } });
    setMsg(r.ok ? "" : r.message);
    if (r.ok) box.value = "";
  }
  return (
    <section class="desk" classList={{ wide: helpers().length > 0 }} aria-label={m().name}>
      <header>
        <span class="monogram" style={{ color: hueOf(m()) }} aria-hidden="true">{m().name[0]}</span>
        <div><h2>{m().name}</h2><span class="m">{roleName[m().role]} · {shortModel(m().model)}</span>
          <span class="m badge2" style={{ background: badge() ?? "var(--chip)", color: badge() ? "var(--on)" : "var(--fg)" }}>{stateName[m().state]}</span></div>
      </header>
      <div class="nowon">
        <span class="lbl">Now</span>
        <h3><Show when={task()} fallback={asks()?.summary ?? (run() ? "Taking a turn" : "Nothing in hand")}><button class="opens" onClick={() => setOpen({ task: task()!.id })}>{task()!.id} {task()!.title}</button></Show></h3>
        <Show when={run() && prog().p}><span class="bar"><span class="run" style={{ width: `${Math.round(prog().p * 100)}%`, "background-color": prog().over ? "var(--amber)" : hueOf(m()) }} /></span></Show>
        <div class="m ends"><span>{run() ? `${dur(now() - run()!.start)}${task()?.estMin ? ` of ${task()!.estMin} min` : ""}` : since() ? `idle ${dur(now() - since())}` : ""}</span>
          <span classList={{ late: !!task()?.behindMin }}>{task()?.behindMin ? `${task()!.behindMin} min behind` : run() && st()?.eta ? `${st()!.eta > now() ? "ready" : "was due"} ${clock(st()!.eta)}` : ""}</span></div>
        <Show when={st()?.doing && run() && !task()?.title.includes(st()!.doing.replace(/^T-\d+ /, ""))}><p>{st()!.doing}</p></Show>
      </div>
      <Show when={helpers().length}>
        <div class="helpers"><For each={helpers()}>{(h) => {
          const t = () => room.tasks[runOf(h.id)?.task ?? ""];
          return <div><b>{h.name}</b><span class="m">{t() ? `${t()!.id} ${t()!.title}` : stateName[h.state]}</span><span class="bar"><span style={{ width: `${Math.round(progressOf(h.id).p * 100)}%`, background: progressOf(h.id).over ? "var(--amber)" : hueOf(h) }} /></span></div>;
        }}</For></div>
      </Show>
      <div class="log">
        <span class="lbl">Log</span>
        <For each={log()} fallback={<p class="dim">Nothing yet.</p>}>{(r, i) => (<>
          <Show when={dayOf(r.at) !== (i() ? dayOf(log()[i() - 1].at) : "Today")}><span class="lbl">{dayOf(r.at)}</span></Show>
          <div><span class="m">{clock(r.at)}</span><Show when={r.task} fallback={<span class="clamp">{plain(r.text)}</span>}><button class="opens clamp" onClick={() => setOpen({ task: r.task! })}>{r.lead ? `${r.lead[0].toUpperCase()}${r.lead.slice(1)}. ${r.about ?? ""}` : plain(r.text)}</button></Show></div>
        </>)}</For>
      </div>
      <dl class="tallies"><div><dt class="lbl">Runs</dt><dd class="m">{runs().length}</dd></div><div><dt class="lbl">Tokens</dt><dd class="m">{tokens(tokensOf(runs()))}</dd></div><div><dt class="lbl">Today</dt><dd class="m">{money(costOf(runs()))}</dd></div></dl>
      <div class="next"><span class="lbl">Next</span><p>{(run() && st()?.next) || "Nothing planned"}</p></div>
      <form class="qadd" onSubmit={send}><input aria-label={`Message ${m().name}`} placeholder={`Message ${m().name}`} autocomplete="off" /><Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show></form>
    </section>
  );
}
