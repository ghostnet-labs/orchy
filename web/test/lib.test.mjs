// The page's own modules, run in Node without a browser or an orchyd: what a
// slow answer or a very long history does to them.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

// What Vite does for them: finds a file without its ending, takes the packages'
// builds for a browser, and turns enums and JSON into plain JavaScript.
const ours = (url) => url?.startsWith("file:") && url.includes("/web/src/");
registerHooks({
  resolve: (name, context, next) => next(ours(context.parentURL) && /^\..*\/[\w-]+$/.test(name) ? `${name}.ts` : name, { ...context, conditions: ["browser", ...context.conditions] }),
  load(url, context, next) {
    if (url.endsWith("/design/themes.json")) return { format: "module", shortCircuit: true, source: `export default ${readFileSync(fileURLToPath(url), "utf8")}` };
    if (!ours(url) || !url.endsWith(".ts")) return next(url, context);
    const source = readFileSync(fileURLToPath(url), "utf8").replace(/^export enum (\w+) \{([^}]*)\}/gm, (_, name, body) => `export const ${name} = {${body.replace(/^(\s*\w+) = /gm, "$1: ")}} as const;`);
    return { format: "module-typescript", shortCircuit: true, source };
  },
});

// As much of a browser as they touch. /api/rooms and commands wait to be answered.
const asked = [], sent = [], subscribed = [];
let socket;
const every = globalThis.setInterval;
Object.assign(globalThis, {
  window: globalThis,
  location: { search: "", protocol: "http:", host: "orchy.test", href: "http://orchy.test/" },
  history: { state: null, replaceState() {}, pushState() {} },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  addEventListener() {},
  setInterval: (...a) => every(...a).unref(),
  fetch: () => new Promise((r) => asked.push((list) => r({ ok: true, json: async () => list }))),
  WebSocket: class {
    static OPEN = 1;
    readyState = 1;
    constructor() { socket = this; }
    send(bytes) { const f = fromBinary(ClientFrameSchema, bytes); if (f.frame.case === "subscribe") subscribed.push([f.frame.value.roomId, Number(f.frame.value.afterSeq), f.requestId]); if (f.frame.case === "command") sent.push({ id: f.requestId, room: f.frame.value.roomId, ...f.frame.value.action }); }
    close() {}
  },
});
const { create, fromBinary, toBinary } = await import("@bufbuild/protobuf");
const { ClientFrameSchema, ServerFrameSchema } = await import("../src/gen/orchy/v1/client_pb.ts");
const conn = await import("../src/lib/conn.ts");
const state = await import("../src/lib/state.ts");

const settle = () => new Promise((r) => setTimeout(r, 5));
const answer = (requestId, message = "") => socket.onmessage({ data: toBinary(ServerFrameSchema, create(ServerFrameSchema, { frame: { case: "result", value: { requestId, ok: true, message } } })).slice().buffer });
/** Answers everything that waits for the room list with this order. */
const list = async (...ids) => { for (const reply of asked.splice(0)) reply(ids.map((id, i) => ({ id, name: id, priority: i + 1, archived: false }))); await settle(); };
const order = () => conn.rooms().map((r) => r.id).join("");

test("a command is answered at once, and the room list follows", async () => {
  const ready = conn.connect();
  await list("a", "b", "c");
  await ready;
  socket.onopen();
  let got;
  conn.command({ case: "resumeRoom", value: {} }).then((r) => (got = r));
  answer(sent.pop().id);
  await settle();
  assert.equal(got?.ok, true, "it waited for the room list");
  assert.equal(asked.length, 1, "the room list wasn't asked for");
  await list("c", "b", "a");
  assert.equal(order(), "cba");
  await list("a", "b", "c");
});

test("an older room list doesn't replace a newer one", async () => {
  conn.refreshRooms(); conn.refreshRooms();
  const older = asked.shift();
  await list("b", "a", "c");
  asked.push(older);
  await list("a", "b", "c");
  assert.equal(order(), "bac");
});

test("a new room is in the list before it is shown", async () => {
  let failed;
  conn.createRoom("d", "", "", 1, "", [], []).then((r) => (failed = r));
  answer(sent.pop().id, "d");
  await settle();
  assert.equal(failed, undefined, "it didn't wait for the room list");
  await list("a", "b", "c", "d");
  assert.deepEqual([failed, order()], ["", "abcd"]);
});

