import { For, Show, createEffect, createResource, createSignal, on, onCleanup, onMount } from "solid-js";
import { MessageKind, RunKind, RunResult, TaskState } from "../gen/orchy/v1/common_pb";
import { command, context, diff, models, type Part } from "../lib/conn";
import { setPicked } from "../lib/derive";
import { clock, dur, effortName, hueOf, money, modelName, tokens, took } from "../lib/look";
import { inThread, replies } from "../lib/reply";
import { nameOf, room, type Run } from "../lib/state";
import { panel } from "../lib/steps";
import { setWatching, small } from "../lib/view";
import { Files } from "./Changes";
import { Diff } from "./Diff";
import { PullDetail } from "./Pull";
import { Entry, Said, focusComposer } from "./Stream";

// What the side panel shows: what happened on a task, what one run did, a thread of the room's talk, or a task's pull request.
type Open = { task: string } | { run: string } | { thread: string } | { pull: string } | null;
export const [open, setOpen] = createSignal<Open>(null);

const stateWord: Record<number, string> = {
  [TaskState.TODO]: "todo", [TaskState.DOING]: "doing", [TaskState.REVIEW]: "in review", [TaskState.BLOCKED]: "blocked", [TaskState.DONE]: "done", [TaskState.DROPPED]: "dropped",
};
const kindWord: Record<number, string> = { [RunKind.CODING]: "coding", [RunKind.MODEL_CALL]: "turn", [RunKind.SUMMARY]: "summary" };
const hit = (r: Run) => { const all = r.tokensIn + r.cacheRead; return all ? Math.round((100 * r.cacheRead) / all) : 0; };

