// The page, driven in a headless Chrome against the demo rooms. It runs an
// orchyd of its own on a free port and in a temporary folder, never the
// person's. `npm run build` first: orchyd holds the page it was built with.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { createServer as createSite, request } from "node:http";
import { connect, createServer } from "node:net";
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
async function open(query, width, height, at = site, there = () => !!document.querySelector(".app")?.innerText.includes("atlas") || !!document.querySelector(".tabbar")) {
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
  await send("Page.navigate", { url: at + query });
  await until(`the page at ${query}`, () => run(there));
  return {
    errors, run, send,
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

test("changes to the crew are kept, undone and saved", async () => {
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

test("a reply to a message is answered in its thread", async () => {
  const p = await open("?room=demo-inkwell", 1440, 900);
  await until("the message", async () => (await p.text(".stream")).includes("Started. Expect"));
  await p.run(() => [...document.querySelectorAll(".srow")].find((r) => r.innerText.includes("Started. Expect")).querySelector(".answer").click());
  await until("whom it is to", async () => (await p.text(".answering")).includes("Replying to Morgan"));
  await p.run(() => { const t = document.querySelector("#composer"); t.value = "in which folder?"; t.dispatchEvent(new InputEvent("input", { bubbles: true })); document.querySelector(".send").click(); });
  await until("the count", () => p.run(() => !!document.querySelector(".answers button, button.answers")));
  await p.run(() => document.querySelector("button.re").click());
  await until("the thread", async () => { const t = await p.text(".drawer"); return t.includes("Started. Expect") && t.includes("in which folder?"); });
  await p.close();
});

test("the chat draws its latest messages, and older ones as you scroll up", async () => {
  const ws = new WebSocket(`${site.replace("http", "ws")}ws?json=1`);
  await new Promise((r) => (ws.onopen = r));
  let sent = 0, answers = 0;
  ws.onmessage = ({ data }) => { const f = JSON.parse(data); if (f.result) sent++; else if (f.event?.messagePosted?.text.startsWith("The install part is done")) answers++; };
  const say = (i) => ws.send(JSON.stringify({ requestId: String(i), command: { roomId: "demo-inkwell", sendMessage: { kind: "MESSAGE_KIND_CHAT", text: `line ${i}` } } }));
  ws.send(JSON.stringify({ subscribe: { roomId: "demo-inkwell" } }));
  for (let i = 1; i < 150; i++) say(i);
  // The demo answers each a moment later. The last is sent after those answers, or they would push it out of what is drawn.
  await until("all of them sent and answered", () => sent >= 149 && answers >= 149);
  say(150);
  await until("the last one sent", () => sent >= 150);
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
  // What you say goes to the newest. An answer to it leaves you where you read.
  say(151);
  await until("what was just said", async () => (await p.text(".stream")).includes("line 151"));
  // Nobody scrolls in what isn't drawn yet: until it is, the page takes that for its own shrinking list, and stays at the newest.
  await p.run(() => new Promise((r) => requestAnimationFrame(() => setTimeout(r))));
  await p.run(() => (document.querySelector(".stream").scrollTop -= 500));
  await until("the way back to the newest", () => p.run(() => !!document.querySelector(".newest")));
  const at = () => p.run(() => document.querySelector(".stream").scrollTop), reading = await at(); // the answers all read the same, so not by place
  await until("its answer", () => answers >= 151);
  await sleep(200);
  assert.equal(await at(), reading);
  ws.close();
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
  // Files changed ends where the room does, and scrolls only when its files don't fit in that.
  const files = () => p.run(() => {
    const [card, room, tree] = [".filescard", ".roomp", ".tree"].map((s) => document.querySelector(s));
    return { ends: Math.abs(card.getBoundingClientRect().bottom - room.getBoundingClientRect().bottom) < 2, scrolls: tree.scrollHeight > tree.clientHeight + 1 };
  });
  assert.deepEqual(await files(), { ends: true, scrolls: false });
  const grow = (n) => p.run((n) => { const t = document.querySelector(".tree"), row = t.firstElementChild; for (let i = 0; i < n; i++) t.append(row.cloneNode(true)); }, n);
  await grow(18); // more than the 340 px it used to stop at
  assert.deepEqual(await files(), { ends: true, scrolls: false });
  await grow(80);
  assert.deepEqual(await files(), { ends: true, scrolls: true });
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
  await until("atlas again", async () => (await p.text(".goal")).includes("Settings store")); // ballot stays on screen until atlas can be drawn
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

// The demo as the person's phone gets it, through `tailscale serve`: that is what
// says who a request is from. Tailscale has never heard of this one.
async function fromAPhone() {
  const port = await freePort(), to = new URL(site), from = { "tailscale-user-login": "pat@example.com", "x-forwarded-for": "192.0.2.1" };
  const serve = createSite((q, a) => q.pipe(request({ host: to.hostname, port: to.port, method: q.method, path: q.url, headers: { ...q.headers, ...from } }, (r) => { a.writeHead(r.statusCode, r.headers); r.pipe(a); }).on("error", () => a.destroy())));
  serve.on("upgrade", (q, c, head) => {
    const up = connect(to.port, to.hostname, () => { up.write([`GET ${q.url} HTTP/1.1`, ...Object.entries({ ...q.headers, ...from }).map(([k, v]) => `${k}: ${v}`), "", ""].join("\r\n")); up.write(head); up.pipe(c).pipe(up); });
    for (const x of [up, c]) x.on("error", () => { up.destroy(); c.destroy(); });
  });
  await new Promise((r) => serve.listen(port, "127.0.0.1", r));
  const mac = (path, body = {}) => fetch(`${site}api/phone/${path}`, { method: "POST", body: JSON.stringify(body) }).then((r) => r.json());
  await mac("on", { host: `localhost:${port}`, login: from["tailscale-user-login"] });
  return { at: `http://localhost:${port}/`, mac, close: () => { serve.closeAllConnections(); serve.close(); } };
}

test("a phone takes Face ID to open, and then approves with a tap", async (t) => {
  const phone = await fromAPhone();
  t.after(phone.close);
  const p = await open("?room=demo-atlas", 393, 760, phone.at, () => !!document.querySelector(".lock form"));
  await p.send("WebAuthn.enable");
  const { authenticatorId } = await p.send("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true } });
  const face = (isUserVerified) => p.send("WebAuthn.setUserVerified", { authenticatorId, isUserVerified });
  assert.equal(await p.run(() => document.getElementById("root").innerText), "", "it drew something before it was open");

  // Set up with the Mac's code, it opens at once.
  await p.type(".lock input", (await phone.mac("code")).code);
  await p.click(".lock .approve", "Set up");
  await until("orchy", () => p.run(() => !document.querySelector(".lock") && !!document.querySelector(".tabbar")));
  await p.click(".tabbar button", "Chat");
  await until("the message field", () => p.run(() => !!document.querySelector("textarea")));
  await p.type("textarea", "half a thought");

  // It locks: orchyd no longer knows it, and Face ID doesn't see the person.
  await face(false);
  await p.send("Network.clearBrowserCookies");
  await p.run(() => document.dispatchEvent(new Event("visibilitychange")));
  await until("the lock", () => p.run(() => document.querySelector(".lock .approve")?.innerText.startsWith("Unlock")));
  assert.deepEqual(await p.run(async () => [document.getElementById("root").inert, getComputedStyle(document.querySelector(".tabbar")).visibility, (await fetch("/api/rooms")).status]), [true, "hidden", 401]);

  // Opened again, it is as it was left, and live.
  await face(true);
  await p.click(".lock .approve", "Unlock");
  await until("orchy as it was", () => p.run(() => !document.querySelector(".lock") && document.querySelector("textarea")?.value === "half a thought" && !document.getElementById("root").inert && !document.querySelector(".banner")));

  // An approval asks for nothing more: Face ID would say no now.
  await face(false);
  await p.click(".tabbar button", "Now");
  await p.click(".mbody .answers .approve");
  await until("the card gone", () => p.run(() => !document.querySelector(".mbody .answers .approve")));

  // Back after 16 minutes, it asks for Face ID by itself, once.
  await face(true);
  await p.send("Network.clearBrowserCookies");
  await p.run(() => {
    const now = Date.now, get = navigator.credentials.get.bind(navigator.credentials);
    Date.now = () => now() + 16 * 60_000;
    window.asked = 0;
    navigator.credentials.get = (o) => { window.asked++; return get(o); };
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await until("orchy again", () => p.run(() => window.asked > 0 && !document.querySelector(".lock")));
  await new Promise((r) => setTimeout(r, 1500));
  assert.equal(await p.run(() => window.asked), 1, "how often it asked for Face ID");
  assert.deepEqual(p.errors, []);
  await p.close();
});

test("Claude can run on the person's plan, with a share left for them", async () => {
  const p = await open("?room=demo-atlas&view=app", 1440, 860);
  const cells = () => [...document.querySelectorAll(".sect .cell")].map((c) => c.innerText.split("\n")[0]);
  await until("the choice", () => p.run(() => document.querySelector(".sect select")?.disabled === false));
  assert.ok(!(await p.run(cells)).includes("Crews' share of your plan"), "a share is asked for before the plan is used");
  const choose = (v) => p.run((v) => { const s = document.querySelector(".sect select"); s.value = v; s.dispatchEvent(new Event("change", { bubbles: true })); }, v);
  await choose("plan");
  await until("the share", () => p.run(() => document.querySelector(".sect").innerText.includes("Crews' share of your plan")));
  assert.deepEqual(await p.run(() => fetch("/api/plan").then((r) => r.json()).then((x) => [x.on, x.share, x.thenApi])), [true, 70, false]);
  await choose("api");
  await until("the API key again", () => p.run(() => fetch("/api/plan").then((r) => r.json()).then((x) => !x.on)));
  assert.deepEqual(p.errors, []);
  await p.close();
});
