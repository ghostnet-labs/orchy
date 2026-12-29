// Figures the panels share, computed from the store and the clock.
import { createMemo, createSignal } from "solid-js";
import { ApprovalAnswer, GoalState } from "../gen/orchy/v1/events_pb";
import { MemberState, Role, RunKind, TaskState } from "../gen/orchy/v1/common_pb";
import { looking, room, type Goal, type Run, type Step } from "./state";

// One clock for the whole page, so every timer ticks together.
const [clockNow, setNow] = createSignal(Date.now());
setInterval(() => setNow(Date.now()), 1000);
// While looking back, it is then.
export const now = () => looking() || clockNow();

export const agents = createMemo(() =>
  room.order.map((id) => room.members[id]).filter((m) => m && !m.left && m.role !== Role.PERSON));

export const waiting = createMemo(() => room.approvals.filter((a) => a.answer === ApprovalAnswer.UNSPECIFIED));

export const running = (r: Run) => r.end === 0;

// The run the live panel follows: the one picked, else the newest running
// coding run, else the newest run.
export const [picked, setPicked] = createSignal("");
export const followed = createMemo(() => {
  const ids = room.runOrder;
  if (picked() && room.runs[picked()]) return room.runs[picked()];
  const live = [...ids].reverse().map((id) => room.runs[id]).filter(running);
  return live.find((r) => r.kind === RunKind.CODING) ?? live[0] ?? room.runs[ids[ids.length - 1]];
});

export const goalTasks = createMemo(() => room.taskOrder.map((id) => room.tasks[id]).filter((t) => t && t.goal === room.goal?.id && t.state !== TaskState.DROPPED));

// The work on the goal's tasks, and the planning and reviews done for it.
export const goalSpent = createMemo(() => room.runOrder.reduce((n, id) => (room.goal && room.runs[id].goal === room.goal.id ? n + room.runs[id].cost : n), 0));

/** What each agent has done for the goal on screen, helpers by themselves, and its latest run of any. */
export const crewWork = createMemo(() => {
  const out: Record<string, { usd: number; turns: number; ms: number; last: Run }> = {};
  for (const id of room.runOrder) {
    const r = room.runs[id], w = (out[r.member] ??= { usd: 0, turns: 0, ms: 0, last: r });
    w.last = r;
    if (r.goal === room.goal?.id) { w.usd += r.cost; w.turns++; w.ms += Math.max(0, r.end - r.start); }
  }
  return out;
});

export const spentToday = createMemo(() => {
  const midnight = new Date(now()).setHours(0, 0, 0, 0);
  return room.runOrder.reduce((sum, id) => (room.runs[id].end >= midnight ? sum + room.runs[id].cost : sum), 0);
});

/** Whether the goal on screen is over: it stays there until the next one starts. */
export const goalOver = () => [GoalState.FINISHED, GoalState.DROPPED].includes(room.goal?.state ?? 0) || (goalTasks().length > 0 && goalTasks().every((t) => t.state === TaskState.DONE));
/** Whether the goal is closed, which is when the next one can start. */
export const goalClosed = () => !room.goal || [GoalState.FINISHED, GoalState.DROPPED].includes(room.goal.state);
// What an agent last posted holds until the task it was about is done.
const stands = (id: string) => { const s = room.status[id]; return s && ![TaskState.DONE, TaskState.DROPPED].includes(room.tasks[s.task]?.state ?? 0) && !goalOver() ? s : undefined; };
/** When the goal should be ready by its agents' word, or 0. */
export const goalEta = () => Math.max(0, ...agents().map((m) => stands(m.id)?.eta ?? 0));
/** What an agent means to do next, if that is still ahead of it. */
export const nextOf = (id: string) => stands(id)?.next ?? "";

// Tokens per minute over the last 15 minutes of finished runs.
export const tokensPerMin = createMemo(() => {
  const since = now() - 15 * 60_000;
  let n = 0;
  for (const id of room.runOrder) {
    const r = room.runs[id];
    if (r.end >= since) n += r.tokensIn + r.tokensOut;
  }
  return n / 15;
});

/** Current run of a member, if any. */
export const runOf = (member: string) => {
  for (let i = room.runOrder.length - 1; i >= 0; i--) {
    const r = room.runs[room.runOrder[i]];
    if (r.member === member && running(r)) return r;
  }
};

export const median = (n: number[]) => { const s = n.filter(Boolean).sort((a, b) => a - b); return s.length ? s[Math.floor(s.length / 2)] : 0; };

/** How long since a run's last step ended, in ms: a test suite can print nothing for minutes. */
export const onStep = (r: Run) => { const last = r.steps.at(-1); return now() - Math.max(r.start, last ? last.at + last.ms : 0); };

/** The parts of a command line that could be the slow one. */
const parts = (line: string) => line.split(/&&|\|\||[;|\n]/).map((x) => x.replace(/\s*\d?>.*$/, "").trim()).filter((x) => x.length > 5 && !/^(cd|echo|cat|tail|head|grep|sed|git|exit)\b/.test(x));
/** How long what a run is waiting for took before in this room, in ms, or 0. */
export function usually(run: Run) {
  if (!run.doing) return 0;
  const its = parts(run.doing), before = room.runOrder.flatMap((id) => room.runs[id].steps).filter((s) => s.ms >= 5000);
  // A Reviewer's check is kept by its task, not its command.
  if (run.kind === RunKind.MODEL_CALL) return median(before.filter((s) => s.tool === "run_check").map((s) => s.ms));
  return Math.max(0, ...its.map((x) => median(before.filter((s) => parts(s.summary).includes(x)).map((s) => s.ms))));
}