test("an order holds while orchyd is told of it, and gives way to orchyd's after", async () => {
  const seen = [], look = async (...ids) => { await list(...ids); seen.push(order()); };
  conn.refreshRooms(); // read before the move, and here only during it
  const moved = conn.place("a", 3);
  let over = false; moved.then(() => (over = true));
  await look("a", "b", "c", "d");
  for (let i = 0; i < 4; i++) {
    await settle();
    assert.equal(sent.length, 1);
    answer(sent.pop().id);
    await settle();
    conn.refreshRooms(); // the one every three seconds
    if (i < 3) await look("a", "b", "c", "d");
  }
  assert.equal(over, false, "it is over before the last list is here");
  await look("b", "c", "d", "a");
  assert.deepEqual(new Set(seen), new Set(["bcda"]));
  assert.equal(over, true);
  conn.refreshRooms();
  await list("d", "c", "b", "a"); // put in order somewhere else
  assert.equal(order(), "dcba");
});

test("a second move waits for the first, and both hold", async () => {
  conn.refreshRooms(); await list("a", "b", "c");
  const told = { a: 1, b: 2, c: 3 };
  conn.place("a", 1); conn.place("a", 2);
  for (let i = 0; i < 12; i++) {
    await settle();
    for (const c of sent.splice(0)) { told[c.room] = c.value.priority; answer(c.id); }
    await list("a", "b", "c");
    if (i < 3) assert.equal(order(), "bca");
  }
  assert.deepEqual(told, { b: 1, c: 2, a: 3 });
});

test("an order cut off by a lost connection isn't held for good", async () => {
  conn.refreshRooms(); await list("a", "b", "c");
  conn.place("a", 2);
  await settle();
  sent.length = 0;
  const late = globalThis.setTimeout;
  globalThis.setTimeout = () => 0; // it stays offline
  socket.onclose();
  globalThis.setTimeout = late;
  conn.refreshRooms(); await list("a", "b", "c");
  assert.equal(order(), "abc");
});

const events = (from, n) => Array.from({ length: n }, (_, i) => ({ seq: BigInt(from + i), at: { seconds: BigInt(from + i), nanos: 0 }, actorId: "", taskId: "", runId: "", body: { case: "roomPaused", value: { reason: "" } } }));

test("a history of 100,000 events is taken in at once, and what comes again is left out", () => {
  state.resetRoom("long");
  state.applyEvents(events(1, 100_000));
  assert.deepEqual([state.newest(), state.room.rows.length], [100_000n, 100_000]);
  state.applyEvents(events(99_999, 3)); // two of them again, after a reconnect
  assert.deepEqual([state.newest(), state.room.rows.length], [100_001n, 100_001]);
  assert.equal(state.oldest(), 1000);
  state.travel(5000);
  assert.equal(state.room.rows.length, 5, "the past is all there");
  state.resetRoom("");
});

test("one more event doesn't copy the history", () => {
  state.resetRoom("long");
  state.applyEvents(events(1, 1000));
  const { concat } = Array.prototype;
  let copied = 0;
  Array.prototype.concat = function (...a) { copied += this.length; return concat.apply(this, a); };
  try { state.applyEvents(events(1001, 1)); } finally { Array.prototype.concat = concat; }
  assert.deepEqual([state.newest(), copied], [1001n, 0]);
  state.resetRoom("");
});

