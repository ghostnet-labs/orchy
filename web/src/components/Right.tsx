import { For, Show, createEffect, createMemo, createSignal, on, onCleanup, onMount } from "solid-js";
import { ApprovalAnswer } from "../gen/orchy/v1/events_pb";
import { Gate, OutputStream, RunResult } from "../gen/orchy/v1/common_pb";
import { command, output } from "../lib/conn";
import { answerCard } from "../lib/phone";
import { pinBottom } from "../lib/pin";
import { followed, leadOf, now, running, usually, waiting } from "../lib/derive";
import { dur, hueOf, money, modelName, tokens, took } from "../lib/look";
import { applyOutput, looking, nameOf, room } from "../lib/state";
import { OpenBrowser } from "./Browser";
import { ContextBar } from "./Crew";
import { setOpen } from "./Detail";
import { Said, focusComposer } from "./Stream";
import { tell } from "../lib/toast";
import { setView, small, view } from "../lib/view";

const typing = () => {
  const el = document.activeElement;
  return el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement;
};

// The needs-you card: the oldest waiting decision with its evidence, how long
// it has waited, and one-key answers (A approve, H hold, W why).
export function NeedsYou() {
  const a = () => waiting()[0];
  const [wrong, setWrong] = createSignal("");
  const [raw, setRaw] = createSignal(false);
  const [all, setAll] = createSignal(false); // on a phone, the description opened to its full length
  createEffect(on(() => a()?.id, () => setAll(false)));
  const answer = async (answer: ApprovalAnswer, chosenOption = a()?.recommended ?? 0) => {
    const card = a();
    if (!card || looking()) return;
    const bad = await answerCard(room.id, card.id, answer, chosenOption);
    setWrong(bad);
    if (bad || !small()) return;
    if (answer === ApprovalAnswer.ASK_WHY) { setView("chat"); tell(`${nameOf(room, card.actor)} will answer here`); } // the card stays on Now
    else tell(answer === ApprovalAnswer.HOLD ? "On hold: they won't go ahead" : `You chose: ${card.options[chosenOption] || "Approve"}`);
  };
  const others = () => a()!.options.map((text, i) => ({ text, i })).filter((o) => o.i !== a()!.recommended);
  onMount(() => {
    const key = (e: KeyboardEvent) => {
      if (typing() || e.metaKey || e.ctrlKey || e.altKey || !a()) return;
      const k = { a: ApprovalAnswer.APPROVE, h: ApprovalAnswer.HOLD, w: ApprovalAnswer.ASK_WHY }[e.key.toLowerCase()];
      if (k) { e.preventDefault(); answer(k); }
    };
    addEventListener("keydown", key);
    onCleanup(() => removeEventListener("keydown", key));
  });
  return (
    <Show when={a()} fallback={
      <section class="pnl needs calm" aria-label="Needs you">
        <div class="pnl-head"><span class="lbl">{small() ? "Nothing needs you" : "Needs you · 0"}</span></div>
        <p class="roomy" style={{ margin: "10px 0 0", color: "var(--fg-3)", "font-size": "13.5px" }}>Nothing is waiting on you. The crew brings decisions here with a recommendation.</p>
      </section>
    }>
      <section class="pnl needs" aria-label="Needs you">
        <div class="pnl-head">
          <span class="lbl" style={{ color: "var(--lime)" }}>Needs you · {waiting().length}</span>
          <span class="m" style={{ "font-size": "12px", color: "var(--fg-3)" }}>{nameOf(room, a()!.actor)} · waiting {dur(now() - a()!.at)}</span>
        </div>
        <h2>{a()!.summary}</h2>
        <Show when={a()!.pr}>{(pr) => (
          <div class="pr" classList={{ all: all() }}>
            <div class="m route"><span><span>{pr().head}</span> → <span>{pr().base}</span> at {pr().commit.slice(0, 7)}</span>
              <button class="rawbtn" aria-pressed={raw()} title="The description exactly as it will be published" onClick={() => setRaw(!raw())}>{raw() ? "Formatted" : "Raw"}</button></div>
            {/* Formatted to read; Raw shows exactly what will be published. */}
            <Show when={raw()} fallback={<div class="said prbody" tabindex="0" aria-label="The pull request's description"><Said text={pr().body} /></div>}>
              <pre tabindex="0" aria-label="The pull request's description, as it will be published">{pr().body}</pre>
            </Show>
            <Show when={small()}><button class="readall" aria-expanded={all()} onClick={() => setAll(!all())}>{all() ? "Show less" : "Read it all"}</button></Show>
          </div>
        )}</Show>
        <div class="evidence m"><For each={a()!.evidence}>{(e) => <span>{e}</span>}</For></div>
        <Show when={others().length}>
          <div class="others">
            <For each={others()}>{(o) => <button class="chip" onClick={() => answer(ApprovalAnswer.CHOOSE_OPTION, o.i)}>{o.text}</button>}</For>
          </div>
        </Show>
        <div class="answers">
          <button class="approve" onClick={() => answer(ApprovalAnswer.APPROVE)}>{a()!.options[a()!.recommended] || "Approve"}<kbd>A</kbd></button>
          <Show when={a()!.id.startsWith("browser:") || a()!.gate === Gate.PURCHASE || a()!.gate === Gate.OUTWARD_FACING}><Show when={view() !== "web"}><OpenBrowser /></Show></Show>
          <button class="chip" onClick={() => answer(ApprovalAnswer.HOLD)}>Hold<kbd>H</kbd></button>
          <button class="chip" onClick={() => answer(ApprovalAnswer.ASK_WHY)}>Why?<kbd>W</kbd></button>
        </div>
        <Show when={wrong()}><p class="fielderr" role="alert" style={{ margin: "8px 0 0" }}>{wrong()}</p></Show>
      </section>
    </Show>
  );
}