const test = (s: Step) => s.tool === "run_check" || (s.tool === "Bash" && /\b(tests?|check|spec|pytest|jest|vitest)\b/i.test(s.summary));
/** Where a goal's time went, in ms. Where two things overlap, the first of these counts. */
export function timeOf(g: Goal): [string, string, number][] {
  type Span = [number, number];
  const tests: Span[] = [], coding: Span[] = [], review: Span[] = [], planning: Span[] = [], you: Span[] = [];
  const t = g.end || now();
  for (const id of room.runOrder) {
    const r = room.runs[id];
    if (r.goal !== g.id) continue;
    for (const s of r.steps) if (test(s)) tests.push([s.at, s.at + s.ms]);
    (r.kind === RunKind.CODING ? coding : room.members[r.member]?.role === Role.REVIEWER ? review : planning).push([r.start, r.end || t]);
  }
  for (const a of room.approvals) if (room.tasks[a.task]?.goal === g.id || (!a.task && a.at >= g.start && a.at <= t)) you.push([a.at, a.answeredAt || now()]);
  const kinds: [string, string, Span[]][] = [["Tests", "var(--amber)", tests], ["Coding", "var(--green)", coding], ["Review", "var(--pink)", review], ["Planning", "var(--violet)", planning], ["Waiting on you", "var(--lime)", you]];
  const all = kinds.flatMap(([, , s]) => s), edges = [...new Set([g.start, t, ...all.flat()])].filter((x) => x >= g.start).sort((a, b) => a - b);
  const took = kinds.map(() => 0);
  let rest = 0;
  for (let i = 1; i < edges.length; i++) {
    const [a, b] = [edges[i - 1], edges[i]], k = kinds.findIndex(([, , s]) => s.some(([x, y]) => x <= a && y >= b));
    if (k < 0) rest += b - a; else took[k] += b - a;
  }
  return [...kinds.map(([name, colour], i): [string, string, number] => [name, colour, took[i]]), ["Nothing under way", "var(--line-strong)", rest] as [string, string, number]].filter(([, , ms]) => ms >= 1000);
}

/** How far along a member is on its current task, 0–1, and whether it is over. */
export function progressOf(member: string): { p: number; over: boolean } {
  const m = room.members[member];
  if (!m) return { p: 0, over: false };
  if (m.state === MemberState.WAITING_ON_YOU) return { p: 1, over: false };
  const run = runOf(member);
  const t = run && room.tasks[run.task];
  if (!run || !t || !t.estMin) return { p: 0, over: false };
  const elapsedMin = (now() - run.start) / 60_000;
  const over = t.behindMin > 0 || elapsedMin > t.estMin;
  return { p: over ? 1 : elapsedMin / t.estMin, over };
}

/** Whoever leads an agent: itself, unless it is someone's helper. */
export const leadOf = (id: string) => room.members[id]?.parent || id;
export const leads = createMemo(() => agents().filter((m) => !m.parent));
export const midnight = () => new Date(now()).setHours(0, 0, 0, 0);
/** The room's daily cap as it is today, raised for the day or not, in micro-dollars. */
export const capToday = () => (room.lifted.day === midnight() ? Math.max(room.capMicros, room.lifted.micros) : room.capMicros);
const today = createMemo(() => {
  const out: Record<string, Run[]> = {}, from = midnight();
  for (const id of room.runOrder) { const r = room.runs[id]; if (!r.end || r.end >= from) (out[leadOf(r.member)] ??= []).push(r); }
  return out;
});
/** An agent's runs today, with its helpers'. */
export const runsToday = (id: string) => today()[id] ?? [];
export const costOf = (runs: Run[]) => runs.reduce((n, r) => n + r.cost, 0);
export const tokensOf = (runs: Run[]) => runs.reduce((n, r) => n + r.tokensIn + r.tokensOut, 0);

export type Talk = { a: string; b: string; count: number; last: number };
/** Who has said something to whom, or handed them work, in the last so many ms. */
export function talks(ms: number): Talk[] {
  const n: Record<string, Talk> = {}, since = Math.floor(now() / 60_000) * 60_000 - ms, crew = agents();
  const known = new Set(["you", ...crew.map((m) => m.id)]), named = (text: string) => crew.filter((m) => new RegExp(`@${m.name}\\b`, "i").test(text));
  const director = crew.find((m) => m.role === Role.DIRECTOR)?.id ?? "", reviewer = crew.find((m) => m.role === Role.REVIEWER)?.id ?? director;
  const add = (x: string, y: string, at: number) => {
    if (x === y || !known.has(x) || !known.has(y)) return;
    const [a, b] = [x, y].sort(), t = (n[`${a} ${b}`] ??= { a, b, count: 0, last: 0 });
    t.count++; t.last = Math.max(t.last, at);
  };
  for (const r of room.rows) {
    if (r.at < since) continue;
    if (r.to) { add(r.actor, r.to, r.at); continue; }
    const owner = room.tasks[r.task ?? ""]?.owner ?? "";
    if (r.lead) { add(r.actor, r.lead.startsWith("handed in") ? reviewer : owner, r.at); continue; }
    const to = named(r.text);
    for (const m of to) add(r.actor, m.id, r.at);
    if (!to.length && r.actor === "you" && ["CHAT", "ASK", "QUEUE", "STEER"].includes(r.kind)) add("you", director, r.at);
    if (!to.length && r.actor === director && r.kind === "CHAT") add("you", director, r.at);
  }
  return Object.values(n);
}

/** What an agent has in its context, or had in its latest run, and where that is summed up. */
export const contextOf = (id: string) => {
  const run = room.runOrder.map((r) => room.runs[r]).filter((r) => r.member === id && r.limit && (r.context || !r.end)).at(-1);
  return run && { used: run.context, limit: run.limit };
};
