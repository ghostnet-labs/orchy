// One WebSocket to orchyd: subscribe to the room on screen from the last seen
// seq, fold what arrives into the store, reconnect from where it left off,
// switch rooms, and send commands.
import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { batch, createMemo, createSignal } from "solid-js";
import {
  ClientFrameSchema, OutputChunkSchema, ServerFrameSchema, type CommandResult, type CommandSchema, type OutputChunk,
} from "../gen/orchy/v1/client_pb";
import type { Event } from "../gen/orchy/v1/events_pb";
import type { Isolation } from "../gen/orchy/v1/common_pb";
import { setPicked } from "./derive";
import { lookForNew } from "./fresh";
import { stay } from "./lock";
import { step } from "./steps";
import { applyEvents, applyOutput, forget, held, markLoaded, resetRoom, room } from "./state";

type Frame = MessageInitShape<typeof ClientFrameSchema>["frame"];
export type Action = MessageInitShape<typeof CommandSchema>["action"];

/** What the room tabs show about each room (from /api/rooms). */
export type RoomSummary = { id: string; name: string; colour: string; needs: number; paused: boolean; behind: boolean; working: number; goal: string; archived: boolean;
  open: boolean; priority: number; busy: number; done: number; total: number; cap: number; spent: number; hour: number; active: string;
  crew: { name: string; role: number; state: number }[];
  waiting: { id: string; by: string; summary: string; options: string[] | null; recommended: number; pr: boolean; at: string }[] };

/** What a task of the room on screen has changed, as a diff. */
export const diff = (task: string): Promise<string> => fetch(`/api/diff?room=${encodeURIComponent(room.id)}&task=${encodeURIComponent(task)}`).then((r) => (r.ok ? r.text() : "")).catch(() => "");

/** A task's pull request as it stands on GitHub now. */
export type Check = { name: string; workflow: string; state: "failed" | "stopped" | "running" | "queued" | "passed" | "skipped"; required: boolean; started: string | null; ended: string | null; url: string; job: number };
export type PullSaid = { author: string; avatar: string; bot: boolean; verdict: string; text: string; path: string; line: number; resolved: boolean; at: string; url: string };
export type Pull = { url: string; number: number; title: string; state: "OPEN" | "MERGED" | "CLOSED"; draft: boolean; author: string; avatar: string; body: string; head: string; base: string; commit: string; created: string; merged: string | null; mergedBy: string;
  commits: number; files: number; added: number; removed: number; conflict: boolean; behind: boolean; blocked: boolean; auto: boolean; review: string; checks: Check[]; said: PullSaid[]; moreSaid: boolean; moreChecks: boolean };
const pullAt = (task: string, more = "") => fetch(`/api/pull?room=${encodeURIComponent(room.id)}&task=${encodeURIComponent(task)}${more}`).then(async (r) => { if (!r.ok) throw new Error((await r.text()).trim()); return r; });
export const pull = (task: string): Promise<Pull> => pullAt(task).then((r) => r.json());
/** Why a check on it failed. */
export const pullLog = (task: string, job: number) => pullAt(task, `&job=${job}`).then((r) => r.text());

/** What a run printed, for one that ended before the page was open. */
export const output = async (run: string): Promise<OutputChunk[]> => {
  const got: { seq: number; stream: number; data: string }[] = await fetch(`/api/output?room=${encodeURIComponent(room.id)}&run=${encodeURIComponent(run)}`).then((r) => (r.ok ? r.json() : [])).catch(() => []);
  return got.map((c) => create(OutputChunkSchema, { roomId, runId: run, seq: BigInt(c.seq), stream: c.stream, data: Uint8Array.from(atob(c.data), (x) => x.charCodeAt(0)) }));
};

export const [online, setOnline] = createSignal(false);
const [every, setEvery] = createSignal<RoomSummary[]>([]);
/** The rooms in use, the ones you put in order first, and the ones put away. */
export const rooms = createMemo(() => every().filter((r) => !r.archived).sort((a, b) => (a.priority || Infinity) - (b.priority || Infinity) || a.name.localeCompare(b.name)));
let placing: string[] | null = null; // the order asked for, until orchyd has all of it
let placed = Promise.resolve(); // one order is sent after another
const inOrder = (list: RoomSummary[], ids: string[] | null) => (ids ? list.map((r) => (ids.includes(r.id) ? { ...r, priority: ids.indexOf(r.id) + 1 } : r)) : list);
/** Puts a room at a place in the order, which shows at once and stays while orchyd is told. */
export async function place(id: string, to: number) {
  const was = rooms(), ids = was.map((r) => r.id);
  ids.splice(to, 0, ...ids.splice(ids.indexOf(id), 1));
  placing = ids;
  setEvery(inOrder(every(), ids));
  await (placed = placed.then(async () => {
    for (const [i, x] of ids.entries()) if (was.find((r) => r.id === x)!.priority !== i + 1) await command({ case: "setRoomPriority", value: { priority: i + 1 } }, x);
  }));
  if (placing === ids) placing = null;
  await refreshRooms();
}
export const archived = createMemo(() => every().filter((r) => r.archived));
let ws: WebSocket | undefined;
let roomId = "";
let nextId = 1;
let quiet: number | undefined;
const pending = new Map<string, (r: CommandResult) => void>();

