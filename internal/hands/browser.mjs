// orchy's browser, inside the VM a room keeps for websites. orchyd serves this
// file at each boot in place of runner.mjs. It runs one Chrome in a window on a
// screen of its own, does the one thing at a time orchyd asks for, and sends
// pictures of that screen while someone watches.
//
// Two things are decided here, next to the click itself, so that a page can't
// change in between: an agent never presses a button that orders, pays, sends
// or deletes, and never fills in a password, a code or a card. Only `press`,
// which orchyd sends for the person's answered card, may do the first; only
// the person, through `input`, does the second.
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

const ORCHYD = process.env.ORCHYD ?? "http://10.77.0.1";
const WIDTH = 1440, HEIGHT = 900;
const SCREEN = existsSync("/usr/bin/Xvfb") && ":99"; // without one, as in tests on a Mac, nobody can watch
const PROFILE = process.env.ORCHY_PROFILE ?? join(homedir(), ".orchy-browser"); // the room's sign-ins; it outlives the VM's restarts
const REFUSED = "net::ERR_TUNNEL_CONNECTION_FAILED";
let closing = false;
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// ---- Chrome, over a pipe, so that no page can reach its controls ----

mkdirSync(PROFILE, { recursive: true });
for (const f of ["SingletonLock", "SingletonCookie", "SingletonSocket"]) rmSync(join(PROFILE, f), { force: true }); // left by a VM that was switched off
const env = { ...process.env, ...(SCREEN && { DISPLAY: SCREEN }) };
if (SCREEN) {
  const also = (cmd, args) => spawn(cmd, args, { env, stdio: "ignore" }).on("exit", () => closing || process.exit(1));
  for (const f of ["/tmp/.X99-lock", "/tmp/.X11-unix/X99"]) rmSync(f, { force: true });
  also("Xvfb", [SCREEN, "-screen", "0", `${WIDTH}x${HEIGHT}x24`, "-nolisten", "tcp"]);
  for (let i = 0; !existsSync(`/tmp/.X11-unix/X99`) && i < 100; i++) await wait(50);
  also("openbox", []);
}
const chrome = spawn(process.env.ORCHY_CHROME ?? "google-chrome-stable", [
  // Chrome tells sites by itself that a program drives it (navigator.webdriver). That stays.
  ...(SCREEN ? ["--start-maximized", "--hide-crash-restore-bubble"] : ["--headless=new"]),
  "--remote-debugging-pipe", `--user-data-dir=${PROFILE}`, `--window-size=${WIDTH},${HEIGHT}`,
  // Everything goes through orchyd, this machine's own addresses included, and
  // orchyd lets only the sites the person allowed through.
  `--proxy-server=${new URL(ORCHYD).host}`, "--proxy-bypass-list=<-loopback>",
  "--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-background-networking", "--disable-component-update",
  "--disable-extensions", "--disable-quic", "--password-store=basic", "--use-mock-keychain",
  ...(process.env.ORCHY_CHROME_FLAGS?.split(" ") ?? []), "about:blank",
], { env, stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] });
chrome.on("error", (e) => { console.error(`Chrome: ${e.message}`); process.exit(1); });
chrome.on("exit", () => closing || process.exit(1)); // the boot service starts both again

let calls = 0, unread = "";
const open = new Map();
const cdp = (method, params = {}, sessionId) => new Promise((ok, no) => {
  const id = ++calls;
  open.set(id, { ok, no });
  chrome.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
});
chrome.stdio[4].setEncoding("utf8");
chrome.stdio[4].on("data", (chunk) => {
  const parts = (unread + chunk).split("\0");
  unread = parts.pop();
  for (const p of parts) {
    const m = JSON.parse(p);
    if (!m.id) { heard(m); continue; }
    const c = open.get(m.id);
    open.delete(m.id);
    m.error ? c.no(new Error(m.error.message)) : c.ok(m.result);
  }
});