// What orchyd has of each room, and answers a subscription with.
const record = {};
const frame = (name, value) => socket.onmessage({ data: toBinary(ServerFrameSchema, create(ServerFrameSchema, { frame: { case: name, value } })).slice().buffer });
/** Adds events to a room's record, which is made anew if it has none. */
const add = (roomId, ...bodies) => { for (const [name, value, runId = ""] of bodies) { const all = (record[roomId] ??= []); all.push({ seq: BigInt(all.length + 1), id: `${roomId}-${made++}`, roomId, at: { seconds: BigInt(all.length + 1), nanos: 0 }, actorId: "kai", runId, body: { case: name, value } }); } };
let made = 0;
const said = (text) => ["messagePosted", { text }];
/** What orchyd sends for the page's last subscription, frame by frame. */
const frames = () => {
  const [roomId, after, id] = subscribed.at(-1);
  return [() => answer(id), ...(record[roomId] ?? []).slice(after).map((ev) => () => frame("event", ev)), () => frame("caughtUp", { roomId })];
};
/** Answers the page's last subscription, and says what it asked for and how much it got. */
const replay = () => {
  const [roomId, after] = subscribed.at(-1), evs = (record[roomId] ?? []).slice(after);
  for (const f of frames()) f();
  return [roomId, after, evs.length];
};
const visit = (id) => { conn.switchRoom(id); return replay(); };
const texts = () => state.room.rows.map((r) => r.text).join();

test("the chat says what you answered, and to whom", () => {
  add("h", ["approvalRequested", { approvalId: "x", summary: "Open it?", options: ["Open it", "Wait"] }], ["approvalAnswered", { approvalId: "x", answer: 4, chosenOption: 1 }], said("Which one?"));
  const to = record.h.at(-1).id;
  add("h", ["messagePosted", { text: "The second", replyTo: to }]);
  record.h.at(-1).threadId = to;
  visit("h");
  const [card, answer, asked, reply] = state.room.rows;
  assert.match(answer.text, /^chose “Wait”\n.*has your answer/);
  assert.deepEqual([answer.re.text, answer.main, answer.thread], ["Open it?", true, card.id]);
  assert.deepEqual([reply.re.text, asked.answers], ["Which one?", 1]);
});

test("going back to a room gets only what is new", async () => {
  conn.refreshRooms(); await list("a", "b", "c", "d", "e", "f", "g", "h");
  add("e", said("one"), said("two"), said("three"));
  add("f", said("other"));
  assert.deepEqual(visit("e"), ["e", 0, 3]);
  visit("f");
  assert.equal(texts(), "other");
  add("e", said("four"));
  // The newest one it has comes again, to show that it is still the same room.
  assert.deepEqual(visit("e"), ["e", 2, 2]);
  assert.equal(texts(), "one,two,three,four");
  assert.deepEqual([state.newest(), state.room.loaded, state.room.loadedSeq], [4n, true, 4]);
  frame("event", (add("e", said("five")), record.e.at(-1)));
  assert.equal(texts(), "one,two,three,four,five");
  state.travel(2000);
  assert.equal(texts(), "one,two", "the past from before is there to look back at");
  visit("f");
  assert.equal(state.looking(), 0);
  visit("e");
  assert.deepEqual([state.looking(), texts()], [0, "one,two,three,four,five"]);
});

test("a room that takes long to answer still has its past", async () => {
  visit("f");
  conn.switchRoom("e");
  await new Promise((r) => setTimeout(r, 250));
  assert.deepEqual([state.room.id, texts()], ["e", ""], "the other room was left on screen");
  replay();
  assert.equal(texts(), "one,two,three,four,five");
});

/** Goes to a room, to another and back while the first answer is on its way: some of it comes in each time. */
const hurry = (id, here, away) => {
  conn.switchRoom(id);
  const first = frames();
  for (const f of first.splice(0, here)) f();
  conn.switchRoom("f");
  for (const f of first.splice(0, away)) f();
  conn.switchRoom(id);
  for (const f of first) f();
};
const upTo = (n) => Array.from({ length: n }, (_, i) => i + 1).join();

test("a room left and come back to while it loads is whole, with none of it here before", () => {
  visit("f");
  add("g", ...Array.from({ length: 10 }, (_, i) => said(`${i + 1}`)));
  hurry("g", 4, 3); // orchyd's answer and 1-3, then 4-6, and 7-10 once back
  assert.equal(texts(), "other", "the rest of the first answer was taken for the room");
  replay();
  assert.deepEqual([texts(), state.room.loadedSeq], [upTo(10), 10]);
  visit("f");
  assert.deepEqual(visit("g"), ["g", 9, 1]);
  assert.equal(texts(), upTo(10));
});

