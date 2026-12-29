// The room as the UI sees it: every panel reads this store, and the store is
// built only by folding the room's events (and live output) in order, the same
// way orchyd builds its views.
import { modelName } from "./look";
import { batch, createSignal } from "solid-js";
import { createStore, produce } from "solid-js/store";
import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { Event } from "../gen/orchy/v1/events_pb";
import { ApprovalAnswer, GoalState, PullRequestState } from "../gen/orchy/v1/events_pb";
import type { RoomSettings } from "../gen/orchy/v1/events_pb";
import {
  Effort, Gate, MemberState, MessageKind, OutputStream, Provider, Role, RunKind, RunResult, TaskState,
} from "../gen/orchy/v1/common_pb";
import type { OutputChunk } from "../gen/orchy/v1/client_pb";

export type Member = {
  id: string; name: string; role: Role; model: string; provider: Provider; effort: Effort;
  state: MemberState; left: boolean; parent: string; budget: number; ctxCap: number; instructions: string; tools: string[]; helperModel: string; helperEffort: Effort;
};
export type Settings = {
  dailyCap: number; heartbeatMinutes: number; activeGoalLimit: number; hopLimit: number; fixAttempts: number;
  peerConsults: number; consultTokens: number; taskBudgetFactor: number; needsYouReminderMinutes: number;
  summaryAfterMessages: number; summaryAfterTokens: number; registries: string[]; digestHour: number; helpers: number; sites: string[]; setup: string[];
};
export type Changed = { path: string; added: number; removed: number }; // what a branch does to one file
export type Task = {
  id: string; title: string; owner: string; goal: string; state: TaskState;
  estMin: number; estTokens: number; files: string[]; criteria: string[]; behindMin: number; createdAt: number; moves: number[]; deps: string[]; changed: Changed[]; // as last handed in
  pr?: { url: string; state: "open" | "failing" | "merged" | "closed" };
};
export type Step = { index: number; tool: string; summary: string; at: number; ms: number; failed: boolean };
export type Line = { seq: bigint; stream: OutputStream; text: string };
export type Run = {
  id: string; member: string; task: string; goal: string; kind: RunKind; model: string; effort: Effort;
  start: number; end: number; result: RunResult; steps: Step[];
  tokensIn: number; tokensOut: number; cacheRead: number; cost: number; plan: boolean; latency: number; summary: string; check: string; forkedFrom: string;
  added: number; removed: number; out: Line[]; lastOut: bigint; steered: string[];
  partial: boolean; // the last line isn't finished
  context: number; limit: number; // tokens in its context at its latest step, and where that is summed up
  writing: string; // what the agent has written since its last step
  doing: string; // the command it is waiting for, if that is known
  most: number; // and how long that may take, in ms, or 0
};
export type Kind = "CHAT" | "ASK" | "QUEUE" | "STEER" | "DIGEST" | "STATUS" | "HEARTBEAT" | "EVENT" | "CONSULT" | "FIXED" | "BEHIND" | "NEEDS YOU" | "DECIDED";
export type Row = { seq: number; at: number; kind: Kind; actor: string; to?: string; text: string; id?: string; thread?: string; replies?: Row[];
  re?: { actor: string; text: string }; answers?: number; // what it answers, and how many are in the thread it started
  main?: boolean; // worth seeing among what people say, though it is an event: your answer to a card, and what came of it
  repeats?: number; since?: number; link?: string;
  lead?: string; about?: string; // "passed T-2", and its title
  task?: string; detail?: string; // the task it happened on, and the evidence behind it
  changed?: Changed[]; // the files of what was handed in
  files?: { id: string; name: string; type: string; size: number }[]; // what the person attached
  status?: Status };
export type Approval = {
  id: string; gate: Gate; summary: string; evidence: string[]; options: string[]; recommended: number;
  at: number; actor: string; event: string; task: string; answer: ApprovalAnswer; answeredAt: number;
  pr?: { repo: string; base: string; head: string; commit: string; title: string; body: string };
};
export type Status = { at: number; done: string; doing: string; next: string; onTrack: boolean; eta: number; why: string; task: string };

export type Goal = { id: string; title: string; budget: number; state: GoalState; start: number; end: number; ahead: boolean }; // ahead: you approved its pull request in advance