const pages = new Map(); // target → its session, oldest first
let page, notes = [];
let persons = false, dialog; // whether the person used it last, and the page with a question open
// Addresses that were only ever reached by sending something there. Opening one
// again could send it again, and some shops take any visit for an order.
const SENT = join(PROFILE, "orchy-sent.json");
const visited = new Set(), sent = new Set((() => { try { return JSON.parse(readFileSync(SENT, "utf8")); } catch { return []; } })());
const place = (url) => url.replace(/[?#].*$/, "");
const asked = new Map(), refused = new Set(); // what the page loads, and the hosts orchyd didn't let it
const here = (method, params) => cdp(method, params, page);

function heard({ method, params, sessionId }) {
  if (method === "Target.targetCreated" && params.targetInfo.type === "page") enter(params.targetInfo.targetId).catch(() => {});
  else if (method === "Target.targetDestroyed" && pages.has(params.targetId)) {
    const was = pages.get(params.targetId);
    pages.delete(params.targetId);
    if (was === page && !closing) show([...pages.values()].at(-1)).catch(() => {});
  } else if (method === "Page.javascriptDialogOpening") {
    // The person answers their own. An agent's is answered no: what it asks
    // about is not the agent's to say yes to.
    if (persons) { dialog = sessionId; return; }
    const ask = params.type === "confirm" || params.type === "prompt";
    if (params.type !== "beforeunload") notes.push(`The page said: "${params.message.slice(0, 300)}"${ask ? " (answered no)" : ""}`);
    cdp("Page.handleJavaScriptDialog", { accept: !ask }, sessionId).catch(() => {});
  } else if (method === "Page.javascriptDialogClosed") dialog = undefined;
  else if (method === "Network.requestWillBeSent") {
    if (asked.size > 5000) asked.clear();
    asked.set(params.requestId, params.request.url);
    if (params.type === "Document") {
      const at = place(params.request.url);
      if (params.request.method === "GET") visited.add(at);
      else if (!visited.has(at) && !sent.has(at)) {
        sent.add(at);
        try { writeFileSync(SENT, JSON.stringify([...sent].slice(-1000))); } catch {}
      }
    }
  } else if (method === "Network.loadingFailed") {
    if (params.errorText === REFUSED && refused.size < 20) try { refused.add(new URL(asked.get(params.requestId)).host); } catch {}
    asked.delete(params.requestId);
  } else if (method === "Network.loadingFinished") asked.delete(params.requestId);
}

async function enter(targetId) {
  if (pages.has(targetId)) return;
  pages.set(targetId, "");
  const { sessionId } = await cdp("Target.attachToTarget", { targetId, flatten: true });
  pages.set(targetId, sessionId);
  await cdp("Page.enable", {}, sessionId);
  await cdp("Network.enable", {}, sessionId);
  if (!SCREEN) await cdp("Emulation.setDeviceMetricsOverride", { width: WIDTH, height: HEIGHT, deviceScaleFactor: 1, mobile: false }, sessionId);
  await show(sessionId);
}

async function show(sessionId) {
  page = sessionId;
  if (!page) return cdp("Target.createTarget", { url: "about:blank" });
}

// front makes the tab the person left in front the one an agent goes on with.
async function front() {
  if (!persons) return;
  persons = false;
  if (dialog) await cdp("Page.handleJavaScriptDialog", { accept: false }, dialog).catch(() => {});
  const seen = async (id) => (await cdp("Runtime.evaluate", { expression: "document.hasFocus() ? 2 : document.visibilityState === 'visible' ? 1 : 0", returnByValue: true }, id).catch(() => ({}))).result?.value ?? 0;
  let best = 0;
  for (const id of [page, ...pages.values()]) { const n = id ? await seen(id) : 0; if (n > best) { best = n; page = id; } }
  if (!best && page) await here("Page.bringToFront").catch(() => {});
}

// ---- The screen, as the person sees and uses it ----

let film, hand;
// Pictures of the whole screen, each sent only if it differs from the last.
function watch(on) {
  if (!SCREEN || on === !!film) return;
  if (!on) { film.kill(); film = undefined; return; }
  let data = Buffer.alloc(0), last;
  const f = film = spawn("ffmpeg", ["-loglevel", "error", "-f", "x11grab", "-framerate", "12", "-video_size", `${WIDTH}x${HEIGHT}`, "-draw_mouse", "0", "-i", SCREEN,
    "-c:v", "mjpeg", "-q:v", "4", "-f", "image2pipe", "-"], { env, stdio: ["ignore", "pipe", "ignore"] });
  f.stdout.on("data", (chunk) => {
    let from = Math.max(0, data.length - 1);
    data = Buffer.concat([data, chunk]);
    for (let end; (end = data.indexOf("\xff\xd9", from, "latin1")) >= 0; from = 0) {
      const jpeg = data.subarray(0, end + 2);
      data = data.subarray(end + 2);
      if (last?.equals(jpeg) || ws.bufferedAmount > 4e6) continue;
      last = jpeg;
      send({ screen: { jpeg: jpeg.toString("base64"), width: WIDTH, height: HEIGHT } });
    }
  });
  f.on("exit", () => { if (film === f) { film = undefined; setTimeout(() => film || watch(true), 1000); } });
}

// The screen has nothing to bring a minimised window back with.
async function unhide() {
  const { windowId, bounds } = await here("Browser.getWindowForTarget").catch(() => ({}));
  if (bounds?.windowState === "minimized") for (const windowState of ["normal", "maximized"]) await here("Browser.setWindowBounds", { windowId, bounds: { windowState } }).catch(() => {});
}

const KEYS = { Enter: "Return", Backspace: "BackSpace", Delete: "Delete", Tab: "Tab", Escape: "Escape", ArrowLeft: "Left", ArrowRight: "Right", ArrowUp: "Up", ArrowDown: "Down", Home: "Home", End: "End", PageUp: "Prior", PageDown: "Next", Insert: "Insert", "\n": "Return", "\t": "Tab" };
const keysym = (k) => KEYS[k] ?? (/^F([1-9]|1[0-2])$/.test(k) ? k : [...k].length === 1 && k >= " " ? `U${k.codePointAt(0).toString(16).padStart(4, "0")}` : "");
const BUTTON = { left: 1, middle: 2, right: 3 };
// What the person does, as lines for xdotool, which keeps it out of any list of processes.
function act(i) {
  const held = [i.modifiers & 2 && "ctrl", i.modifiers & 1 && "alt", i.modifiers & 8 && "shift"].filter(Boolean);
  const at = `mousemove ${Math.trunc(Number(i.x)) || 0} ${Math.trunc(Number(i.y)) || 0}`;
  if (i.text) return [...i.text.replace(/\r\n?/g, "\n")].map(keysym).filter(Boolean).map((k) => `key --delay 1 ${k}`);
  if (i.type === "key") {
    const k = keysym(String(i.key)), one = [...String(i.key)].length === 1;
    // A letter already has its shift in it, and on a Mac its option.
    return k ? [`key --delay 1 ${[...held.filter((h) => !one || (h === "shift" ? held.includes("ctrl") : h === "ctrl")), one && held.includes("ctrl") ? keysym(i.key.toLowerCase()) : k].join("+")}`] : [];
  }
  if (i.type === "mouseMoved") return [at];
  if (i.type === "mousePressed") return [at, ...held.map((h) => `keydown ${h}`), `mousedown ${BUTTON[i.button] ?? 1}`];
  if (i.type === "mouseReleased") return [at, `mouseup ${BUTTON[i.button] ?? 1}`, "keyup ctrl", "keyup alt", "keyup shift"];
  if (i.type === "mouseWheel") return [at, ...Array(Math.min(10, Math.abs(Math.trunc(i.dy)) || 0)).fill(`click ${i.dy > 0 ? 5 : 4}`), ...Array(Math.min(10, Math.abs(Math.trunc(i.dx)) || 0)).fill(`click ${i.dx > 0 ? 7 : 6}`)];
  return [];
}

// ---- The page, as an agent reads it ----

// This runs in a world of its own in the page: its scripts can't see it or
// change what it finds.
function inPage() {
  if (globalThis.orchy) return;
  const CLICKS = "a[href],button,input,select,textarea,summary,[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=option],[role=switch],[role=combobox],[contenteditable=true],[onclick]";
  const clean = (s) => (s ?? "").replace(/\s+/g, " ").trim();
  const seen = (el) => {
    const r = el.getBoundingClientRect(), st = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && st.visibility !== "hidden" && st.display !== "none" && Number(st.opacity) !== 0;
  };
  const label = (el) => {
    const by = el.getAttribute("aria-labelledby")?.split(/\s+/).map((id) => el.getRootNode().getElementById?.(id)?.textContent).join(" ");
    const button = el.matches("input[type=submit],input[type=button],input[type=reset],input[type=image]");
    return clean(by || el.getAttribute("aria-label") || (button ? el.value || el.alt || "Submit" : "") || (el.matches("input,select,textarea") ? [...(el.labels ?? [])].map((l) => l.innerText).join(" ") || el.placeholder || el.name : el.innerText) ||
      el.title || el.querySelector?.("img[alt]")?.alt || "").slice(0, 160);
  };
  // What only the person fills in, and whose value nobody else is told.
  const secret = (el) => {
    if (!el.matches("input,textarea")) return false;
    const kind = `${el.autocomplete} ${el.name} ${el.id} ${el.placeholder} ${label(el)}`;
    return el.type === "password" || /passw\S*d|\bcc-|one-time-code|card.?(num|no\b)|credit.?card|debit.?card|\bcv[cv]2?\b|security.?code|expir|\biban\b|routing|account.?num|sort.?code|\bssn\b|social.?security|passport|\botp\b|verification.?code|passcode|\bpin\b/i.test(kind);
  };
  const words = () => document.body?.innerText ?? "";
  // Where an order is about to be placed, every button is suspect but the ones
  // that plainly only change it.
  const paying = () => /checkout|payment|place-?order|order-?review|\/pay\b|\/buy\b/i.test(location.pathname + location.hash) ||
    [...document.querySelectorAll("h1,h2,legend")].some((h) => seen(h) && /check ?out|payment|review (your|and)|your order|order summary/i.test(h.innerText));
  const ORDERS = /\b(buy|pay|donate|subscribe|renew|bid|purchase|reserve)\b|\b(place|submit|confirm|complete|finish|finali[sz]e|send|make|authori[sz]e)\b.{0,24}\b(order|purchase|payment|booking|reservation|check ?out|transfer|transaction)\b|\border (now|and pay)\b|\bstart\b.{0,16}\b(trial|membership|plan|subscription)\b|\bbook (now|it)\b/i;
  const OUTWARD = /^(send|post|publish|share|tweet|reply|delete|submit)\b|\b(delete|close|deactivate)\b.{0,20}\baccount\b|\bcancel\b.{0,20}\b(order|subscription|booking|membership|plan)\b|\b(create|open)\b.{0,12}\baccount\b|\bsign ?up\b|\bregister\b|\bunsubscribe\b|\b(i|accept|agree)\b.{0,16}\b(agree|accept|terms|conditions)\b/i;
  const HARMLESS = /^(\+|[-−–]|×|✕|x|close|back|edit|change|apply|update|remove|add|save|select|choose|continue|next|show|hide|view|see|more|less|search|menu|use|keep|return|go back|open|deliver|pick|increase|decrease|quantity|sign in|log ?in|help|cancel)\b|^(\+|[-−–]|×|✕)$/i;
  const final = (el) => {
    const b = el.closest(CLICKS) ?? el, l = label(b);
    if (b.matches("select,textarea,input:not([type=submit],[type=button],[type=image])")) return "";
    if (ORDERS.test(l) && !/\bhistory\b/i.test(l)) return "order";
    const link = b.matches("a[href]") && !b.matches("[role=button]") && !/^(#|javascript:)/i.test(b.getAttribute("href"));
    if (!link && OUTWARD.test(l)) return "outward";
    if (!link && paying() && !HARMLESS.test(l)) return "order";
    return "";
  };
  let refs = [];
  const role = (el) => {
    const r = el.getAttribute("role");
    if (r) return r;
    if (el.matches("a")) return "link";
    if (el.matches("select")) return "choice";
    if (el.matches("input")) return { checkbox: "checkbox", radio: "radio", submit: "button", button: "button", image: "button", reset: "button" }[el.type] ?? "field";
    if (el.matches("textarea,[contenteditable=true]")) return "field";
    return "button";
  };
  const say = (el) => {
    const n = refs.push(el), r = role(el), l = label(el), x = [];
    if (secret(el)) x.push(el.value ? "filled in" : "empty", "only the person fills this in");
    else if (r === "field") x.push(el.value ? `now "${clean(el.value).slice(0, 120)}"` : "empty");
    if (r === "choice") x.push(`now "${clean(el.selectedOptions[0]?.text)}"`, `of: ${[...el.options].slice(0, 25).map((o) => clean(o.text)).join(" | ")}`);
    if (el.checked || el.getAttribute("aria-checked") === "true") x.push("on");
    if (el.disabled || el.getAttribute("aria-disabled") === "true") x.push("disabled");
    const f = r === "field" || r === "choice" ? "" : final(el);
    if (f) x.push("only the person can have this pressed");
    return `[${n}] ${r} "${l}"${x.length ? ` (${x.join("; ")})` : ""}`;
  };
  const read = () => {
    refs = [];
    const out = [];
    let line = "";
    const flush = () => { if (clean(line)) out.push(clean(line)); line = ""; };
    const walk = (node) => {
      if (node.nodeType === Node.TEXT_NODE) { line += node.textContent; return; }
      if (node.nodeType !== Node.ELEMENT_NODE && node.nodeType !== Node.DOCUMENT_FRAGMENT_NODE) return;
      if (node.matches?.("script,style,noscript,template,svg,head")) return;
      if (node.nodeType === Node.ELEMENT_NODE) {
        const st = getComputedStyle(node);
        if (st.display === "none" || node.getAttribute("aria-hidden") === "true" && !node.matches(CLICKS)) return;
        if (node.matches("iframe")) {
          flush();
          let inner; try { inner = node.contentDocument; } catch {}
          if (inner?.body) walk(inner.body); else if (seen(node)) out.push(`(a frame from ${(() => { try { return new URL(node.src).host; } catch { return "elsewhere"; } })()} that can't be read)`);
          return;
        }
        // A part of the page that only listens for clicks, with things to click in it, isn't one thing.
        const part = node.matches("[onclick]:not(a,button,input,select,textarea,summary,[role],[contenteditable])") && node.querySelector(CLICKS);
        if (node.matches(CLICKS) && !part) {
          if (!seen(node) && !(node.matches("input[type=checkbox],input[type=radio]") && node.labels?.length)) return;
          flush(); out.push(say(node)); return;
        }
        if (node.matches("img[alt]") && clean(node.alt) && seen(node)) { line += ` (picture: ${clean(node.alt)}) `; return; }
        const head = /^H([1-6])$/.exec(node.tagName);
        const block = head || !["inline", "inline-block", "contents"].includes(st.display);
        if (block) flush();
        if (head) line += `${"#".repeat(Number(head[1]))} `;
        for (const c of node.shadowRoot ? node.shadowRoot.childNodes : node.childNodes) walk(c);
        if (block) flush();
        return;
      }
      for (const c of node.childNodes) walk(c);
    };
    if (document.body) walk(document.body);
    flush();
    return { url: location.href, title: document.title, text: out.join("\n") };
  };
  const get = (n) => {
    const el = refs[n - 1];
    if (!el?.isConnected) throw new Error(`[${n}] isn't on the page any more; read it again`);
    return el;
  };
  const at = (el) => {
    const t = el.matches("input[type=checkbox],input[type=radio]") && !seen(el) && el.labels?.[0] || el;
    t.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
    let r = t.getClientRects()[0] ?? t.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
    const top = t.getRootNode().elementFromPoint?.(x, y);
    if (top && top !== t && !t.contains(top) && !top.contains(t) && ![...(t.labels ?? [])].some((l) => l.contains(top))) {
      throw new Error(`something covers it: "${label(top.closest(CLICKS) ?? top).slice(0, 80) || top.tagName.toLowerCase()}"`);
    }
    for (let w = t.ownerDocument.defaultView; w !== window && w.frameElement; w = w.parent) { const f = w.frameElement.getBoundingClientRect(); x += f.left; y += f.top; }
    return { x, y };
  };
  const buttons = (l) => [...document.querySelectorAll(CLICKS)].filter((el) => seen(el) && !el.disabled && label(el) === l);
  const digits = (s) => s.replace(/[^\d.,]/g, "");
  const shows = (total) => !digits(total) || (words().match(/\d[\d.,]*\d|\d/g) ?? []).includes(digits(total));
  globalThis.orchy = {
    read,
    quiet: () => `${document.readyState} ${document.querySelectorAll("*").length} ${words().length}`,
    // How to click it, or why an agent may not.
    click: (n) => { const el = get(n), f = final(el); return f ? { final: f, label: label(el.closest(CLICKS) ?? el) } : { ...at(el), label: label(el) }; },
    focus: (n, submit) => {
      const el = get(n);
      if (secret(el)) return { secret: true };
      if (el.matches("select")) throw new Error(`[${n}] is a choice; use choose`);
      if (!el.matches("input,textarea,[contenteditable=true],[role=combobox],[role=textbox]")) throw new Error(`[${n}] isn't a field`);
      // Enter presses the form's own button.
      const b = submit && (el.form ?? el.closest("form"))?.querySelector("button:not([type=button],[type=reset]),input[type=submit],input[type=image]");
      if (submit && (b ? final(b) : paying())) return { final: "order", label: b ? label(b) : "Enter" };
      el.scrollIntoView({ block: "center", behavior: "instant" });
      el.focus();
      if (el.select) el.select(); else getSelection().selectAllChildren(el);
      return { label: label(el) };
    },
    choose: (n, option) => {
      const el = get(n);
      if (!el.matches("select")) throw new Error(`[${n}] isn't a choice; click it instead`);
      const o = [...el.options].find((o) => clean(o.text).toLowerCase() === clean(option).toLowerCase());
      if (!o) throw new Error(`it has no "${option}"`);
      el.value = o.value;
      for (const t of ["input", "change"]) el.dispatchEvent(new Event(t, { bubbles: true }));
      return { label: label(el) };
    },
    scroll: (down) => { scrollBy({ top: (down ? 1 : -1) * innerHeight * 0.9, behavior: "instant" }); return {}; },
    // For a card: the button as it is now, and whether the total is on the page.
    about: (n, total) => { const el = get(n).closest(CLICKS) ?? get(n); return { site: location.host, button: label(el), kind: final(el), shown: shows(total), only: buttons(label(el)).length === 1 }; },
    press: (site, l, total) => {
      if (location.host !== site) throw new Error(`the browser is on ${location.host} now, not ${site}`);
      const found = buttons(l);
      if (found.length !== 1) throw new Error(found.length ? `there are ${found.length} buttons "${l}" now` : `"${l}" isn't on the page any more`);
      if (!shows(total)) throw new Error(`the page doesn't show ${total} any more`);
      return at(found[0]);
    },
  };
}

// ask runs one of the functions above in the page.
async function ask(name, ...args) {
  const { frameTree } = await here("Page.getFrameTree");
  const { executionContextId } = await here("Page.createIsolatedWorld", { frameId: frameTree.frame.id, worldName: "orchy" });
  const run = (expression) => here("Runtime.evaluate", { contextId: executionContextId, expression, returnByValue: true });
  await run(`(${inPage})()`);
  const { result, exceptionDetails: wrong } = await run(`orchy.${name}(${args.map((a) => JSON.stringify(a ?? null)).join(",")})`);
  if (wrong) throw new Error((wrong.exception?.description ?? wrong.text).split("\n")[0].replace(/^Error: /, ""));
  return result.value;
}

// settled waits for a page to stop changing, for a while.
async function settled() {
  let was, same = 0;
  for (let i = 0; i < 40 && same < 2; i++) {
    await wait(i ? 250 : 400);
    const now = await ask("quiet").catch(() => undefined);
    same = now && now === was && now.startsWith("complete") ? same + 1 : 0;
    was = now;
  }
}

const PART = 14_000;
async function read(part = 1) {
  const p = await ask("read"), parts = Math.max(1, Math.ceil(p.text.length / PART)), n = Math.min(Math.max(1, part), parts);
  const said = notes, not = [...refused];
  notes = [];
  refused.clear();
  return { url: p.url, title: p.title, text: p.text.slice((n - 1) * PART, n * PART), part: n, parts, notes: said, refused: not };
}

async function mouse({ x, y }) {
  for (const type of ["mouseMoved", "mousePressed", "mouseReleased"]) {
    await here("Input.dispatchMouseEvent", { type, x, y, ...(type !== "mouseMoved" && { button: "left", clickCount: 1, buttons: 1 }) });
  }
}
const enterKey = async () => {
  for (const type of ["keyDown", "keyUp"]) await here("Input.dispatchKeyEvent", { type, key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, ...(type === "keyDown" && { text: "\r" }) });
};
const notYours = (x) => {
  throw new Error(`"${x.label}" ${x.final === "outward" ? "sends, posts, agrees to or deletes something" : "may place an order or pay"}, so only the person can have it pressed: ask with request_press`);
};
const go = async (url) => {
  const u = new URL(url);
  if (u.protocol !== "https:") throw new Error("only https addresses can be opened");
  const { errorText } = await here("Page.navigate", { url: u.href });
  if (errorText && errorText !== "net::ERR_ABORTED") throw new Error(errorText === REFUSED ? `this room may not open ${u.host}, or it can't be reached` : `${u.host}: ${errorText}`);
};
const resends = (url) => {
  if (sent.has(place(url))) throw new Error("that page came from sending something, and opening it again could send it again, such as a second order. Use the site's own links");
};
const back = async () => {
  const { currentIndex, entries } = await here("Page.getNavigationHistory");
  if (currentIndex < 1) throw new Error("there is nothing to go back to");
  resends(entries[currentIndex - 1].url);
  await here("Page.navigateToHistoryEntry", { entryId: entries[currentIndex - 1].id });
};

const actions = {
  read: ({ part }) => read(part),
  open: async ({ url }) => { resends(new URL(url).href); await go(url); await settled(); return read(); },
  back: async () => { await back(); await settled(); return read(); },
  click: async ({ ref }) => {
    const spot = await ask("click", ref);
    if (spot.final) notYours(spot);
    await mouse(spot); await settled(); return { ...await read(), did: `clicked "${spot.label}"` };
  },
  type: async ({ ref, text, submit }) => {
    const x = await ask("focus", ref, !!submit);
    if (x.secret) throw new Error("only the person fills that in: call hand_over");
    if (x.final) notYours(x);
    if (text) await here("Input.insertText", { text });
    else for (const type of ["keyDown", "keyUp"]) await here("Input.dispatchKeyEvent", { type, key: "Backspace", code: "Backspace", windowsVirtualKeyCode: 8 });
    if (submit) await enterKey();
    await settled(); return { ...await read(), did: `${text ? `put "${text.slice(0, 80)}" in` : "cleared"} "${x.label}"` };
  },
  choose: async ({ ref, option }) => { const x = await ask("choose", ref, option); await settled(); return { ...await read(), did: `chose "${option}" for "${x.label}"` }; },
  scroll: async ({ down }) => { await ask("scroll", down !== false); await settled(); return read(); },

  // Only for orchyd itself.
  about: ({ ref, total }) => ask("about", ref, total ?? ""),
  press: async ({ site, button, total }) => { const spot = await ask("press", site, button, total ?? ""); await mouse(spot); await settled(); return read().catch(() => ({})); },
  watch: async ({ on }) => { watch(on); return {}; },
  close: async () => {
    closing = true;
    watch(false);
    const over = new Promise((r) => chrome.once("exit", r));
    cdp("Browser.close").catch(() => {});
    await Promise.race([over, wait(5000)]);
    execFileSync("sync");
    return {};
  },
  // The person's own hands, from the live view. Never noted anywhere.
  input: async (i) => {
    if (!SCREEN) throw new Error("this browser has no screen");
    persons = true;
    if (!hand) {
      hand = spawn("xdotool", ["-"], { env, stdio: ["pipe", "ignore", "ignore"] });
      hand.on("exit", () => { hand = undefined; });
      hand.stdin.on("error", () => {});
    }
    for (const line of act(i)) hand.stdin.write(line + "\n");
    if (i.type === "mouseReleased") setTimeout(unhide, 500);
    return {};
  },
};

// ---- orchyd ----

const toBrowser = cdp("Browser.setDownloadBehavior", { behavior: "deny" })
  .then(() => cdp("Target.setDiscoverTargets", { discover: true }))
  .then(async () => { for (let i = 0; !page && i < 100; i++) await wait(50); });
toBrowser.catch((e) => { console.error(`Chrome: ${e.message}`); process.exit(1); });
await toBrowser;

const ws = new WebSocket(`${ORCHYD.replace(/^http/, "ws")}/runner`);
const send = (frame) => ws.readyState === 1 && ws.send(JSON.stringify(frame));
ws.onopen = () => send({ hello: { runnerVersion: "1" } });
ws.onclose = ws.onerror = () => { chrome.kill(); process.exit(1); };
let last = Promise.resolve(); // one thing at a time, in order
ws.onmessage = ({ data }) => {
  const { browse: b } = JSON.parse(data);
  if (!b) return;
  last = last.then(async () => {
    try {
      if (!["input", "watch", "close"].includes(b.action)) await front();
      const out = await actions[b.action](JSON.parse(Buffer.from(b.json ?? "", "base64").toString() || "null") ?? {});
      send({ browsed: { browseId: b.browseId, json: Buffer.from(JSON.stringify(out)).toString("base64") } });
    } catch (e) {
      send({ browsed: { browseId: b.browseId, error: String(e?.message ?? e).split("\n")[0] } });
    }
  });
};