const icon = (tool: string, failed: boolean) =>
  failed ? ["✗", "var(--red)"] : tool === "Edit" || tool === "Write" ? ["✎", "var(--fg-2)"] : tool === "ask_peer" ? ["⇄", "var(--blue)"] : tool === "Bash" ? ["✓", "var(--green)"] : ["·", "var(--muted)"];
const lineColour: Record<number, string> = { [OutputStream.STDERR]: "var(--red)", [OutputStream.NARRATION]: "var(--green)", [OutputStream.STDOUT]: "var(--fg-2)" };

// The live run panel: the followed run's steps against its estimate and now,
// its elapsed time, tokens and cost, and its output as it streams.
export function LiveRun() {
  const r = followed;
  // The output stays on its newest line unless the person scrolls up.
  const pin = pinBottom();
  createEffect(on(() => r()?.id, pin.reset));
  const task = () => (r() ? room.tasks[r()!.task] : undefined);
  const member = () => (r() ? room.members[r()!.member] : undefined);
  const elapsed = () => (r() ? (r()!.end || now()) - r()!.start : 0);
  // How long since the last step ended: a test suite can print nothing for minutes.
  const onStep = () => { const last = r()!.steps.at(-1); return now() - Math.max(r()!.start, last ? last.at + last.ms : 0); };
  const est = () => (task()?.estMin ?? 0) * 60_000;
  // Scale: while it runs, the larger of the estimate and the elapsed time, plus
  // headroom; then just the time it took, or a quick run would be all at one end.
  const span = createMemo(() => (r() && !running(r()!) ? elapsed() : Math.max(est(), elapsed()) * 1.15) || 60_000);
  // A run that ended before the page opened hasn't sent its output.
  createEffect(on(() => (r() && r()!.end && !r()!.out.length && !looking() ? r()!.id : ""), (id) => { if (id) output(id).then((all) => all.forEach(applyOutput)); }));
  // Asked twice, as what it was in the middle of is lost.
  const [sure, setSure] = createSignal("");
  const stop = () => { const id = r()!.id; if (sure() === id) { setSure(""); command({ case: "stopRun", value: { runId: id } }); } else { setSure(id); setTimeout(() => setSure(""), 4000); } };
  // A phone has room for the last few steps, in words; Inspect has them all.
  const steps = () => (small() ? r()!.steps.slice(-6) : r()!.steps);
  const pos = (t: number) => `${Math.max(0, Math.min(100, ((t - r()!.start) / span()) * 100))}%`;
  const badge = () => {
    if (!r()) return { t: "", c: "" };
    if (running(r()!)) return task()?.behindMin ? { t: `RUNNING · +${task()!.behindMin} MIN`, c: "var(--amber)" } : { t: "RUNNING", c: "var(--green)" };
    return r()!.result === RunResult.OK ? { t: "FINISHED", c: "var(--fg-3)" } : { t: RunResult[r()!.result], c: "var(--red)" };
  };
  return (
    <section class="pnl liverun" aria-label="Live run">
      <Show when={r()} fallback={<><div class="pnl-head"><span class="lbl">Live run</span></div><p style={{ color: "var(--fg-3)" }}>No runs yet.</p></>}>
        <div class="pnl-head">
          <span class="lbl">Live run</span>
          <span class="m roomy" style={{ "font-size": "12px", color: "var(--muted)", "margin-right": "auto" }}>{r()!.id.length === 26 ? r()!.id.slice(-6).toLowerCase() : r()!.id} · following</span>
          <span class="m badge" style={{ color: badge().c }}>{badge().t}</span>
        </div>
        <div class="runhead">
          <div style={{ flex: 1, "min-width": 0 }}>
            <div style={{ "font-size": "16px", "font-weight": 600, color: hueOf(member()) }}>
              <span class="roomy">{member()?.name ?? r()!.member}<span style={{ color: "var(--fg)" }}> · </span></span><span style={{ color: "var(--fg)" }}>{task() ? `${task()!.id} ${task()!.title}` : "turn"}</span>
            </div>
            <div class="m" style={{ "font-size": "12px", color: "var(--fg-3)", "margin-top": "3px" }}>{modelName(r()!.model)} · effort {["", "low", "medium", "high", "xhigh", "max"][r()!.effort]}{est() ? ` · estimated ${task()!.estMin} min` : ""}</div>
          </div>
          <div class="figures m">
            <div><div class="lbl">Elapsed</div><div>{dur(elapsed())}</div></div>
            <div><div class="lbl">Tokens</div><div>{r()!.end || r()!.cost ? tokens(r()!.tokensIn + r()!.tokensOut) : "…"}</div></div>
            <div><div class="lbl">Cost</div><div>{r()!.end || r()!.cost ? money(r()!.cost) : "…"}</div></div>
          </div>
        </div>
        <ContextBar id={r()!.member} />
        <div class="trace">
          <Show when={est() && est() < span()}>
            <div class="mark" style={{ position: "absolute", left: `calc(166px + (100% - 166px) * ${est() / span()})`, top: 0, bottom: 0, "border-left": "1px dashed var(--amber)", "z-index": 1 }} title={`estimate ${task()!.estMin} min`} />
          </Show>
          <Show when={running(r()!)}>
            <div class="mark" style={{ position: "absolute", left: `calc(166px + (100% - 166px) * ${elapsed() / span()})`, top: 0, bottom: 0, width: "1px", background: "var(--lime)", "box-shadow": "0 0 8px var(--lime)", "z-index": 1 }} />
          </Show>
          <Show when={steps().length < r()!.steps.length}><button class="linkbtn" onClick={() => setOpen({ run: r()!.id })}>See all {r()!.steps.length} steps</button></Show>
          <For each={steps()}>{(s) => {
            const [i, c] = icon(s.tool, s.failed);
            return (
              <div class="trace-row">
                <span class="i m" style={{ color: c }}>{i}</span>
                <span class="n" title={s.summary}>{s.tool} {s.summary}</span>
                <div class="lane"><span class="grow" style={{ left: pos(s.at), width: `${Math.max(0.8, (s.ms / span()) * 100)}%`, background: c }} /></div>
                <span class="m took">{took(s.ms)}</span>
              </div>
            );
          }}</For>
        </div>
        <div class="term m" classList={{ over: !running(r()!) }} role="log" aria-label="Live output" ref={pin.box} onScroll={pin.onScroll}>
          <div class="term-head"><span>{running(r()!) ? `live output · step ${r()!.steps.length}` : "output"}</span><span>stdout + stderr</span></div>
          <div ref={pin.content}>
            <For each={r()!.out}>{(l, i) => (
              <div class={i() === r()!.out.length - 1 ? "fresh" : ""} style={{ color: lineColour[l.stream] ?? "var(--fg-2)" }}>
                {l.stream === OutputStream.NARRATION ? `→ ${l.text}` : l.text}
              </div>
            )}</For>
            <Show when={!running(r()!) && !r()!.out.length}><div style={{ color: "var(--fg-3)" }}>It printed nothing.</div></Show>
            <Show when={running(r()!)}><div><span class="caret" style={{ display: "inline-block", width: "7px", height: "13px", background: "var(--green)", "vertical-align": "-2px" }} />
              <Show when={onStep() > 5000}><span style={{ color: "var(--fg-3)" }}> still working · {dur(onStep())} on this step{usually(r()!) ? `, usually ${dur(usually(r()!))}` : ""}</span></Show>
            </div></Show>
          </div>
        </div>
        <div style={{ display: "flex", gap: "6px", "flex-wrap": "wrap" }}>
          <button class="chip" onClick={() => setOpen({ run: r()!.id })}>Inspect</button>
          <Show when={room.members[leadOf(r()!.member)]}>{(m) => <button class="chip" onClick={() => focusComposer(`@${m().name.toLowerCase()} `)}>Message {m().name}</button>}</Show>
          <button class="chip" onClick={() => focusComposer("@rowan ")}>Ask a peer</button>
          <button class="chip danger" classList={{ sure: sure() === r()!.id }} disabled={!running(r()!)} onClick={stop}>{sure() === r()!.id ? "Sure?" : "Stop"}</button>
        </div>
      </Show>
    </section>
  );
}