export type Repeat = { id: string; text: string; days: number[]; minute: number; usd: number; off: boolean; openPr: boolean };
export type Room = {
  id: string; name: string; colour: string; repo: string; branch: string; capMicros: number; lifted: { day: number; micros: number }; // what the cap was raised to, for one day
  paused: boolean;
  isolation: number; settings: Settings | null; settingsMsg: RoomSettings | null; // as orchyd sent them
  held: { on: boolean; reason: number; site: string }; // the person has the room's browser
  goal: Goal | null; goals: Record<string, Goal>;
  members: Record<string, Member>; order: string[];
  tasks: Record<string, Task>; taskOrder: string[];
  runs: Record<string, Run>; runOrder: string[];
  rows: Row[]; approvals: Approval[]; status: Record<string, Status>;
  queue: { id: string; text: string; urgent: boolean; repeat: string; after?: { name: string; title: string } }[];
  repeats: Repeat[]; repeating: Record<string, string>; // each repeat's latest goal
  notices: { id: string; what: string; where: string }[];
  decisions: { seq: number; at: number; actor: string; what: string; why: string }[];
  lastSeq: bigint; loaded: boolean; loadedSeq: number; // rows after loadedSeq arrived live
};

const empty = (id: string): Room => ({
  id, name: id, colour: "#D4FF3F", repo: "", branch: "", capMicros: 0, lifted: { day: 0, micros: 0 }, paused: false, goal: null, goals: {}, isolation: 0, settings: null, settingsMsg: null, held: { on: false, reason: 0, site: "" },
  members: {}, order: [], tasks: {}, taskOrder: [], runs: {}, runOrder: [], rows: [], approvals: [], status: {}, queue: [], repeats: [], repeating: {}, notices: [], decisions: [],
  lastSeq: 0n, loaded: false, loadedSeq: 0,
});

export const [room, setRoom] = createStore<Room>(empty(""));

// Everything the room has sent, so that it can be shown as it was at any time.
let history: Event[] = [], outputs: OutputChunk[] = [];
const [past, setPast] = createSignal(0);
/** The time the person is looking back at, or 0 for now. */
export const looking = past;
export const oldest = () => (history[0]?.at ? timestampMs(history[0].at) : Date.now());
/** The newest event there is, whatever time is on screen. */
export const newest = () => history.at(-1)?.seq ?? 0n;
const when = (ev: Event) => (ev.at ? timestampMs(ev.at) : 0);

/** Shows the room as it was at a time, or with 0 as it is. */
export function travel(to: number) {
  const back = !past() || (to !== 0 && to < past()); // forward only adds
  batch(() => {
    const from = back || !to ? 0n : room.lastSeq;
    if (from === 0n) setRoom({ ...empty(room.id), loaded: true, loadedSeq: Number(newest()) });
    setPast(to);
    setRoom(produce((r) => { for (const ev of history) if (ev.seq > from && (!to || when(ev) <= to)) fold(r, ev); }));
    if (!to) for (const c of outputs) showOutput(c);
  });
}

// The last few rooms shown, the latest last, so that going back to one gets only
// what is new. What runs printed isn't kept, as it would lack what came meanwhile:
// orchyd sends it for those still going, and the page asks for it for the others.
const KEEP = 5;
const visited = new Map<string, Event[]>();
/** What there is of a room's past, on screen or from when it last was. */
export const held = (id: string) => (id === room.id && history.length ? history : visited.get(id) ?? []);
/** Drops what there is of a room's past, as it isn't that room's any more. */
export function forget(id: string) {
  visited.delete(id);
  if (id === room.id) resetRoom(id);
}

/** Clears the screen for a room, and keeps the past of the one that was on it. */
export function resetRoom(id: string) {
  if (id !== room.id && history.length) {
    visited.delete(room.id);
    visited.set(room.id, history);
    if (visited.size > KEEP) visited.delete(visited.keys().next().value!);
  }
  history = []; outputs = []; setPast(0); setRoom(empty(id));
}

const num = (b: bigint | undefined) => Number(b ?? 0n);
const usd = (m?: { micros: bigint }) => num(m?.micros) / 1e6;
export const nameOf = (r: Room, id: string) => (id === "orchyd" ? "orchyd" : r.members[id]?.name ?? id);

function setSettings(r: Room, s: RoomSettings) {
  r.capMicros = num(s.dailyCap?.micros);
  r.settingsMsg = s;
  r.settings = {
    dailyCap: usd(s.dailyCap), heartbeatMinutes: s.heartbeatMinutes, activeGoalLimit: s.activeGoalLimit, hopLimit: s.hopLimit,
    fixAttempts: s.fixAttempts, peerConsults: s.peerConsults, consultTokens: num(s.consultTokens), taskBudgetFactor: s.taskBudgetFactor,
    needsYouReminderMinutes: s.needsYouReminderMinutes, summaryAfterMessages: s.summaryAfterMessages, summaryAfterTokens: num(s.summaryAfterTokens),
    registries: [...s.registries], digestHour: s.digestHour, helpers: s.helpers, sites: [...s.sites], setup: [...s.setup],
  };
}