test("a room left and come back to while it loads is whole, with some of it here before", () => {
  visit("f");
  add("g", ...Array.from({ length: 6 }, (_, i) => said(`${i + 11}`)));
  hurry("g", 3, 2);
  assert.deepEqual(replay(), ["g", 9, 7], "what it had was dropped");
  assert.equal(texts(), upTo(16));
  visit("f");
  assert.deepEqual(visit("g"), ["g", 15, 1]);
  assert.equal(texts(), upTo(16));
});

test("only the end of an earlier answer doesn't drop what is here, and its output is left out", () => {
  visit("f");
  conn.switchRoom("g");
  const rest = frames();
  conn.switchRoom("f"); conn.switchRoom("g");
  rest.at(-1)();
  frame("output", { roomId: "g", runId: "r", seq: 1n, stream: 1, data: new Uint8Array() });
  frame("error", { code: "behind" }); // the earlier one's
  assert.deepEqual(replay(), ["g", 15, 1]);
  assert.equal(texts(), upTo(16));
});

test("a room made again under its id shows nothing of the old one", () => {
  for (const [what, again] of [["shorter", ["new"]], ["longer", Array.from({ length: 12 }, (_, i) => `new ${i}`)]]) {
    visit("f");
    delete record.e;
    add("e", ...again.map(said));
    visit("e");
    assert.equal(texts(), "other", `${what}: something old is shown`); // the room it came from, until this one is here
    assert.deepEqual(replay(), ["e", 0, again.length], what);
    assert.equal(texts(), again.join(), what);
  }
});

test("an orchyd put back to an older copy is believed, also for the room on screen", () => {
  const late = globalThis.setTimeout;
  globalThis.setTimeout = (f, ms, ...a) => (ms === 500 ? (f(), 0) : late(f, ms, ...a)); // it reconnects at once
  try { socket.onclose(); } finally { globalThis.setTimeout = late; }
  record.e.splice(5);
  socket.onopen();
  replay();
  assert.deepEqual(replay(), ["e", 0, 5]);
  assert.equal(texts(), "new 0,new 1,new 2,new 3,new 4");
});

test("only the last few rooms are kept", () => {
  for (const id of ["a", "b", "c", "d", "g", "h"]) { add(id, said(id), said(id)); visit(id); }
  assert.deepEqual(visit("b"), ["b", 1, 1]);
  assert.deepEqual(visit("e"), ["e", 0, 5]);
});

test("a run still going shows what it printed meanwhile, and a task its files once", () => {
  add("e", ["taskCreated", { taskId: "T-1", contract: { files: ["a.go"] } }], ["taskFileApproved", { taskId: "T-1", path: "b.go" }], ["runStarted", { memberId: "kai" }, "r1"]);
  const printed = (seq, text) => frame("output", { roomId: "e", runId: "r1", seq: BigInt(seq), stream: 1, data: new TextEncoder().encode(text) });
  visit("f"); visit("e");
  printed(1, "before\n");
  for (let i = 0; i < 2; i++) {
    visit("f"); visit("e");
    printed(1, "before\n"); printed(2, "meanwhile\n"); // the tail orchyd sends
    assert.deepEqual(state.room.runs.r1.out.map((l) => l.text), ["before", "meanwhile"]);
    assert.deepEqual([...state.room.tasks["T-1"].files], ["a.go", "b.go"]);
  }
});

test("a check keeps its command and limit while its output comes", () => {
  add("e", ["runStarted", { memberId: "rowan" }, "r2"]);
  visit("e");
  let seq = 0n;
  const printed = (text) => {
    frame("output", { roomId: "e", runId: "r2", seq: ++seq, stream: 1, data: new TextEncoder().encode(text) });
    return [state.room.runs.r2.doing, state.room.runs.r2.most / 60_000];
  };
  for (const command of ["make test", "make\nlint"]) { // the page may get both after their steps
    assert.deepEqual(printed(`$ ${command}\n(for at most 15 min)\n`), [command, 15]);
    assert.deepEqual(printed("$ go test\nok\n"), [command, 15]);
    assert.deepEqual(printed("run_check: exit code 0\n"), ["", 0]);
  }
  assert.deepEqual(printed("$ ls\n"), ["ls", 0]);
  assert.deepEqual(printed("a.txt\n"), ["", 0]);
});