let asked = 0, shown = 0;
/** Gets the room list anew. command() doesn't wait for this: who needs the list as a command left it does. */
export async function refreshRooms() {
  const n = ++asked, order = placing;
  const list: RoomSummary[] = await fetch("/api/rooms").then((r) => r.json()).catch(() => every());
  if (n < shown) return rooms(); // a later one was faster
  shown = n;
  setEvery(inOrder(list, placing ?? order)); // it may have been read halfway through an order
  // The room on screen may have just been archived, here or elsewhere.
  if (roomId && rooms().length && !rooms().some((r) => r.id === roomId)) switchRoom(rooms()[0].id);
  return rooms();
}

export async function connect() {
  const list = await refreshRooms();
  setInterval(refreshRooms, 3000);
  const wanted = new URLSearchParams(location.search).get("room");
  roomId = list.find((r) => r.id === wanted)?.id ?? list[0]?.id ?? "";
  resetRoom(roomId);
  open();
}

/** Shows another room: drops this one's subscription and gets what is new in that one. */
export function switchRoom(id: string) {
  if (id === roomId) return;
  const was = roomId;
  step(() => { if (rooms().some((r) => r.id === was)) switchRoom(was); });
  if (roomId) send({ case: "unsubscribe", value: { roomId } });
  roomId = id;
  const url = new URL(location.href);
  url.searchParams.set("room", id);
  history.replaceState(history.state, "", url);
  subscribe();
  // The room on screen stays until this one can be drawn whole. If that takes
  // long enough to notice, it is cleared, so that it can't be taken for this one.
  clearTimeout(slow);
  slow = window.setTimeout(() => { if (room.id !== roomId) show(); }, 200);
}

let slow: number | undefined;
let arriving: Event[] | null = null; // a room's past, until all of it is here
let before: Event[] = []; // the part of it that was here already
let unanswered = ""; // the subscription just asked for, until orchyd says that it starts
const show = () => { setPicked(""); resetRoom(roomId); };

function subscribe() {
  if (!roomId) return;
  clearTimeout(quiet);
  arriving = [];
  before = held(roomId);
  unanswered = String(nextId++);
  // The newest event here is asked for again, to tell whether it is still the
  // same room: one made again under its id, or an older copy, has another or none.
  send({ case: "subscribe", value: { roomId, afterSeq: (before.at(-1)?.seq ?? 1n) - 1n, includeLiveOutput: true } }, unanswered);
}

function arrived() {
  clearTimeout(quiet);
  const evs = arriving ?? [], last = before.at(-1);
  arriving = null;
  if (last && evs[0]?.id !== last.id) { forget(roomId); subscribe(); return; }
  batch(() => {
    if (room.id !== roomId) show();
    applyEvents(before);
    applyEvents(evs);
    if (!room.loaded) markLoaded();
  });
}

let dropped = false; // orchyd may have been updated meanwhile

let retry: number | undefined, tries = 0;
/** Tries again now, not when it would have. */
export function reconnect() { tries = 0; if (ws?.readyState === WebSocket.CLOSED) { clearTimeout(retry); open(); } refreshRooms(); }

