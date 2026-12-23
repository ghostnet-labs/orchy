// The page, driven in a headless Chrome against the demo rooms. It runs an
// orchyd of its own on a free port and in a temporary folder, never the
// person's. `npm run build` first: orchyd holds the page it was built with.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";

const chrome = process.env.CHROME ?? ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/google-chrome", "/usr/bin/chromium"].find(existsSync);
const tmp = mkdtempSync(join(tmpdir(), "orchy-page-"));
const running = [];
let site, devtools;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const freePort = () => new Promise((r) => { const s = createServer().listen(0, "127.0.0.1", () => { const { port } = s.address(); s.close(() => r(port)); }); });
/** Waits until a check gives something true, and returns it. */
async function until(what, check) {
  for (const end = Date.now() + 15_000; Date.now() < end; await sleep(50)) {
    const got = await Promise.resolve().then(check).catch(() => false);
    if (got) return got;
  }
  assert.fail(`never saw ${what}`);
}

before(async () => {
  assert.ok(chrome, "no Chrome here: install it, or name one in CHROME");
  const orchyd = join(tmp, "orchyd"), [port, debug] = [await freePort(), await freePort()];
  execFileSync("go", ["build", "-o", orchyd, "./cmd/orchyd"], { cwd: join(import.meta.dirname, "../.."), stdio: "inherit" });
  running.push(spawn(orchyd, ["--demo", "--addr", `127.0.0.1:${port}`, "--data-dir", join(tmp, "data")], { stdio: "ignore" }));
  running.push(spawn(chrome, ["--headless=new", `--user-data-dir=${join(tmp, "chrome")}`, `--remote-debugging-port=${debug}`, "--no-first-run", "about:blank"], { stdio: "ignore" }));
  [site, devtools] = [`http://127.0.0.1:${port}/`, `http://127.0.0.1:${debug}`];
  await until("the demo", async () => (await fetch(site)).ok);
  await until("Chrome", async () => (await fetch(`${devtools}/json/version`)).ok);
});
after(async () => {
  await Promise.all(running.map((p) => new Promise((r) => { if (p.exitCode !== null) r(); p.on("exit", r); p.kill(); })));
  rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
});

/** Opens a page of the demo at a size. Anything it throws or logs as an error is in errors. */
async function open(query, width, height) {
  const target = await (await fetch(`${devtools}/json/new?about:blank`, { method: "PUT" })).json();
  const ws = new WebSocket(target.webSocketDebuggerUrl), waiting = new Map(), errors = [];
  await new Promise((r) => (ws.onopen = r));
  ws.onmessage = ({ data }) => {
    const m = JSON.parse(data);
    if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
    if (m.method === "Runtime.consoleAPICalled" && m.params.type === "error") errors.push(m.params.args.map((a) => a.value ?? a.description).join(" "));
    waiting.get(m.id)?.(m.result);
  };
  let n = 0;
  const send = (method, params = {}) => new Promise((r) => { waiting.set(++n, r); ws.send(JSON.stringify({ id: n, method, params })); });
  /** Runs a function in the page. */
  const run = async (f, ...args) => {
    const r = await send("Runtime.evaluate", { expression: `(${f})(...${JSON.stringify(args)})`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception.description);
    return r.result.value;
  };
  await send("Runtime.enable");
  await send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: width < 600 });
  await send("Page.navigate", { url: site + query });
  await until(`the page at ${query}`, () => run(() => !!document.querySelector(".app")?.innerText.includes("atlas") || !!document.querySelector(".tabbar")));
  return {
    errors, run,
    text: (sel) => run((sel) => document.querySelector(sel)?.innerText ?? "", sel),
    /** Clicks the first match whose text starts so, once it is there. */
    click: (sel, text = "") => until(`${sel} “${text}”`, () => run((sel, text) => {
      const it = [...document.querySelectorAll(sel)].find((e) => (e.querySelector("b")?.innerText || e.innerText).trim().startsWith(text) && !e.disabled);
      it?.click();
      return !!it;
    }, sel, text)),
    type: (sel, value) => run((sel, value) => {
      const e = document.querySelector(sel);
      e.value = value;
      e.dispatchEvent(new Event("input", { bubbles: true }));
    }, sel, value),
    close: () => fetch(`${devtools}/json/close/${target.id}`),
  };
}
const crew = (p) => p.run(() => [...document.querySelectorAll(".member b")].map((b) => b.innerText).join());

