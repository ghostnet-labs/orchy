import { For, Show, createEffect, createResource, createSignal, onCleanup, onMount } from "solid-js";
import { RunKind, RunResult, TaskState } from "../gen/orchy/v1/common_pb";
import { diff } from "../lib/conn";
import { setPicked } from "../lib/derive";
import { clock, dur, hueOf, money, shortModel, tokens } from "../lib/look";
import { nameOf, room, type Run } from "../lib/state";
import { Entry, focusComposer } from "./Stream";

// What the side panel shows: a task's own thread, or what one run did.
type Open = { task: string } | { run: string } | null;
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
  const task = () => { const o = open(); return o && "task" in o ? room.tasks[o.task] : undefined; };
  const run = () => { const o = open(); return o && "run" in o ? room.runs[o.run] : undefined; };
  return (
    <Show when={task() || run()}>
      <div class="scrim" onClick={() => setOpen(null)} />
      <aside class="drawer" role="dialog" aria-modal="true" aria-label={task() ? `Task ${task()!.id}` : "Run"}>
        <button class="close" aria-label="Close" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => setOpen(null)}>×</button>
        <Show when={task()}><TaskThread /></Show>
        <Show when={run()}><RunDetail r={run()!} /></Show>
      </aside>
    </Show>
  );

  function TaskThread() {
    const t = () => task()!;
    const runs = () => room.runOrder.map((id) => room.runs[id]).filter((r) => r.task === t().id);
    const spent = () => runs().reduce((n, r) => n + r.cost, 0);
    const about = () => room.rows.filter((r) => r.task === t().id || new RegExp(`\\b${t().id}\\b`).test(r.text) || r.lead?.endsWith(` ${t().id}`));
    const [change] = createResource(() => ({ id: t().id, moves: t().moves.length }), ({ id }) => diff(id));
    return (
      <>
        <header>
          <span class="m id">{t().id}</span>
          <h2>{t().title}</h2>
          <p class="m facts">{stateWord[t().state]} · {nameOf(room, t().owner)} · {money(spent())}{t().estMin ? ` · ${t().estMin} min estimate` : ""}
            <Show when={t().pr}>{(pr) => <> · <a href={pr().url} target="_blank" rel="noreferrer">#{pr().url.split("/").pop()} {pr().state} ↗</a></>}</Show></p>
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
                <span class="m">{clock(r.start)}</span><span>{nameOf(room, r.member)}</span><span class="m">{dur((r.end || Date.now()) - r.start)}</span><span class="m">{money(r.cost)}</span>
              </button>
            )}</For>
          </section>
        </Show>
        <Show when={change()}><section><span class="lbl">Changes</span><Diff text={change()!} /></section></Show>
        <footer><button class="chip" onClick={() => { const o = room.members[t().owner]; const id = t().id; setOpen(null); focusComposer(`@${(o?.name ?? "morgan").toLowerCase()} ${id}: `, 0); }}>Say something about it</button></footer>
      </>
    );
  }
}

// What one run cost and did. Its output is in the live run panel.
function RunDetail(p: { r: Run }) {
  const t = () => room.tasks[p.r.task];
  const result = () => (p.r.end ? (p.r.result === RunResult.OK ? "finished" : RunResult[p.r.result].toLowerCase().replaceAll("_", " ")) : "running");
  const facts = () => [
    ["Took", dur((p.r.end || Date.now()) - p.r.start)], ["Cost", money(p.r.cost)], ["Read", tokens(p.r.tokensIn + p.r.cacheRead)], ["From cache", `${hit(p.r)}%`],
    ["Wrote", tokens(p.r.tokensOut)], ["Steps", String(p.r.steps.length)],
  ];
  return (
    <>
      <header>
        <span class="m id">{kindWord[p.r.kind] ?? "run"}</span>
        <h2><span style={{ color: hueOf(room.members[p.r.member]) }}>{nameOf(room, p.r.member)}</span> {t() ? `on ${t()!.id}` : ""}</h2>
        <p class="m facts">{result()} · {clock(p.r.start)} · {shortModel(p.r.model)} · effort {["", "low", "medium", "high", "xhigh", "max"][p.r.effort]}</p>
      </header>
      <dl class="figs"><For each={facts()}>{([k, v]) => <div><dt class="lbl">{k}</dt><dd class="m">{v}</dd></div>}</For></dl>
      <Show when={p.r.summary}><section><span class="lbl">How it ended</span><p>{p.r.summary}</p></section></Show>
      <Show when={p.r.check}><section><span class="lbl">Proof</span><pre class="block">{p.r.check}</pre><p class="m hintline">+{p.r.added} −{p.r.removed} lines</p></section></Show>
      <section><span class="lbl">What it did</span>
        <ol class="steps">
          <For each={p.r.steps} fallback={<li class="dim">It answered without using a tool.</li>}>{(s) => (
            <li classList={{ failed: s.failed }}><span class="m t">{clock(s.at, true)}</span><span class="m tool">{s.tool}</span><span class="what">{s.summary}</span><span class="m">{s.ms >= 1000 ? dur(s.ms) : `${s.ms}ms`}</span></li>
          )}</For>
        </ol>
      </section>
      <footer>
        <button class="chip" onClick={() => { setPicked(p.r.id); setOpen(null); }}>Show its output</button>
        <Show when={t()}><button class="chip" onClick={() => setOpen({ task: p.r.task })}>Open {p.r.task}</button></Show>
      </footer>
    </>
  );
}

function Diff(p: { text: string }) {
  return <pre class="diff" tabindex="0"><For each={p.text.split("\n")}>{(l) => (
    <span classList={{ add: l[0] === "+" && !l.startsWith("+++"), del: l[0] === "-" && !l.startsWith("---"), at: l.startsWith("@@"), file: l.startsWith("diff ") }}>{l}{"\n"}</span>
  )}</For></pre>;
}