export function Detail() {
  onMount(() => {
    const key = (e: KeyboardEvent) => { if (e.key === "Escape" && open()) setOpen(null); };
    addEventListener("keydown", key);
    onCleanup(() => removeEventListener("keydown", key));
  });
  createEffect(() => { room.id; setOpen(null); }); // another room's things aren't here
  panel("detail", open, setOpen, null);
  const task = () => { const o = open(); return o && "task" in o ? room.tasks[o.task] : undefined; };
  const run = () => { const o = open(); return o && "run" in o ? room.runs[o.run] : undefined; };
  const thread = () => { const o = open(); return o && "thread" in o ? o.thread : ""; };
  const pull = () => { const o = open(); return o && "pull" in o ? o.pull : ""; };
  return (
    <Show when={task() || run() || thread() || pull()}>
      <div class="scrim" onClick={() => setOpen(null)} />
      <aside class="drawer" role="dialog" aria-modal="true" aria-label={task() ? `Task ${task()!.id}` : run() ? "Run" : pull() ? "Pull request" : "Thread"}>
        <button class="close" aria-label="Close" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => setOpen(null)}>×</button>
        <Show when={task()}><TaskThread /></Show>
        <Show when={run()}><RunDetail r={run()!} /></Show>
        <Show when={pull()}><PullDetail task={pull()} /></Show>
        <Show when={thread()} keyed>{(id) => <Thread id={id} />}</Show>
      </aside>
    </Show>
  );

  function TaskThread() {
    const t = () => task()!;
    const runs = () => room.runOrder.map((id) => room.runs[id]).filter((r) => r.task === t().id);
    const spent = () => runs().reduce((n, r) => n + r.cost, 0);
    const about = () => room.rows.filter((r) => r.task === t().id || new RegExp(`\\b${t().id}\\b`).test(r.text) || r.lead?.endsWith(` ${t().id}`));
    const [more, setMore] = createSignal("");
    const give = async () => { const r = await command({ case: "giveTaskTime", value: { taskId: t().id, minutes: Math.ceil(t().estMin * 1.5) } }); setMore(r.ok ? "" : r.message); };
    const [change] = createResource(() => ({ id: t().id, moves: t().moves.length }), ({ id }) => diff(id));
    return (
      <>
        <header>
          <span class="m id">{t().id}</span>
          <h2>{t().title}</h2>
          <p class="m facts">{stateWord[t().state]} · {nameOf(room, t().owner)} · {money(spent())}{t().estMin ? ` · ${t().estMin} min estimate` : ""}
            <Show when={t().pr}>{(pr) => <> · <button class={`m prchip ${pr().state}`} onClick={() => setOpen({ pull: t().id })}>#{pr().url.split("/").pop()} {pr().state}</button></>}</Show></p>
        </header>
        <Show when={t().criteria.length}>
          <section><span class="lbl">Done when</span>
            <ul class="plain"><For each={t().criteria}>{(c) => <li>{c}</li>}</For></ul>
            <Show when={t().files.length}><p class="m hintline">{t().files.join(", ")}</p></Show>
          </section>
        </Show>
        <section><span class="lbl">What happened</span>
          <ol class="thread">
            <For each={about()} fallback={<li class="dim">Nothing yet.</li>}>{(r) => (
              <li>
                <span class="m t">{clock(r.at)}</span>
                <div><Entry r={r} />
                  <Show when={r.detail}><pre class="block">{r.detail}</pre></Show></div>
              </li>
            )}</For>
          </ol>
        </section>
        <Show when={runs().length}>
          <section><span class="lbl">Runs</span>
            <For each={runs()}>{(r) => (
              <button class="runline" onClick={() => setOpen({ run: r.id })}>
                <span class="m">{clock(r.start)}</span><span>{nameOf(room, r.member)}</span><span class="m">{dur((r.end || Date.now()) - r.start)}</span><span class="m">{costOfRun(r)}</span>
              </button>
            )}</For>
          </section>
        </Show>
        <Show when={change()}><section><span class="lbl">Changes</span><Files of={t().changed} most={20} /><Diff text={change()!} task={t()} /></section></Show>
        <Show when={more()}><p class="fielderr" role="alert">{more()}</p></Show>
        <footer><Show when={t().estMin && [TaskState.TODO, TaskState.DOING, TaskState.BLOCKED].includes(t().state)}>
          <button class="chip" title={t().state === TaskState.BLOCKED ? "It starts again" : "Time and tokens"} onClick={give}>Give it half as much again</button></Show>
          <button class="chip" onClick={() => { const o = room.members[t().owner]; const id = t().id; setOpen(null); focusComposer(`@${(o?.name ?? "morgan").toLowerCase()} ${id}: `); }}>Say something about it</button></footer>
      </>
    );
  }
}

// A message and everything said in answer to it, with a place to say more.
function Thread(p: { id: string }) {
  const rows = () => inThread(p.id);
  const last = () => rows().filter((r) => r.actor !== "you").at(-1) ?? rows()[0];
  const [bad, setBad] = createSignal("");
  let box!: HTMLTextAreaElement, end!: HTMLDivElement;
  createEffect(on(() => rows().length, () => queueMicrotask(() => end.scrollIntoView({ block: "end" }))));
  const send = async () => {
    const text = box.value.trim();
    if (!text || !last()) return;
    const r = await command({ case: "sendMessage", value: { kind: MessageKind.CHAT, text, replyTo: last().id } });
    setBad(r.ok ? "" : r.message);
    if (r.ok) box.value = "";
  };
  return (
    <>
      <header><h2>Thread</h2><p class="m facts">{replies(rows().length - 1)}</p></header>
      <ol class="thread"><For each={rows()}>{(r) => <li><span class="m t">{clock(r.at)}</span><div><Entry r={r} alone /></div></li>}</For></ol>
      <form class="online" onSubmit={(e) => { e.preventDefault(); send(); }}>
        <textarea ref={box} rows="2" aria-label="Reply in the thread" placeholder={room.members[last()?.actor] ? `Reply to ${nameOf(room, last().actor)}` : "Reply"}
          onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing && !small()) { e.preventDefault(); send(); } }} />
        <button class="approve small">Send</button>
        <Show when={bad()}><span class="fielderr" role="alert">{bad()}</span></Show>
      </form>
      <div ref={end} />
    </>
  );
}