const pages = ["", "&view=work", "&view=costs", "&view=settings", "&view=settings/Crew/kai", "&view=app", "&view=fleet", "&view=new"];
for (const [width, height] of [[1440, 900], [800, 800], [393, 760]]) {
  test(`every page fits and stays put at ${width} wide`, async () => {
    await Promise.all(pages.map(async (q) => {
      const p = await open(`?room=demo-atlas${q}`, width, height);
      await sleep(400);
      const at = await p.run(() => {
        const bar = document.querySelector(".tabs, .mhead"), was = bar?.getBoundingClientRect().top;
        scrollTo(0, 9999);
        for (const e of document.querySelectorAll("main, .mbody")) e.scrollTop = 1e6;
        return { empty: document.body.innerText.trim().length < 40, over: Math.max(...[document.documentElement, ...document.querySelectorAll("main, .mbody")].map((e) => e.scrollWidth - e.clientWidth)), moved: scrollY || (bar?.getBoundingClientRect().top ?? 0) - (was ?? 0) };
      });
      assert.deepEqual([at, p.errors], [{ empty: false, over: 0, moved: 0 }, []], `the page “${q}”`);
      await p.close();
    }));
  });
}

test("a phone has its five tabs", async () => {
  const p = await open("?room=demo-atlas", 393, 760);
  const names = () => p.run(() => [...document.querySelectorAll(".tabbar button")].map((b) => b.innerText.replace(/[\d\s]/g, "")).join());
  assert.equal(await until("the tabs", names), "Now,Chat,Work,Crew,More");
  await p.close();
});

test("changes to the crew are kept, undone and saved", async () => {
test("a phone shows what each agent has spent on the goal", async () => {
  const p = await open("?room=demo-ballot", 393, 760);
  const spent = await until("what was spent", () => p.run(() => {
    const usd = (e) => Number(e?.innerText.match(/\$([\d.]+)/)?.[1]);
    const each = [...document.querySelectorAll(".rows .ends2 .m")].map(usd), all = usd([...document.querySelectorAll(".goalcard .note")].at(-1));
    return each.length && all && { each, all };
  }));
  assert.ok(Math.abs(spent.each.reduce((a, b) => a + b, 0) - spent.all) <= 0.03, JSON.stringify(spent));
  await p.close();
});

  const p = await open("?room=demo-inkwell&view=settings/Crew/rowan", 1440, 900);
  const name = ".cells input";
  await until("Rowan's settings", () => p.run((s) => document.querySelector(s)?.value === "Rowan", name));
  await p.type(name, "Robin");
  await p.click(".setfoot button", "Undo");
  assert.equal(await p.run((s) => document.querySelector(s).value, name), "Rowan");
  await p.type(name, "");
  await p.click(".setfoot button", "Save");
  await until("why it can't be saved", async () => /name/i.test(await p.text(".setfoot")));
  await p.type(name, "Robin");
  await p.click(".setfoot button", "Save");
  await p.click(".setback");
  await until("the new name in the crew", async () => (await crew(p)).includes("Robin"));
  assert.deepEqual(p.errors, []);
  await p.close();
});

test("someone can be removed from the crew and added again", async () => {
  const p = await open("?room=demo-inkwell&view=settings/Crew", 1440, 900);
  for (let i = 0; i < 2; i++) {
    await p.click(".cell button", "+ Tech Lead");
    await p.click(".acts button", "Add to");
    await until("Quinn in the crew", async () => (await crew(p)).includes("Quinn"));
    await p.click(".member", "Quinn");
    await p.click(".cells button", "Remove…");
    await p.click(".cells button", "Remove them");
    await until("the crew without Quinn", async () => { const c = await crew(p); return c && !c.includes("Quinn"); });
  }
  await p.close();
});

