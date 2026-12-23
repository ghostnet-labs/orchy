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
const asked = [], sent = [];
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
    send(bytes) { const f = fromBinary(ClientFrameSchema, bytes); if (f.frame.case === "command") sent.push({ id: f.requestId, room: f.frame.value.roomId, ...f.frame.value.action }); }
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