const costOfRun = (r: Run) => (r.plan ? "on your plan" : money(r.cost));

// What one run cost and did. Its output is in the live run panel.
function RunDetail(p: { r: Run }) {
  const t = () => room.tasks[p.r.task];
  const result = () => (p.r.end ? (p.r.result === RunResult.OK ? "finished" : RunResult[p.r.result].toLowerCase().replaceAll("_", " ")) : "running");
  const facts = () => [
    ["Took", dur((p.r.end || Date.now()) - p.r.start)], ["Cost", costOfRun(p.r)], ["Read", tokens(p.r.tokensIn + p.r.cacheRead)], ["From cache", `${hit(p.r)}%`],
    ["Wrote", tokens(p.r.tokensOut)], ["Steps", String(p.r.steps.length)],
  ];
  return (
    <>
      <header>
        <span class="m id">{kindWord[p.r.kind] ?? "run"}</span>
        <h2><span style={{ color: hueOf(room.members[p.r.member]) }}>{nameOf(room, p.r.member)}</span> {t() ? `on ${t()!.id}` : ""}</h2>
        <p class="m facts">{result()} · {clock(p.r.start)} · {modelName(p.r.model)} · effort {effortName[p.r.effort]}</p>
      </header>
      <dl class="figs"><For each={facts()}>{([k, v]) => <div><dt class="lbl">{k}</dt><dd class="m">{v}</dd></div>}</For></dl>
      <Show when={p.r.summary}><section><span class="lbl">How it ended</span><p>{p.r.summary}</p></section></Show>
      <Show when={p.r.check}><section><span class="lbl">Proof</span><pre class="block">{p.r.check}</pre><p class="m hintline">+{p.r.added} −{p.r.removed} lines</p></section></Show>
      <section><span class="lbl">What it did</span>
        <ol class="steps">
          <For each={p.r.steps} fallback={<li class="dim">It answered without using a tool.</li>}>{(s) => (
            <li classList={{ failed: s.failed }}><span class="m t">{clock(s.at, true)}</span><span class="m tool">{s.tool}</span><span class="what">{s.summary}</span><span class="m"><Show when={canFork(p.r) && s.tool !== "Sum up"}><button class="here" aria-pressed={fromStep() === s.index} title="Go back to just after this step and carry on from there" onClick={() => setFromStep(fromStep() === s.index ? 0 : s.index)}>from here</button></Show>{took(s.ms)}</span></li>
          )}</For>
        </ol>
      </section>
      <Seen run={p.r.id} done={p.r.end} />
      <Fork r={p.r} />
      <footer>
        <button class="chip" onClick={() => { setPicked(p.r.id); if (small()) setWatching(p.r.member); setOpen(null); }}>Show its output</button>
        <Show when={t()}><button class="chip" onClick={() => setOpen({ task: p.r.task })}>Open {p.r.task}</button></Show>
      </footer>
    </>
  );
}

const kinds: Record<Part["kind"], [string, string]> = {
  system: ["Role and rules", "var(--violet)"], tools: ["Tools", "var(--blue)"], brief: ["The room and its task", "var(--lime)"], said: ["What it said and did", "var(--green)"], result: ["What tools answered", "var(--amber)"],
};