test("a model is named as its maker does, and leads to where it is changed", async () => {
  const p = await open("?room=demo-atlas&view=costs", 1440, 900);
  await p.click(".worktable button", "Opus 5.6");
  await until("Kai's settings", () => p.run(() => document.querySelector(".cells input")?.value === "Kai"));
  await p.close();
});

test("the arrow keys put rooms in order", async () => {
  const p = await open("?view=fleet", 1440, 900);
  const order = () => p.run(() => [...document.querySelectorAll(".froom b")].map((b) => b.innerText).join());
  await until("the rooms", async () => (await order()) === "atlas,ballot,inkwell");
  await p.run(() => document.querySelector(".fleet button.rank").dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true })));
  await until("atlas second", async () => (await order()) === "ballot,atlas,inkwell");
  await until("the focus on it still", () => p.run(() => document.activeElement === document.querySelectorAll(".fleet button.rank")[1]));
  await p.close();
});

test("the chat draws its latest messages, and older ones as you scroll up", async () => {
  const ws = new WebSocket(`${site.replace("http", "ws")}ws?json=1`);
  await new Promise((r) => (ws.onopen = r));
  let answered = 0;
  ws.onmessage = () => answered++;
  for (let i = 1; i <= 150; i++) ws.send(JSON.stringify({ requestId: String(i), command: { roomId: "demo-inkwell", sendMessage: { kind: "MESSAGE_KIND_CHAT", text: `line ${i}` } } }));
  await until("all of them sent", () => answered >= 150);
  ws.close();
  const p = await open("?room=demo-inkwell", 1440, 900);
  const rows = () => p.run(() => document.querySelectorAll(".stream .srow").length);
  await until("the newest", async () => (await p.text(".stream")).includes("line 150"));
  assert.ok((await rows()) < 110, `${await rows()} drawn at first`);
  const place = () => p.run(() => { const box = document.querySelector(".stream").getBoundingClientRect(); return [...document.querySelectorAll(".stream .srow")].find((e) => e.getBoundingClientRect().bottom > box.top + 1).innerText; });
  await p.run(() => (document.querySelector(".stream").scrollTop -= 500));
  await sleep(100);
  await p.run(() => (document.querySelector(".stream").scrollTop = 300));
  const before = await place();
  await until("older ones", async () => (await rows()) > 140);
  assert.equal(await place(), before);
  assert.deepEqual(p.errors, []);
  await p.close();
});

test("Mission control has each run under its agent, and helpers under their lead", async () => {
  const p = await open("?room=demo-ballot", 1440, 900);
  const helpers = () => p.run(() => [...document.querySelectorAll(".agent + .under")].map((u) => `${u.previousElementSibling.querySelector(".agent-name").innerText}: ${[...u.querySelectorAll(".agent-name")].map((n) => n.innerText)}`).join());
  await until("Kai's helpers, the finished one too", async () => (await helpers()) === "Kai · Engineer: Kai·1,Kai·2");
  await p.click(".under .peek");
  await until("all of Kai·1's run", async () => /Inspect[^]*Stop/.test(await p.text(".under .agent.open .agent-run")));
  await until("the files, and the lines changed in them", async () => /ballot\.js\s*\+88 −4/.test(await p.text(".tree")));
  await until("where something was noticed, in full", () => p.run(() => { const w = document.querySelector(".qtext .where"); return !!w && w.scrollHeight <= w.clientHeight; }));
  assert.deepEqual(await p.run(() => [...document.querySelectorAll(".col")].map((c) => [...c.children].map((x) => x.getAttribute("aria-label")).join())), ["Crew,Needs you,Tasks and Queue,Noticed", "Room", "Files changed"]);
  await until("what waits on you, above the crew", () => p.run(() => { const top = (s) => document.querySelector(s)?.getBoundingClientRect().top; return top(".needs:not(.calm)") < top(".crewcard"); }));
  // Cards arranged before these places go to them.
  await p.run(() => { localStorage.setItem("orchy-look", JSON.stringify({ size: 110, widths: [340, 440], columns: [["crew", "tasks", "changes", "queue", "noticed"], ["recorder", "room"], ["needs", "run"]] })); location.reload(); });
  await until("the tasks on the left", () => p.run(() => document.documentElement.style.getPropertyValue("--zoom") === "1.1" && !!document.querySelector(".col:first-child .taskscard")));
  await p.run(() => localStorage.removeItem("orchy-look"));
  assert.deepEqual(p.errors, []);
  await p.close();
});

