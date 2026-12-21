import { For, Show, createMemo, createResource } from "solid-js";
import { Provider, Role, RunKind, RunResult, TaskState } from "../gen/orchy/v1/common_pb";
import { GoalState } from "../gen/orchy/v1/events_pb";
import { command, models } from "../lib/conn";
import { agents, capToday, now, spentToday, tokensPerMin } from "../lib/derive";
import { dur, hueOf, money, plural, shortModel, tokens } from "../lib/look";
import { nameOf, room, type Run } from "../lib/state";
import { Spend } from "./Crew";
import { configOf } from "./CrewEditor";
import KeyUsage from "./KeyUsage";

const DAY = 86_400_000;
const runs = createMemo(() => room.runOrder.map((id) => room.runs[id]));
const median = (n: number[]) => { const s = n.filter(Boolean).sort((a, b) => a - b); return s.length ? s[Math.floor(s.length / 2)] : 0; };
const share = (rs: Run[]) => { const read = rs.reduce((n, r) => n + r.cacheRead, 0), all = read + rs.reduce((n, r) => n + r.tokensIn, 0); return all ? Math.round((100 * read) / all) : 0; };

// An amount that fits over a day's bar.
const short = (usd: number) => usd.toFixed(usd >= 100 ? 0 : usd >= 10 ? 1 : 2);

// What a group of runs comes to.
function sum(rs: Run[]) {
  const over = rs.filter((r) => r.end);
  return {
    n: over.length, cost: over.reduce((n, r) => n + r.cost, 0), p50: median(over.filter((r) => r.kind === RunKind.MODEL_CALL).map((r) => r.latency)),
    tokens: over.reduce((n, r) => n + r.tokensIn + r.cacheRead + r.tokensOut, 0), cache: share(over),
    refused: over.filter((r) => r.result === RunResult.REFUSED).length, failed: over.filter((r) => r.result === RunResult.FAILED).length,
  };
}