// What the run's last model call was shown: a bar of where its context went,
// and each piece as the model got it.
function Seen(p: { run: string; done: number }) {
  const [parts] = createResource(() => `${p.run} ${p.done}`, () => context(p.run), { initialValue: [] });
  const [at, setAt] = createSignal<number>(-1);
  const size = (x: Part) => Math.max(1, Math.round(x.text.length / 4)); // about four characters a token
  const all = () => parts().reduce((n, x) => n + size(x), 0);
  const groups = () => (Object.keys(kinds) as Part["kind"][]).map((k) => ({ k, n: parts().reduce((n, x) => (x.kind === k ? n + size(x) : n), 0) })).filter((g) => g.n);
  createEffect(() => { p.run; setAt(-1); });
  return (
    <Show when={parts().length}>
      <section><span class="lbl">What it was shown · about {tokens(all())} tokens</span>
        <div class="xray" role="group" aria-label="Its context, piece by piece">
          <For each={parts()}>{(x, i) => <button style={{ flex: size(x), background: kinds[x.kind][1] }} aria-pressed={at() === i()} title={`${x.name} · about ${tokens(size(x))}`} aria-label={`${x.name}, about ${tokens(size(x))} tokens`} onClick={() => setAt(at() === i() ? -1 : i())} />}</For>
        </div>
        <div class="legend m"><For each={groups()}>{(g) => <span><i style={{ background: kinds[g.k][1] }} />{kinds[g.k][0]} {Math.round((100 * g.n) / all())}%</span>}</For></div>
        <Show when={parts()[at()]} fallback={<p class="hintline">Pick a piece of the bar to read it.</p>}>{(x) => <><p class="m piece"><button aria-label="The piece before" disabled={at() === 0} onClick={() => setAt(at() - 1)}>←</button>{x().name}<button aria-label="The next piece" disabled={at() === parts().length - 1} onClick={() => setAt(at() + 1)}>→</button></p><pre class="block tall" tabindex="0">{x().text}</pre></>}</Show>
      </section>
    </Show>
  );
}

const [fromStep, setFromStep] = createSignal(0); // 0 is where the run is now
const canFork = (r: Run) => r.kind === RunKind.CODING && !!room.tasks[r.task] && ![TaskState.DONE, TaskState.REVIEW, TaskState.DROPPED].includes(room.tasks[r.task].state);

// The same run another way: a coding run carries on with another model or a
// steer; a turn is asked again and says what it would have done.
function Fork(p: { r: Run }) {
  const [offered] = createResource(models, { initialValue: [] });
  const [model, setModel] = createSignal("");
  const [steer, setSteer] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const coding = () => p.r.kind === RunKind.CODING;
  const may = () => p.r.kind === RunKind.MODEL_CALL ? p.r.end > 0 : canFork(p.r);
  createEffect(() => { p.r.id; setFromStep(0); });
  const tries = () => room.runOrder.map((id) => room.runs[id]).filter((r) => r.forkedFrom === p.r.id);
  async function go() {
    const r = await command({ case: "forkRun", value: { runId: p.r.id, fromStep: coding() ? fromStep() : 0, model: model() || p.r.model, steer: steer() } });
    setMsg(r.ok ? (coding() ? "It stops at its next step and carries on this way." : "") : r.message);
    if (r.ok) { setSteer(""); setFromStep(0); }
  }
  return (
    <Show when={may() || tries().length}>
      <section><span class="lbl">{coding() ? (fromStep() ? `Go back to step ${fromStep()} and carry on` : "Carry on another way") : "Ask again another way"}</span>
        <Show when={may()}>
          <div class="forkbox">
            <select aria-label="Model" onChange={(e) => setModel(e.currentTarget.value)}><For each={offered().filter((o) => !coding() || o.provider === "anthropic")}>{(o) => <option value={o.id} selected={o.id === (model() || p.r.model)}>{o.name}</option>}</For></select>
            <input aria-label="A steer, if any" placeholder="a steer, if any" value={steer()} onInput={(e) => setSteer(e.currentTarget.value)} onKeyDown={(e) => e.key === "Enter" && go()} />
            <button class="chip" onClick={go}>{coding() ? "Carry on" : "Ask"}</button>
          </div>
          <p class="hintline">{msg() || (coding() ? (fromStep() ? "The files and the conversation go back to just after that step. What came later on this task is undone." : "From where it is now, with everything it remembers. Or pick a step above to go back to.") : "From exactly what it was shown. It only says what it would do, and nothing in the room changes.")}</p>
        </Show>
        <For each={tries()}>{(r) => (
          <div class="tried"><p class="m">{modelName(r.model)} · {r.end ? `${costOfRun(r)} · ${dur(r.end - r.start)}` : "thinking…"}</p><Said text={r.summary || r.writing} /></div>
        )}</For>
      </section>
    </Show>
  );
}

