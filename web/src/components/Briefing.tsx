import { For, Show, createMemo, createSignal } from "solid-js";
import { GoalState } from "../gen/orchy/v1/events_pb";
import { MemberState, Role, RunResult, TaskState } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { agents, capToday, costOf, goalTasks, leadOf, leads, midnight, now, waiting } from "../lib/derive";
import { clock, hueOf, money, shortModel } from "../lib/look";
import { nameOf, room } from "../lib/state";
import { setView } from "../lib/view";
import { since } from "./Brief";
import { setOpen } from "./Detail";
import { NeedsYou } from "./Right";
import { Composer, Entry, Said, focusComposer } from "./Stream";

const HOUR = 3_600_000;
const periods: [string, string][] = [["looked", "Since you looked"], ["today", "Today"], ["week", "7 days"]];
const [period, setPeriod] = createSignal("looked");
const list = (xs: string[]) => (xs.length < 2 ? xs.join("") : `${xs.slice(0, -1).join(", ")} and ${xs.at(-1)}`);

// Briefing: a front page of the room. What matters most as the headline, your
// decisions beside it, and what shipped, is under way and was spent below.
export default function Briefing() {
  const looked = () => room.rows.find((r) => r.seq > since())?.at;
  // With nothing new since you looked, today is the story.
  const of = () => (period() === "looked" && !looked() ? "today" : period());
  const from = () => (of() === "looked" ? looked()! : of() === "today" ? midnight() : now() - 7 * 24 * HOUR);
  const span = () => Math.max(60_000, now() - from());
  const rows = createMemo(() => room.rows.filter((r) => r.at >= from()));
  const runs = createMemo(() => room.runOrder.map((id) => room.runs[id]).filter((r) => !r.end || r.end >= from()));
  const director = () => agents().find((m) => m.role === Role.DIRECTOR);

  const tasks = goalTasks;
  const done = () => tasks().filter((t) => t.state === TaskState.DONE).length;
  const open = () => tasks().filter((t) => t.state !== TaskState.DONE);
  const headline = () => {
    const w = waiting().length, stuck = tasks().find((t) => t.state === TaskState.BLOCKED), late = open().find((t) => t.behindMin > 0), g = room.goal;
    if (w) return w > 1 ? `${w} decisions are waiting on you` : "One decision is waiting on you";
    if (stuck) return `${stuck.id} is stuck: ${stuck.title}`;
    if (late) return `${late.id} is running ${late.behindMin} minutes late`;
    if (!g) return `All quiet in ${room.name}`;
    if (g.state !== GoalState.ACTIVE || (tasks().length && !open().length)) return `Finished: ${g.title}`;
    return tasks().length ? `${done()} of ${tasks().length} done: ${g.title}` : `Getting started: ${g.title}`;
  };
  const standfirst = () => {
    const busy = leads().filter((m) => m.state === MemberState.WORKING || m.state === MemberState.THINKING).map((m) => m.name);
    const eta = Math.max(0, ...Object.values(room.status).map((s) => s.eta)), spent = costOf(runs());
    return [
      waiting()[0] && room.goal && `The goal is “${room.goal.title}”.`,
      tasks().length > 0 && !headline().includes(" done: ") && `${done()} of ${tasks().length} ${tasks().length === 1 ? "task is" : "tasks are"} done.`,
      busy.length > 0 ? `${list(busy)} ${busy.length === 1 ? "is" : "are"} at work${eta > now() ? `, ready about ${clock(eta)}` : ""}.` : room.paused ? "The room is paused." : "Nobody is working right now.",
      spent > 0 && `The crew spent ${money(spent)} in this time.`,
    ].filter(Boolean).join(" ");
  };
  const digest = () => rows().filter((r) => r.kind === "DIGEST").at(-1);
  const stories = () => rows().filter((r) => r.actor !== "you" && (r.lead || r.kind === "FIXED" || r.kind === "CONSULT")).slice(-6).reverse();
  const [asked, setAsked] = createSignal(0);
  const write = async () => { const at = now(); const r = await command({ case: "briefMe", value: { sinceSeq: BigInt((rows()[0]?.seq ?? 1) - 1) } }); if (r.ok) setAsked(at); };
  const decided = () => rows().length ? room.decisions.filter((d) => d.at >= from() && d.actor !== "you").slice(-4).reverse() : [];
  const quote = createMemo(() => {
    for (const r of [...rows()].reverse()) {
      const said = r.kind === "CONSULT" ? r.replies?.at(-1) : r.kind === "FIXED" ? r : undefined;
      if (said?.text) return { who: said.actor, at: r.at, kind: r.kind, text: said.text.replace(/[*`]/g, "").split(/(?<=[.!?])\s/).slice(0, 2).join(" ").slice(0, 260) };
    }
  });
  const shipped = () => room.taskOrder.map((id) => room.tasks[id]).filter((t) => t.state === TaskState.DONE && (t.moves.at(-1) ?? 0) >= from()).reverse();
  const bars = () => {
    const n = 12, out = Array<number>(n).fill(0);
    for (const r of runs()) out[Math.max(0, Math.min(n - 1, Math.floor((((r.end || now()) - from()) / span()) * n)))] += r.cost;
    const most = Math.max(...out, 0.01);
    return out.map((v) => ({ v, h: v ? Math.max(3, (v / most) * 44) : 1 }));
  };
  const health = () => {
    const read = runs().reduce((n, r) => n + r.tokensIn + r.cacheRead, 0), count = (n: number, what: string) => `${n} ${what}${n === 1 ? "" : "s"}`;
    return [count(runs().filter((r) => r.end && r.result === RunResult.FAILED).length, "failed run"), `${rows().filter((r) => r.lead?.startsWith("sent back")).length} sent back`,
      count(rows().filter((r) => r.kind === "CONSULT").length, "second opinion"), read ? `${Math.round((100 * runs().reduce((n, r) => n + r.cacheRead, 0)) / read)}% from cache` : ""].filter(Boolean).join(" · ");
  };
  const when = (t: number) => new Date(t).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit", hour12: false });
  const pct = (t: number) => `${Math.max(0, Math.min(100, ((t - from()) / span()) * 100))}%`;
  const about = (d: { actor: string; what: string }, undo: boolean) => focusComposer(undo ? `@${nameOf(room, d.actor).toLowerCase()} Undo this decision: “${d.what}”. Instead: ` : `@${nameOf(room, d.actor).toLowerCase()} About your decision “${d.what}”: `, 0);

  return (
    <main class="briefing">
      <div class="masthead">
        <span class="paper-room">{room.name}</span>
        <h1 class="serif">The Room Report</h1>
        <div class="dateline">
          <span>{new Date(now()).toLocaleDateString([], { weekday: "long", day: "numeric", month: "long" })} · {clock(now())}</span>
          <span class="periods" role="radiogroup" aria-label="How far back"><For each={periods}>{([k, label]) => <button role="radio" aria-checked={of() === k} disabled={k === "looked" && !looked()} title={k === "looked" && !looked() ? "Nothing new since then" : undefined} onClick={() => setPeriod(k)}>{label}</button>}</For></span>
        </div>
      </div>

      <div class="front">
        <article class="lead">
          <span class="kick">{waiting().length ? "Waiting on you" : "Lead"}</span>
          <h2 class="serif" classList={{ long: headline().length > 60 }}>{headline()}</h2>
          <p class="serif standfirst">{standfirst()}</p>
          <Show when={digest()} fallback={
            <>
              <Show when={stories().length} fallback={<p class="dim">Nothing was handed in, passed or fixed in this time.</p>}>
                <ol class="stories"><For each={stories()}>{(r) => <li><span class="m">{clock(r.at)}</span><Entry r={r} /></li>}</For></ol>
              </Show>
              <Show when={director()}><button class="textlink" disabled={asked() > 0} onClick={write}>{asked() ? `${director()!.name} is writing it up…` : `Have ${director()!.name} write it up`}</button></Show>
            </>
          }>{(d) => <div class="x columns"><Said text={d().text} /></div>}</Show>
          <div class="strip" role="img" aria-label="When each agent worked">
            <div class="m hours"><span>{when(from())}</span><span>{when(from() + span() / 2)}</span><span>now</span></div>
            <For each={leads()}>{(m) => (
              <div class="striprow"><span>{m.name}</span><div><For each={runs().filter((r) => leadOf(r.member) === m.id)}>{(r) => <i style={{ left: pct(r.start), right: `calc(100% - ${pct(r.end || now())})`, background: hueOf(m) }} />}</For></div></div>
            )}</For>
          </div>
        </article>

        <aside class="beside">
          <NeedsYou />
          <Show when={decided().length}>
            <section><h3 class="kick">Decided without you · {decided().length}</h3>
              <For each={decided()}>{(d) => (
                <div class="choice"><p><b>{d.what}</b> {d.why} <span class="dim">{nameOf(room, d.actor)}</span></p><span><button class="textlink" onClick={() => about(d, true)}>Undo</button><button class="textlink" onClick={() => about(d, false)}>Discuss</button></span></div>
              )}</For>
            </section>
          </Show>
          <Show when={quote()}>{(q) => (
            <section><h3 class="kick">From the room · {clock(q().at)}</h3>
              <blockquote class="serif">“{q().text}”</blockquote>
              <p class="dim">{nameOf(room, q().who)}, {q().kind === "FIXED" ? "on what they fixed" : "giving a second opinion"}</p>
            </section>
          )}</Show>
        </aside>
      </div>

      <div class="fold">
        <section><h3 class="kick">Shipped</h3>
          <For each={shipped().slice(0, 6)} fallback={<p class="dim">Nothing yet.</p>}>{(t) => <p><button class="opens" onClick={() => setOpen({ task: t.id })}><b>{t.id}</b> {t.title}</button><Show when={t.pr}>{(pr) => <> <a href={pr().url} target="_blank" rel="noreferrer">#{pr().url.split("/").pop()} {pr().state}</a></>}</Show></p>}</For>
        </section>
        <section><h3 class="kick">In flight</h3>
          <For each={open().slice(0, 6)} fallback={<p class="dim">Nothing.</p>}>{(t) => <p><button class="opens" onClick={() => setOpen({ task: t.id })}><b>{t.id}</b> {t.title}</button> <span class={t.behindMin > 0 || t.state === TaskState.BLOCKED ? "late" : "dim"}>{t.behindMin > 0 ? `${t.behindMin} min behind` : { [TaskState.TODO]: "to do", [TaskState.DOING]: nameOf(room, t.owner), [TaskState.REVIEW]: "in review", [TaskState.BLOCKED]: "stuck" }[t.state as number]}</span></p>}</For>
        </section>
        <section><h3 class="kick">Spend</h3>
          <div class="spendfig"><div><b class="serif">{money(costOf(runs()))}</b><span class="dim">{of() === "today" && capToday() ? `of ${money(capToday() / 1e6)} today` : periods.find(([k]) => k === of())![1].toLowerCase()}</span></div>
            <svg viewBox="0 0 140 44" role="img" aria-label="Spend over this time"><For each={bars()}>{(b, i) => <rect x={i() * 12} y={44 - b.h} width="9" height={b.h} fill={i() === 11 ? "var(--lime)" : "var(--fg)"}><title>{money(b.v)}</title></rect>}</For></svg></div>
        </section>
        <section><h3 class="kick">Crew</h3>
          <table><tbody><For each={leads()}>{(m) => <tr><td>{m.name}</td><td class="m dim">{shortModel(m.model)}</td><td class="m">{money(costOf(runs().filter((r) => leadOf(r.member) === m.id)))}</td></tr>}</For></tbody></table>
        </section>
      </div>

      <div class="fold thin">
        <section><h3 class="kick">Noticed, parked</h3><For each={room.notices.slice(-3)} fallback={<p class="dim">Nothing.</p>}>{(n) => <p>{n.what} <button class="textlink" onClick={() => command({ case: "promoteNotice", value: { noticeId: n.id } })}>Do it</button></p>}</For></section>
        <section><h3 class="kick">Up next</h3><For each={room.queue.slice(0, 3)} fallback={<p class="dim">The Queue is empty.</p>}>{(q) => <p>{q.text}</p>}</For></section>
        <section><h3 class="kick">Team health</h3><p>{health()}</p><p><button class="textlink" onClick={() => setView("mission")}>Open mission control →</button></p></section>
      </div>
      <Composer />
    </main>
  );
}