// Spend and models: where the money went and goes, and how each agent's model
// is doing, with another a click away.
export default function Costs() {
  const [offered] = createResource(models, { initialValue: [] });
  const cap = () => capToday() / 1e6;
  const burn = () => runs().reduce((n, r) => (r.end > now() - 3_600_000 ? n + r.cost : n), 0);
  const capAt = () => {
    const left = cap() - spentToday();
    if (!cap() || !burn()) return "";
    if (left <= 0) return "The cap is reached.";
    const t = now() + (left / burn()) * 3_600_000;
    return t < new Date(now()).setHours(24, 0, 0, 0) ? `At this rate the cap is reached about ${new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })}.` : "The cap isn't in sight today.";
  };
  const days = createMemo(() => {
    const midnight = new Date(now()).setHours(0, 0, 0, 0);
    return Array.from({ length: 14 }, (_, i) => {
      const from = new Date(midnight - (13 - i) * DAY).setHours(0, 0, 0, 0), to = new Date(from + DAY * 1.5).setHours(0, 0, 0, 0);
      return { from, usd: runs().reduce((n, r) => (r.end >= from && r.end < to ? n + r.cost : n), 0) };
    });
  });
  const most = () => Math.max(cap(), ...days().map((d) => d.usd), 0.01);
  const goals = createMemo(() => Object.values(room.goals).reverse().map((g) => {
    const tasks = room.taskOrder.map((id) => room.tasks[id]).filter((t) => t.goal === g.id && t.state !== TaskState.DROPPED);
    const spent = runs().reduce((n, r) => (r.goal === g.id ? n + r.cost : n), 0);
    const done = tasks.filter((t) => t.state === TaskState.DONE || t.state === TaskState.REVIEW);
    const each = done.length ? done.reduce((n, t) => n + runs().reduce((m, r) => (r.task === t.id ? m + r.cost : m), 0), 0) / done.length : 0;
    return { g, spent, tasks: tasks.length, done: done.length, likely: g.state === GoalState.ACTIVE && each ? spent + each * (tasks.length - done.length) : 0 };
  }));
  const byModel = createMemo(() => agents().filter((m) => !m.parent).map((m) => {
    const mine = runs().filter((r) => r.member === m.id || room.members[r.member]?.parent === m.id);
    const names = [...new Set(mine.map((r) => r.model))];
    return { m, rows: (names.includes(m.model) ? names : [...names, m.model]).map((model) => ({ model, now: model === m.model, ...sum(mine.filter((r) => r.model === model)) })).sort((a, b) => Number(b.now) - Number(a.now)) };
  }));
  const swap = (id: string, model: string) => {
    const x = offered().find((o) => o.id === model);
    command({ case: "upsertMember", value: { memberId: id, config: { ...configOf(room.members[id]), model, provider: x?.provider === "openai" ? Provider.OPENAI : Provider.ANTHROPIC } } });
  };
  return (
    <main class="page costs">
      <header class="page-head"><div><h1>Spend and models</h1><p>{money(spentToday())} today of {money(cap())}, {money(burn())} in the last hour, {tokens(Math.round(tokensPerMin()))} tokens a minute now. {capAt()}</p></div></header>
      <div class="costgrid">
        <div class="stack"><Spend /><KeyUsage /></div>
        <section class="pnl card" aria-label="Last 14 days">
          <span class="lbl">Last 14 days, in dollars</span>
          <div class="days" role="img" aria-label={days().map((d) => `${new Date(d.from).toLocaleDateString()}: ${money(d.usd)}`).join(", ")}>
            <div class="capline" style={{ bottom: `calc(18px + ${(cap() / most()) * 100}% * .82)` }}><span class="m">cap {money(cap())}</span></div>
            <For each={days()}>{(d) => <div class="day" title={money(d.usd)}><span class="m amount">{d.usd >= 0.01 ? short(d.usd) : ""}</span><i style={{ height: `${(d.usd / most()) * 82}%` }} /><span class="m">{new Date(d.from).getDate()}</span></div>}</For>
          </div>
        </section>
        <section class="pnl card" aria-label="Goals">
          <span class="lbl">Goals against their budgets</span>
          <For each={goals()} fallback={<p class="dim">No goal yet.</p>}>{(x) => (
            <div class="goalcost">
              <div><b>{x.g.title}</b><span class="m">{money(x.spent)}{x.g.budget ? ` of ${money(x.g.budget)}` : ""}</span></div>
              <span class="bar"><span style={{ width: `${x.g.budget ? Math.min(100, (100 * x.spent) / x.g.budget) : 0}%`, background: x.g.budget && x.spent > x.g.budget * 0.85 ? "var(--amber)" : "var(--lime)" }} /></span>
              <span class="m hintline">{x.done} of {plural(x.tasks, "task")} done{x.likely ? `, likely to come to ${money(x.likely)}` : ""}{x.likely && x.g.budget && x.likely > x.g.budget ? ", past its budget" : ""}</span>
            </div>
          )}</For>
        </section>
      </div>
      <section class="pnl worktable" aria-label="Models">
        <table>
          <thead><tr><th>Agent</th><th>Model</th><th class="r">Runs</th><th class="r">Usual answer time</th><th class="r">Tokens</th><th class="r">From cache</th><th class="r">Refused</th><th class="r">Failed</th><th class="r">Per run</th><th class="r">Cost</th></tr></thead>
          <tbody><For each={byModel()}>{({ m, rows }) => <For each={rows}>{(r, i) => (
            <tr classList={{ past: !r.now, none: !r.n }}>
              <td style={{ color: hueOf(m) }}>{i() === 0 ? nameOf(room, m.id) : ""}</td>
              <td><Show when={r.now} fallback={<span class="m">{shortModel(r.model)} <span class="dim">before</span></span>}>
                <select class="m" aria-label={`${m.name}'s model`} value={r.model} onChange={(e) => swap(m.id, e.currentTarget.value)}>
                  <For each={offered().filter((o) => o.provider === "anthropic" || m.role !== Role.ENGINEER)}>{(o) => <option value={o.id} selected={o.id === r.model}>{shortModel(o.id)}</option>}</For>
                  <Show when={!offered().some((o) => o.id === r.model)}><option value={r.model} selected>{shortModel(r.model)}</option></Show>
                </select>
              </Show></td>
              <td class="m r" data-is="Runs">{r.n}</td><td class="m r" data-is="Answers in">{r.p50 ? (r.p50 < 60_000 ? `${(r.p50 / 1000).toFixed(1)}s` : dur(r.p50)) : "–"}</td><td class="m r" data-is="Tokens">{tokens(r.tokens)}</td><td class="m r" data-is="Cached">{r.n ? `${r.cache}%` : "–"}</td>
              <td class="m r" data-is="Refused" classList={{ nil: !r.refused }}>{r.refused || "–"}</td><td class="m r" data-is="Failed" classList={{ nil: !r.failed }} style={{ color: r.failed ? "var(--red)" : undefined }}>{r.failed || "–"}</td><td class="m r" data-is="Per run">{r.n ? money(r.cost / r.n) : "–"}</td><td class="m r" data-is="Cost">{money(r.cost)}</td>
            </tr>
          )}</For>}</For></tbody>
        </table>
        <p class="hintline">A new model takes over from the agent's next call. The rows marked “before” are what it did on others, to compare.</p>
      </section>
    </main>
  );
}