test("an opened run stays on its newest output, also once its oldest goes", async () => {
  const p = await open("?room=demo-atlas", 1440, 900);
  await p.run(() => { const send = WebSocket.prototype.send; WebSocket.prototype.send = function (x) { window.live = this; return send.call(this, x); }; });
  await p.click("[role=tab], .tab", "ballot"); // subscribing to a room uses the connection
  await until("the connection", () => p.run(() => !!window.live));
  await p.click("[role=tab], .tab", "atlas");
  await p.click(".agent.on .peek");
  await until("the run", () => p.run(() => !!document.querySelector(".agent-run .term")));
  const gap = () => p.run(() => { const t = document.querySelector(".agent-run .term"); return t.scrollHeight - t.scrollTop - t.clientHeight; });
  // As orchyd sends it: { output (12): { room_id, run_id, seq, stream, data } }.
  const print = (from, to) => p.run(async (from, to) => {
    const varint = (n) => { const out = []; for (; n > 127; n = Math.floor(n / 128)) out.push((n % 128) | 128); return [...out, n]; };
    const bytes = (field, b) => [...varint(field * 8 + 2), ...varint(b.length), ...b], text = (t) => [...new TextEncoder().encode(t)];
    for (let i = from; i < to; i += 10) {
      const lines = Array.from({ length: 10 }, (_, k) => `line ${i + k}\n`).join("");
      const chunk = [...bytes(1, text("demo-atlas")), ...bytes(2, text("run-n3")), 24, ...varint(1e9 + i), 32, 1, ...bytes(5, text(lines))];
      live.onmessage(new MessageEvent("message", { data: new Uint8Array(bytes(12, chunk)).buffer }));
      await new Promise((r) => requestAnimationFrame(() => setTimeout(r, 10)));
    }
    return document.querySelector(".agent-run .term").innerText.includes(`line ${to - 1}`);
  }, from, to);
  assert.ok(await print(0, 600));
  assert.ok((await gap()) < 30, `it is ${await gap()} px from the newest`);
  // Someone who scrolls up to read stays there.
  await p.run(() => { document.querySelector(".agent-run .term").scrollTop -= 300; });
  await sleep(100);
  await print(600, 620);
  assert.ok((await gap()) > 250);
  assert.deepEqual(p.errors, []);
  await p.close();
});

test("a goal that is over leaves the header", async () => {
  const p = await open("?room=demo-ballot", 1440, 900);
  await until("the goal", async () => (await p.text(".goal")).includes("Ranked-choice"));
  await p.click(".needs button", "Hold");
  await until("the header without it", async () => !(await p.text(".goal")) && !!(await p.text(".views")));
  await p.close();
});

test("a goal's pull request can be approved in advance, and that taken back", async () => {
  const p = await open("?room=demo-atlas&view=work", 1440, 900);
  const on = (want) => until(`the switch ${want}`, () => p.run((want) => document.querySelector(".ahead .switch")?.getAttribute("aria-checked") === want, want));
  await on("false");
  await p.click(".ahead .switch");
  await on("true");
  await p.click(".ahead .switch");
  await on("false");
  assert.deepEqual(p.errors, []);
  await p.close();
});