const kindName: Record<number, Kind> = {
  [MessageKind.CHAT]: "CHAT", [MessageKind.ASK]: "ASK", [MessageKind.QUEUE]: "QUEUE",
  [MessageKind.STEER]: "STEER", [MessageKind.DIGEST]: "DIGEST",
};

function row(r: Room, ev: Event, kind: Kind, text: string, extra: Partial<Row> = {}) {
  r.rows.push({ seq: num(ev.seq), at: ev.at ? timestampMs(ev.at) : Date.now(), kind, actor: ev.actorId, text, id: ev.id || undefined, task: ev.taskId || undefined, ...extra });
}

/** The row a thread hangs from: what was answered first, or the question two agents went over. */
export const rootOf = (rows: Row[], thread: string) => rows.find((x) => x.id === thread || (x.kind === "CONSULT" && x.thread === thread));
const plain = (x: Row) => [x.lead, x.lead && x.about, x.text].filter(Boolean).join(" ").replace(/^#+ |[*`]+/gm, "").replace(/\s+/g, " ").trim().slice(0, 160);

const hhmm = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

/** Takes in events all at once, so that the page is drawn once for them. */
export function applyEvents(evs: Event[]) {
  const from = newest(); // replays after a reconnect may overlap
  const fresh = evs.filter((ev) => ev.seq > from);
  if (!fresh.length) return;
  for (const ev of fresh) history.push(ev); // not all in one call, which has a limit, nor as a copy, which grows with the room
  if (!past()) setRoom(produce((r) => { for (const ev of fresh) fold(r, ev); }));
}

function fold(r: Room, ev: Event) {
  {
    r.lastSeq = ev.seq;
    const at = ev.at ? timestampMs(ev.at) : Date.now();
    const b = ev.body;
    switch (b.case) {
      case "repoMoved": r.repo = b.value.url; r.branch = b.value.baseBranch || r.branch; break;
      case "roomCreated": {
        r.name = b.value.name; r.colour = b.value.colour || r.colour;
        r.repo = b.value.repo?.url ?? ""; r.branch = b.value.repo?.baseBranch ?? "";
        r.isolation = b.value.isolation;
        if (b.value.settings) setSettings(r, b.value.settings);
        break;
      }
      case "roomSettingsChanged":
        if (b.value.settings) setSettings(r, b.value.settings);
        if (r.loaded) row(r, ev, "EVENT", "changed the room's settings.");
        break;
      case "browserHandover":
        r.held = { on: true, reason: b.value.reason, site: b.value.site };
        if (ev.actorId === "you") row(r, ev, "EVENT", "took the browser over.");
        break;
      case "browserHandback": r.held = { on: false, reason: 0, site: "" }; row(r, ev, "EVENT", "handed the browser back."); break;
      case "roomArchived": row(r, ev, "EVENT", "archived the room."); break;
      case "roomRestored": row(r, ev, "EVENT", "restored the room."); break;
      case "roomPaused": r.paused = true; row(r, ev, "EVENT", `paused the room${b.value.reason ? `: ${b.value.reason}` : ""}.`); break;
      case "roomResumed": r.paused = false; row(r, ev, "EVENT", "resumed the room."); break;
      case "memberJoined": {
        const c = b.value.config!;
        r.members[b.value.memberId] = {
          id: b.value.memberId, name: c.name, role: c.role, model: c.model, provider: c.provider, effort: c.effort,
          state: MemberState.IDLE, left: false, parent: c.parentId, budget: usd(c.budget), ctxCap: num(c.contextCapTokens), instructions: c.instructions, tools: [...c.tools], helperModel: c.helperModel, helperEffort: c.helperEffort,
        };
        if (!r.order.includes(b.value.memberId)) r.order.push(b.value.memberId);
        if (c.role !== Role.PERSON && r.loaded) row(r, ev, "EVENT", `added ${c.name} (${modelName(c.model)}).`);
        break;
      }
      case "memberUpdated": {
        const m = r.members[b.value.memberId], c = b.value.config!;
        if (m) Object.assign(m, { name: c.name, role: c.role, model: c.model, provider: c.provider, effort: c.effort, budget: usd(c.budget), ctxCap: num(c.contextCapTokens), instructions: c.instructions, tools: [...c.tools], helperModel: c.helperModel, helperEffort: c.helperEffort });
        if (m && r.loaded) row(r, ev, "EVENT", `changed ${c.name}: ${modelName(c.model)}, effort ${["", "low", "medium", "high", "xhigh", "max"][c.effort] ?? ""}.`);
        break;
      }
      case "subagentStarted": {
        const c = b.value.config!, id = b.value.subagentId;
        r.members[id] = {
          id, name: c.name, role: Role.SUBAGENT, model: c.model, provider: c.provider, effort: c.effort,
          state: MemberState.WORKING, left: false, parent: b.value.parentId, budget: 0, ctxCap: 0, instructions: "", tools: [], helperModel: "", helperEffort: Effort.UNSPECIFIED,
        };
        if (!r.order.includes(id)) r.order.splice(r.order.indexOf(b.value.parentId) + 1, 0, id); // beside its lead
        break;
      }
      case "subagentFinished": { const m = r.members[b.value.subagentId]; if (m) m.left = true; break; }
      case "runForked": {
        const run = r.runs[ev.runId];
        if (run?.kind === RunKind.CODING) row(r, ev, "EVENT", `had ${run.task} carry on${b.value.fromStep ? ` from step ${b.value.fromStep}` : ""} with ${modelName(b.value.model)}${b.value.steer ? `: ${b.value.steer}` : ""}.`);
        break;
      }
      case "memberLeft": {
        const m = r.members[b.value.memberId];
        if (m) { m.left = true; row(r, ev, "EVENT", `removed ${m.name}; their messages stay.`); }
        break;
      }
      case "memberStateChanged": { const m = r.members[b.value.memberId]; if (m) m.state = b.value.state; break; }
      case "queueItemAdded": {
        const at = b.value.position > 0 ? b.value.position - 1 : r.queue.length;
        r.queue.splice(at, 0, { id: b.value.itemId, text: b.value.text, urgent: false, repeat: b.value.repeatId });
        row(r, ev, "EVENT", b.value.repeatId ? `put a repeat on the Queue, as it is due: ${b.value.text}` : `added to the Queue: ${b.value.text}`);
        break;
      }
      case "repeatSet": {
        const x = { id: b.value.repeatId, text: b.value.text, days: [...b.value.days], minute: b.value.minute, usd: num(b.value.budget?.micros) / 1e6, off: b.value.off, openPr: b.value.openPr };
        const i = r.repeats.findIndex((y) => y.id === x.id);
        if (i < 0) r.repeats.push(x); else r.repeats[i] = x;
        const going = r.goals[r.repeating[x.id]];
        if (going && !x.openPr) going.ahead = false;
        break;
      }
      case "repeatRemoved": {
        const x = r.repeats.find((y) => y.id === b.value.repeatId), going = r.goals[r.repeating[b.value.repeatId]];
        if (going && x?.openPr) going.ahead = false;
        r.repeats = r.repeats.filter((y) => y !== x);
        break;
      }
      case "pullRequestsApproved": {
        const g = r.goals[b.value.goalId];
        if (g) { g.ahead = !b.value.off; row(r, ev, "EVENT", g.ahead ? `approved the pull request for “${g.title}” in advance, if review and its checks pass.` : `will be asked before the pull request for “${g.title}” opens.`); }
        break;
      }
      case "queueReordered": {
        const place = (id: string) => { const i = b.value.itemIds.indexOf(id); return i < 0 ? Infinity : i; };
        r.queue.sort((x, y) => { const a = place(x.id), c = place(y.id); return a === c ? 0 : a - c; });
        break;
      }
      case "queueItemEdited": { const q = r.queue.find((x) => x.id === b.value.itemId); if (q) q.text = b.value.text; break; }
      case "queueItemHeld": {
        const q = r.queue.find((x) => x.id === b.value.itemId);
        if (q) { q.after = { name: b.value.roomName, title: b.value.goalTitle }; row(r, ev, "EVENT", `had “${q.text}” wait for “${b.value.goalTitle}” in ${b.value.roomName}.`); }
        break;
      }
      case "queueItemReleased": {
        const q = r.queue.find((x) => x.id === b.value.itemId);
        if (q) { q.after = undefined; row(r, ev, "EVENT", `let “${q.text}” go ahead: ${b.value.reason}.`); }
        break;
      }
      case "queueItemCancelled": {
        const q = r.queue.find((x) => x.id === b.value.itemId);
        if (q) row(r, ev, "EVENT", `took off the Queue: ${q.text}`);
        r.queue = r.queue.filter((x) => x !== q);
        break;
      }
      case "queueItemMarkedUrgent": {
        const q = r.queue.find((x) => x.id === b.value.itemId);
        if (!q) break;
        q.urgent = true; q.after = undefined;
        r.queue = [q, ...r.queue.filter((x) => x !== q)];
        row(r, ev, "EVENT", `marked as urgent: ${q.text}`);
        break;
      }
      case "noticeAdded": r.notices.push({ id: b.value.noticeId, what: b.value.what, where: b.value.where }); break;
      case "noticePromoted": case "noticeDismissed": r.notices = r.notices.filter((n) => n.id !== b.value.noticeId); break;
      case "escalationRaised": {
        const x = b.value.brief;
        row(r, ev, "CONSULT", [x?.failed, x?.rootCause && `- Cause: ${x.rootCause}`, x?.recommendation && `- Recommends: ${x.recommendation}`].filter(Boolean).join("\n"), { to: b.value.toId });
        break;
      }
      case "goalStarted":
        r.goals[b.value.goalId] = { id: b.value.goalId, title: b.value.title, budget: usd(b.value.budget), state: GoalState.ACTIVE, start: at, end: 0, ahead: false };
        r.goal = r.goals[b.value.goalId];
        {
          const from = r.queue.find((q) => q.id === b.value.queueItemId)?.repeat;
          if (from) { r.repeating[from] = b.value.goalId; r.goal.ahead = !!r.repeats.find((x) => x.id === from)?.openPr; }
        }
        r.queue = r.queue.filter((q) => q.id !== b.value.queueItemId);
        row(r, ev, "EVENT", `started the goal “${b.value.title}”.`);
        break;
      case "goalBudgetChanged":
        if (r.goals[b.value.goalId]) r.goals[b.value.goalId].budget = usd(b.value.budget);
        row(r, ev, "EVENT", `raised the goal's budget to $${usd(b.value.budget).toFixed(2)}.`);
        break;
      case "goalStateChanged": {
        const g = r.goals[b.value.goalId];
        if (!g) break;
        g.state = b.value.state;
        g.end = [GoalState.FINISHED, GoalState.DROPPED].includes(g.state) ? at : 0;
        if (g.state === GoalState.PAUSED) row(r, ev, "EVENT", `set the goal “${g.title}” aside${b.value.reason ? `: ${b.value.reason.replace(/^set aside for /, "")}` : ""}.`);
        if (g.state === GoalState.ACTIVE && r.goal !== g) { r.goal = g; row(r, ev, "EVENT", `took the goal “${g.title}” up again.`); }
        break;
      }
      case "taskCreated": {
        const est = b.value.contract?.estimate;
        r.tasks[b.value.taskId] = {
          id: b.value.taskId, title: b.value.title, owner: b.value.ownerId, goal: b.value.goalId, state: TaskState.TODO,
          estMin: est?.minutes ?? 0, estTokens: num(est?.tokens), files: [...(b.value.contract?.files ?? [])], criteria: b.value.contract?.criteria ?? [], behindMin: 0, createdAt: at, moves: [], deps: [...b.value.dependsOn], changed: [],
        };
        r.taskOrder.push(b.value.taskId);
        break;
      }
      case "taskContractSet": {
        const t = r.tasks[b.value.taskId], c = b.value.contract;
        if (t) Object.assign(t, { estMin: c?.estimate?.minutes ?? 0, estTokens: num(c?.estimate?.tokens), files: [...(c?.files ?? [])], criteria: c?.criteria ?? [] });
        break;
      }
      case "taskFileApproved": { const t = r.tasks[b.value.taskId]; if (t) t.files.push(b.value.path); break; }
      case "taskAssigned": {
        const t = r.tasks[b.value.taskId];
        if (!t) break;
        t.owner = b.value.ownerId;
        row(r, ev, "EVENT", "", { lead: `gave ${t.id} to ${nameOf(r, t.owner)}`, about: t.title, task: t.id });
        break;
      }
      case "taskEstimateChanged": {
        const t = r.tasks[b.value.taskId], e = b.value.estimate;
        if (!t) break;
        Object.assign(t, { estMin: e?.minutes ?? 0, estTokens: num(e?.tokens), behindMin: 0 });
        row(r, ev, "EVENT", "", { lead: `gave ${t.id} ${t.estMin} minutes in all`, about: t.title, task: t.id });
        break;
      }
      case "taskStateChanged": {
        const t = r.tasks[b.value.taskId];
        if (!t) break;
        t.state = b.value.state;
        t.moves.push(at);
        const changed = b.value.files.map((f) => ({ path: f.path, added: f.added, removed: f.removed }));
        if (changed.length) t.changed = changed;
        // With a reason it is worth keeping in the room; without one, only as news.
        const verb = { [TaskState.DONE]: r.tasks[b.value.taskId]?.owner === ev.actorId ? "finished" : "passed", [TaskState.REVIEW]: "handed in", [TaskState.BLOCKED]: "stopped", [TaskState.TODO]: "sent back" }[b.value.state as number];
        if (verb && (b.value.reason || (r.loaded && b.value.state === TaskState.DONE)))
          row(r, ev, "EVENT", b.value.reason, { lead: `${verb} ${t.id}`, about: t.title, task: t.id, detail: b.value.detail || undefined, changed: changed.length ? changed : undefined });
        break;
      }
      case "taskBehind": {
        const t = r.tasks[b.value.taskId];
        const over = (b.value.actual?.minutes ?? 0) - (b.value.estimate?.minutes ?? 0);
        if (t) t.behindMin = over;
        row(r, { ...ev, actorId: t?.owner ?? ev.actorId } as Event, "BEHIND", `${b.value.taskId} is ${over} min over its ${b.value.estimate?.minutes} min estimate.`);
        break;
      }
      case "messagePosted": {
        if (r.runs[ev.runId]) r.runs[ev.runId].writing = "";
        const to = b.value.replyTo ? r.rows.find((x) => x.id === b.value.replyTo) : undefined;
        if (to) { const root = rootOf(r.rows, ev.threadId); if (root) root.answers = (root.answers ?? 0) + 1; }
        row(r, ev, kindName[b.value.kind] ?? "CHAT", b.value.text, { re: to && { actor: to.actor, text: plain(to) }, thread: ev.threadId || undefined, files: b.value.attachments.length ? b.value.attachments.map((f) => ({ id: f.id, name: f.name, type: f.type, size: num(f.size) })) : undefined });
        break;
      }
      case "statusPosted": {
        const s = b.value, eta = s.eta ? timestampMs(s.eta) : 0;
        r.status[ev.actorId] = { at, done: s.done, doing: s.doing, next: s.next, onTrack: s.onTrack, eta, why: s.behindWhy, task: ev.taskId };
        const parts = [s.done && `Done: ${s.done}`, s.doing && `Now: ${s.doing}`, s.next && `Next: ${s.next}`].filter(Boolean).join(" · ");
        row(r, ev, "STATUS", `${parts}. ${s.onTrack ? "On track" : `Behind: ${s.behindWhy}`}${eta ? `, ETA ${hhmm(eta)}` : ""}.`, { status: { ...r.status[ev.actorId] } });
        break;
      }
      case "heartbeatPosted": {
        // orchyd writes heartbeats for the agent on the task; show them as that
        // agent's, and fold an unchanged one into the row before it.
        const actor = r.tasks[ev.taskId]?.owner ?? ev.actorId;
        const last = r.rows[r.rows.length - 1];
        if (last?.kind === "HEARTBEAT" && last.actor === actor && last.text === b.value.text) {
          last.since ??= last.at; last.at = at; last.seq = Number(ev.seq); last.repeats = (last.repeats ?? 1) + 1;
        } else row(r, { ...ev, actorId: actor } as Event, "HEARTBEAT", b.value.text);
        break;
      }
      case "consultOpened":
        row(r, ev, "CONSULT", b.value.question, { to: b.value.peerId, thread: b.value.consultId, replies: [] });
        break;
      case "consultReplied": {
        const open = r.rows.find((x) => x.kind === "CONSULT" && x.thread === b.value.consultId);
        const reply: Row = { seq: num(ev.seq), at, kind: "CONSULT", actor: ev.actorId, text: b.value.diagnosis };
        if (open) open.replies!.push(reply); else r.rows.push(reply);
        break;
      }
      case "fixRecorded": row(r, ev, "FIXED", `${b.value.cause}\n- Fixed: ${b.value.fix}`); break;
      case "decisionMade":
        r.decisions.push({ seq: num(ev.seq), at, actor: ev.actorId, what: b.value.what, why: b.value.why });
        row(r, ev, "DECIDED", `${b.value.what} (${b.value.why}).`); break;
      case "approvalRequested": {
        const a = b.value;
        r.approvals.push({
          id: a.approvalId, gate: a.gate, summary: a.summary, evidence: a.evidence, options: a.options,
          recommended: a.recommendedOption, at, actor: ev.actorId, event: ev.id, task: ev.taskId, answer: ApprovalAnswer.UNSPECIFIED, answeredAt: 0,
          pr: a.pullRequest && { repo: a.pullRequest.repo, base: a.pullRequest.base, head: a.pullRequest.head, commit: a.pullRequest.commit, title: a.pullRequest.title, body: a.pullRequest.body },
        });
        if (!a.inAdvance) row(r, ev, "NEEDS YOU", a.summary);
        break;
      }
      case "approvalAnswered": {
        const a = r.approvals.find((x) => x.id === b.value.approvalId);
        // Asking why gets a reply; the decision still waits on you.
        if (a && b.value.answer !== ApprovalAnswer.ASK_WHY) { a.answer = b.value.answer; a.answeredAt = at; if (a.id.startsWith("browser:")) r.held = { on: false, reason: 0, site: "" }; }
        if (b.value.inAdvance) { row(r, ev, "EVENT", `needs no card, as you approved it in advance: ${a?.summary ?? ""}`); break; }
        if (ev.actorId === "orchyd") { row(r, ev, "EVENT", `closed a card that isn't needed any more: ${a?.summary ?? ""}`); break; }
        const pick = b.value.answer === ApprovalAnswer.APPROVE ? a?.recommended : b.value.answer === ApprovalAnswer.CHOOSE_OPTION ? b.value.chosenOption : undefined;
        const option = pick !== undefined ? a?.options[pick] : "";
        const said = { [ApprovalAnswer.APPROVE]: option ? `chose “${option}”` : "approved it", [ApprovalAnswer.HOLD]: "put it on hold", [ApprovalAnswer.ASK_WHY]: "asked why", [ApprovalAnswer.CHOOSE_OPTION]: option ? `chose “${option}”` : "answered it", [ApprovalAnswer.UNSPECIFIED]: "answered it" }[b.value.answer];
        const who = a && r.members[a.actor]?.name;
        const next = b.value.answer === ApprovalAnswer.HOLD ? "On hold: nothing happens until you say so."
          : b.value.answer === ApprovalAnswer.ASK_WHY ? `${who ?? "The crew"} answers here, and the card stays open.`
          : a?.pr || a?.gate === Gate.MERGE ? "orchy is on it, and says here how it went."
          : `${who ?? "The crew"} has your answer.`;
        row(r, ev, "EVENT", `${said}\n${next}`, { main: true, thread: a?.event || undefined, re: { actor: a?.actor ?? "orchyd", text: a?.summary ?? b.value.approvalId } });
        break;
      }
      case "runCostRecorded": {
        const x = r.runs[ev.runId];
        if (x) { x.cost = usd(b.value.cost); x.tokensIn = num(b.value.tokens?.input) + num(b.value.tokens?.cacheWrite); x.tokensOut = num(b.value.tokens?.output); }
        break;
      }
      case "pullRequestChanged": {
        const t = r.tasks[ev.taskId];
        const state = ({
          [PullRequestState.RETRYING]: "open", [PullRequestState.PASSED]: "open", [PullRequestState.FAILED]: "failing",
          [PullRequestState.MERGED]: "merged", [PullRequestState.CLOSED]: "closed",
        } as const)[b.value.state as number];
        if (t && state) t.pr = { url: b.value.url, state };
        row(r, ev, "EVENT", b.value.text, b.value.url.startsWith("https://") ? { link: b.value.url } : {});
        break;
      }
      case "pullRequestCommented":
        row(r, ev, "EVENT", `passed on what ${b.value.author} wrote on the pull request for ${ev.taskId}: ${b.value.text}`, b.value.url.startsWith("https://") ? { link: b.value.url } : {});
        break;
      case "gateExecuted":
        if (r.tasks[ev.taskId] && b.value.gate !== Gate.PURCHASE && b.value.gate !== Gate.OUTWARD_FACING && !b.value.failed && b.value.url.startsWith("https://")) r.tasks[ev.taskId].pr = { url: b.value.url, state: b.value.gate === Gate.MERGE ? "merged" : "open" };
        row(r, ev, "EVENT", b.value.result, { main: true, thread: r.approvals.find((x) => x.id === b.value.approvalId)?.event || undefined, link: b.value.url.startsWith("https://") ? b.value.url : undefined }); break;
      case "capNear": row(r, ev, "EVENT", b.value.text); break;
      case "dailyCapLifted": // the gate says it in words
        if (b.value.scope === "room") r.lifted = { day: new Date(at).setHours(0, 0, 0, 0), micros: num(b.value.limit?.micros) };
        break;
      case "runStarted": {
        r.runs[ev.runId] = {
          id: ev.runId, member: b.value.memberId || ev.actorId, task: ev.taskId, goal: r.tasks[ev.taskId]?.goal || b.value.goalId || activeGoal(r), kind: b.value.kind, model: b.value.model, effort: b.value.effort,
          start: at, end: 0, result: RunResult.UNSPECIFIED, steps: [], tokensIn: 0, tokensOut: 0, cacheRead: 0, cost: 0, plan: b.value.onPlan, latency: 0, forkedFrom: b.value.forkedFromRunId,
          summary: "", check: "", added: 0, removed: 0, out: [], lastOut: 0n, steered: [], partial: false, writing: "", doing: "", most: 0, context: 0, limit: num(b.value.contextLimit),
        };
        r.runOrder.push(ev.runId);
        break;
      }
      case "runStep": {
        const run = r.runs[ev.runId];
        if (run) { run.writing = run.doing = ""; run.most = 0; }
        if (run && (b.value.contextTokens || b.value.tool === "Sum up")) run.context = num(b.value.contextTokens);
        if (run) run.steps.push({
          index: b.value.index, tool: b.value.tool, summary: b.value.summary,
          at: b.value.started ? timestampMs(b.value.started) : at, ms: num(b.value.durationMs), failed: b.value.failed,
        });
        break;
      }
      case "runSteered": { const run = r.runs[ev.runId]; if (run) run.steered.push(b.value.text); row(r, ev, "STEER", b.value.text); break; }
      case "runInterrupted": {
        const run = r.runs[ev.runId];
        if (run) { run.end = at; run.result = RunResult.INTERRUPTED; }
        row(r, ev, "EVENT", `stopped ${run?.task || ev.runId}${b.value.reason ? `: ${b.value.reason}` : ""}.`);
        break;
      }
      case "runFinished": {
        const run = r.runs[ev.runId], f = b.value;
        if (!run) break;
        run.goal ||= activeGoal(r); // the run that started it
        Object.assign(run, {
          end: at, result: f.result, tokensIn: num(f.tokens?.input) + num(f.tokens?.cacheWrite), tokensOut: num(f.tokens?.output), cacheRead: num(f.tokens?.cacheRead),
          latency: num(f.latencyMs), cost: usd(f.cost), summary: f.summary, check: f.check, added: f.linesAdded, removed: f.linesRemoved, context: num(f.contextTokens) || run.context,
        });
        break;
      }
    }
  }
}

// What a run without a task of its own, such as a review, is spent on.
const activeGoal = (r: Room) => (r.goal?.state === GoalState.ACTIVE ? r.goal.id : "");

export function applyOutput(c: OutputChunk) {
  outputs.push(c);
  if (outputs.length > 4000) outputs.splice(0, 1000);
  if (!past()) showOutput(c);
}

function showOutput(c: OutputChunk) {
  setRoom(produce((r) => {
    const run = r.runs[c.runId];
    if (!run || c.seq <= run.lastOut) return; // the tail sent on subscribe can overlap live output
    run.lastOut = c.seq;
    const said = new TextDecoder().decode(c.data);
    if (c.stream === OutputStream.NARRATION && !run.end) run.writing += said;
    // A check says how long it may take, and what follows is its output until its result.
    const [, check, most] = /^\$ ([^]*)\n\(for at most (\d+) min\)\n$/.exec(said) ?? [];
    if (check) { run.doing = check.trim(); run.most = Number(most) * 60_000; }
    else if (!run.most || c.stream !== OutputStream.STDOUT || said.startsWith("run_check: ")) {
      run.most = 0;
      run.doing = c.stream === OutputStream.STDOUT && said.startsWith("$ ") ? said.slice(2).trim() : "";
    }
    const lines = said.replace(/\n$/, "").split("\n"), last = run.out[run.out.length - 1];
    // An agent's words come a few at a time, and go on where the last ones stopped.
    if (run.partial && last?.stream === c.stream) last.text += lines.shift();
    run.partial = !said.endsWith("\n");
    for (const text of lines) run.out.push({ seq: c.seq, stream: c.stream, text });
    if (run.out.length > 400) run.out.splice(0, run.out.length - 400);
  }));
}

export const markLoaded = () => setRoom({ loaded: true, loadedSeq: Number(newest()) });