function open() {
  ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`);
  ws.binaryType = "arraybuffer";
  ws.onopen = () => {
    setOnline(true);
    if (dropped) lookForNew();
    tries = 0;
    subscribe();
  };
  ws.onmessage = (m) => {
    const f = fromBinary(ServerFrameSchema, new Uint8Array(m.data as ArrayBuffer));
    // Until then, what comes of a room is left from an earlier subscription, maybe to this same room.
    if (unanswered && (["event", "caughtUp", "output"].includes(f.frame.case!) || (f.frame.case === "error" && f.frame.value.code === "behind"))) return;
    switch (f.frame.case) {
      case "event":
        if (f.frame.value.roomId !== roomId) return; // still in flight from the room just left
        if (!arriving) { applyEvents([f.frame.value]); break; }
        arriving.push(f.frame.value);
        // An orchyd from before it said so has sent it all once it stops for a moment.
        clearTimeout(quiet);
        quiet = window.setTimeout(arrived, 250);
        break;
      case "caughtUp": if (f.frame.value.roomId === roomId && arriving) arrived(); break;
      case "output": if (f.frame.value.roomId === roomId) applyOutput(f.frame.value); break;
      case "result":
        if (f.frame.value.requestId === unanswered) { unanswered = ""; break; }
        pending.get(f.frame.value.requestId)?.(f.frame.value); pending.delete(f.frame.value.requestId);
        break;
      case "error":
        if (f.frame.value.code === "behind") ws?.close(); // resubscribe from lastSeq
        else if (f.frame.value.message.startsWith("no room")) { // gone, or a stale link
          const first = rooms().find((r) => r.id !== roomId);
          if (first) switchRoom(first.id);
        } else console.warn("orchyd:", f.frame.value.message);
    }
  };
  ws.onclose = () => {
    dropped = true;
    placing = null; placed = Promise.resolve(); // what was under way gets no answer now
    setOnline(false);
    stay(); // a phone that has locked is let in nowhere
    retry = window.setTimeout(open, Math.min(500 * 2 ** tries++, 8000));
  };
}

function send(frame: Frame, requestId = "") {
  if (ws?.readyState !== WebSocket.OPEN) return false;
  ws.send(toBinary(ClientFrameSchema, create(ClientFrameSchema, { requestId, frame })));
  return true;
}

/** Sends one of the person's commands, to the room on screen unless told another. */
export function command(action: Action, to = room.id): Promise<CommandResult> {
  const requestId = String(nextId++);
  return new Promise((resolve) => {
    pending.set(requestId, (r) => { refreshRooms(); resolve(r); });
    const sent = send({ case: "command", value: { roomId: to, action } }, requestId);
    if (!sent) { pending.delete(requestId); resolve({ ok: false, message: "orchyd is offline" } as CommandResult); }
  });
}

/** Makes a room, with the usual crew or another room's, and shows it. Returns what went wrong, or "". */
export function createRoom(name: string, url: string, baseBranch: string, isolation: Isolation, templateId: string, sites: string[], crew: StartsAs[]): Promise<string> {
  const requestId = String(nextId++);
  return new Promise((resolve) => {
    pending.set(requestId, async (r) => {
      if (r.ok) { await refreshRooms(); switchRoom(r.message); }
      resolve(r.ok ? "" : r.message);
    });
    const sent = send({ case: "command", value: { action: { case: "createRoom", value: { name, repo: { url, baseBranch }, isolation, templateId, sites, crew: crew.map((m) => ({ memberId: m.id, model: m.model, effort: m.effort })) } } } }, requestId);
    if (!sent) { pending.delete(requestId); resolve("orchyd is offline"); }
  });
}

/** Who a new room would start with, and what they run on. */
export type StartsAs = { id: string; name: string; role: number; model: string; effort: number };
export const startsWith = (x: { like: string; repo: boolean; sites: boolean }): Promise<StartsAs[]> =>
  fetch(`/api/startcrew?like=${encodeURIComponent(x.like)}${x.repo ? "&repo" : ""}${x.sites ? "&sites" : ""}`).then((r) => (r.ok ? r.json() : []), () => []);

/** The git repositories on the Mac with the rooms, to make a room on. */
export type RepoHere = { name: string; path: string; branch: string; branches: string[]; last: number };
export const repos = (): Promise<RepoHere[]> => fetch("/api/repos").then((r) => (r.ok ? r.json() : []), () => []);

/** The models to choose from, with their prices, from orchyd. */
export type ModelChoice = { id: string; name: string; provider: string; note: string; in: number; out: number };
export const models = (): Promise<ModelChoice[]> => fetch("/api/models").then((r) => r.json());

/** What each provider's key has cost this month, in dollars. */
export type KeyUsage = { provider: string; installed: boolean; spent: number; admin: boolean; report: { at: string; total: number; live: number; keys: { name: string; spent: number }[] } | null; problem: string; elsewhere: number; checked: string | null; limit: number; day: number; resets: string };
export const usage = (): Promise<KeyUsage[]> => fetch("/api/usage").then((r) => r.json());

/** What a run's last model call was shown, in order. */
export type Part = { kind: "system" | "tools" | "brief" | "said" | "result"; name: string; text: string };
export const context = (run: string): Promise<Part[]> => fetch(`/api/context?room=${encodeURIComponent(room.id)}&run=${encodeURIComponent(run)}`).then((r) => r.json()).catch(() => []);

/** What every room together may spend in a day (0 for no cap), and has today. */
export const cap = (): Promise<{ limit: number; today: number; spent: number; rooms: Record<string, number> }> => fetch("/api/cap").then((r) => r.json());

/** The person's Claude plan: whether crews use it, what of it they may, and how much is gone. */
export type Plan = { on: boolean; share: number; thenApi: boolean; problem: string; used: Record<string, { used: number; resets: string }> };
export const plan = (): Promise<Plan> => fetch("/api/plan").then((r) => r.json());

/** Which release orchy is, and what becomes of the next one. */
export type Release = { running: string; state: "checkout" | "newest" | "waiting" | "trying" | "back"; tag: string; why: string };
export const release = (): Promise<Release> => fetch("/api/release").then((r) => r.json());

/** Whether orchy is in this Mac's menu bar. */
export const menuBar = (): Promise<boolean> => fetch("/api/menubar").then((r) => r.json());

/** Which providers have orchy's key in the Keychain (never the keys). */
export const keys = (): Promise<Record<string, boolean>> => fetch("/api/keys").then((r) => r.json());
