// Figures the panels share, computed from the store and the clock.
import { createMemo, createSignal } from "solid-js";
import { ApprovalAnswer } from "../gen/orchy/v1/events_pb";
import { MemberState, Role, RunKind, TaskState } from "../gen/orchy/v1/common_pb";
import { looking, room, type Run } from "./state";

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

// What the work on the goal's tasks has cost.
// The work on the goal's tasks, and the planning and reviews done for it.
export const goalSpent = createMemo(() => room.runOrder.reduce((n, id) => (room.goal && room.runs[id].goal === room.goal.id ? n + room.runs[id].cost : n), 0));

export const spentToday = createMemo(() => {
  const midnight = new Date(now()).setHours(0, 0, 0, 0);
  return room.runOrder.reduce((sum, id) => (room.runs[id].end >= midnight ? sum + room.runs[id].cost : sum), 0);
});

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
