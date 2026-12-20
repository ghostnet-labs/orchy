import { For, Show, createEffect, createSignal, on, onCleanup } from "solid-js";
import { ApprovalAnswer, HandoverReason } from "../gen/orchy/v1/events_pb";
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { waiting } from "../lib/derive";
import { hueOf } from "../lib/look";
import { answerCard, phone } from "../lib/phone";
import { looking, room } from "../lib/state";
import { NeedsYou } from "./Right";
import { setView } from "../lib/view";

const operator = () => room.order.map((id) => room.members[id]).find((m) => m && !m.left && m.role === Role.OPERATOR);
/** Whether the room on screen has a browser. */
export const hasBrowser = () => !!operator();
/** Whether the person has it, or is asked to take it. */
export const browserWaits = () => room.held.on;

const asked: Record<number, string> = {
  [HandoverReason.SIGN_IN]: "sign in", [HandoverReason.CAPTCHA]: "show you're a person", [HandoverReason.ONE_TIME_CODE]: "enter the code you were sent", [HandoverReason.PAYMENT]: "enter your payment details",
};

// The room's browser, live: the person sees its whole window, takes it over with
// its tabs, address bar and menus, and hands it back. What they type goes
// straight to it.
export default function BrowserView() {
  const [shot, setShot] = createSignal("");
  const [wrong, setWrong] = createSignal("");
  const [starting, setStarting] = createSignal(false);
  let ws: WebSocket | undefined, stage!: HTMLDivElement, image!: HTMLImageElement;
  const away = () => !!phone()?.here; // on the phone
  const mine = () => room.held.on && !away() && !looking();
  const send = (x: object) => ws?.readyState === 1 && ws.send(JSON.stringify(x));

  createEffect(on(() => room.id, (id) => {
    let over = false, url = "";
    const open = () => {
      ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/browser?room=${encodeURIComponent(id)}`);
      ws.binaryType = "blob";
      ws.onmessage = ({ data }) => {
        if (typeof data === "string") { const m = JSON.parse(data); setStarting(false); setWrong(m.error ?? ""); return; }
        const next = URL.createObjectURL(new Blob([data], { type: "image/jpeg" }));
        setShot(next);
        if (url) URL.revokeObjectURL(url);
        url = next;
      };
      ws.onclose = () => { if (!over) setTimeout(() => !over && open(), 2000); };
    };
    open();
    onCleanup(() => { over = true; ws?.close(); if (url) URL.revokeObjectURL(url); setShot(""); setWrong(""); });
  }));
  // Taking it over starts it, if it isn't running.
  createEffect(on(mine, (is) => { if (is) { setStarting(!shot()); setTimeout(() => send({ start: true }), 300); stage?.focus(); } }));

  async function take() {
    const r = await command({ case: "takeBrowser", value: {} });
    setWrong(r.ok ? "" : r.message);
  }
  async function back() {
    const card = waiting().find((a) => a.id.startsWith("browser:"));
    if (card) setWrong(await answerCard(room.id, card.id, ApprovalAnswer.APPROVE, 0));
    else { const r = await command({ case: "handBackBrowser", value: {} }); setWrong(r.ok ? "" : r.message); }
  }

  // ---- The person's hands ----
  const mods = (e: MouseEvent | KeyboardEvent) => (e.altKey ? 1 : 0) | (e.ctrlKey || e.metaKey ? 2 : 0) | (e.shiftKey ? 8 : 0); // ⌘ is Ctrl on the Linux inside
  const spot = (e: MouseEvent) => {
    const r = image.getBoundingClientRect();
    return { x: Math.round(((e.clientX - r.left) / r.width) * image.naturalWidth), y: Math.round(((e.clientY - r.top) / r.height) * image.naturalHeight), modifiers: mods(e) };
  };
  const button = (e: MouseEvent) => ["left", "middle", "right"][e.button] ?? "left";
  let moved = 0;
  const move = (e: PointerEvent) => { if (mine() && shot() && e.timeStamp - moved > 40) { moved = e.timeStamp; send({ type: "mouseMoved", ...spot(e) }); } };
  const press = (type: string) => (e: PointerEvent) => {
    if (!mine() || !shot()) return;
    e.preventDefault(); stage.focus();
    if (type === "mousePressed") image.setPointerCapture(e.pointerId);
    send({ type, ...spot(e), button: button(e) });
  };
  let dx = 0, dy = 0; // what is left of a wheel's click
  const wheel = (e: WheelEvent) => {
    if (!mine() || !shot()) return;
    e.preventDefault();
    const by = e.deltaMode ? 1 : 50;
    dx += e.deltaX / by; dy += e.deltaY / by;
    const x = Math.trunc(dx), y = Math.trunc(dy);
    dx -= x; dy -= y;
    if (x || y) send({ type: "mouseWheel", ...spot(e), dx: x, dy: y });
  };
  const key = (e: KeyboardEvent) => {
    if (!mine() || e.key === "F6" || ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "v") || ["Meta", "Shift", "Control", "Alt"].includes(e.key)) return; // a paste comes as text
    e.preventDefault(); e.stopPropagation();
    send({ type: "key", key: e.key, modifiers: mods(e) });
  };
  const paste = (e: ClipboardEvent) => {
    const text = e.clipboardData?.getData("text/plain");
    if (mine() && text && document.activeElement === stage) { e.preventDefault(); send({ text }); }
  };
  // Filling the display also lets Chrome pass on keys it keeps for itself, such as ⌘W.
  const fill = async () => {
    await stage.requestFullscreen().catch(() => {});
    (navigator as { keyboard?: { lock?: () => Promise<void> } }).keyboard?.lock?.().catch(() => {});
    stage.focus();
  };
  document.addEventListener("paste", paste);
  onCleanup(() => document.removeEventListener("paste", paste));

  const who = () => operator()?.name ?? "The Operator";
  const status = () => room.held.on
    ? { dot: "var(--lime)", text: room.held.reason in asked ? `Yours, to ${asked[room.held.reason]}${room.held.site ? ` at ${room.held.site}` : ""}` : "Yours" }
    : !shot() ? { dot: "var(--muted)", text: "Not running" }
    : operator()?.state === MemberState.THINKING ? { dot: hueOf(operator()), text: `${who()} is using it` } : { dot: "var(--muted)", text: "Nobody is using it" };

  return (
    <main class="webview">
      <section class="pnl webstage" aria-label="The room's browser" classList={{ mine: mine() }}>
        <header class="webbar">
          <span class="webdot" style={{ background: status().dot }} /><strong>{status().text}</strong>
          <Show when={shot() && document.fullscreenEnabled}><button class="chip" onClick={fill}>Full screen</button></Show>
          <Show when={!away() && !looking()}>
            <Show when={room.held.on} fallback={<button class="chip" onClick={take}>Take over</button>}>
              <button class="approve small" onClick={back}>Hand back to {who()}</button>
            </Show>
          </Show>
        </header>
        <div class="screen" ref={stage} tabindex={mine() ? 0 : -1} role={mine() ? "application" : "img"} aria-label={mine() ? "The browser. Press F6 to leave it." : "What the browser shows"}
          onKeyDown={key}>
          <Show when={shot()} fallback={
            <p class="webempty">{starting() ? "Starting the browser. It takes about ten seconds." : room.settings?.sites.length ? `It starts when ${who()} needs it, or when you take over.` : "No website is allowed yet. Add one on the right, and the browser can open it."}</p>
          }>
            <img ref={image} src={shot()} alt="" draggable={false} onPointerMove={move} onPointerDown={press("mousePressed")} onPointerUp={press("mouseReleased")} onWheel={wheel} onContextMenu={(e) => mine() && e.preventDefault()} />
          </Show>
        </div>
        <footer class="hintline">
          <Show when={wrong()} fallback={mine()
            ? "It's a whole Chrome: use its tabs, address bar and menus. Only the websites on the list open. Pasting works. Nothing you do is recorded, and no agent sees it until you hand it back. F6 leaves it."
            : away() ? "You can watch from here. Taking over is done on the Mac orchy runs on." : "You're watching. Nothing is ordered, paid or sent without your card."}>
            <span class="fielderr" role="alert">{wrong()}</span>
          </Show>
        </footer>
      </section>
      <aside class="webside">
        <NeedsYou />
        <Sites />
      </aside>
    </main>
  );
}

// The websites this room's browser may open, changed in place.
function Sites() {
  const [wrong, setWrong] = createSignal("");
  let site!: HTMLInputElement;
  const set = async (sites: string[]) => {
    const s = room.settingsMsg;
    if (!s) return false;
    const r = await command({ case: "updateRoomSettings", value: { settings: { ...s, sites } } });
    setWrong(r.ok ? "" : r.message);
    return r.ok;
  };
  const add = async (e: Event) => {
    e.preventDefault();
    const name = site.value.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, "");
    if (name && (room.settings!.sites.includes(name) || await set([...room.settings!.sites, name]))) site.value = "";
  };
  return (
    <section class="pnl card" aria-label="Allowed websites">
      <span class="lbl" style={{ color: "var(--fg)" }}>Websites it may open</span>
      <ul class="sites"><For each={room.settings?.sites ?? []}>{(s) => (
        <li><span class="m">{s}</span><button class="chip" aria-label={`Stop allowing ${s}`} onClick={() => set(room.settings!.sites.filter((x) => x !== s))}>Remove</button></li>
      )}</For></ul>
      <form class="address" onSubmit={add}><input ref={site} class="m" aria-label="Another website" placeholder="example.com" autocomplete="off" spellcheck={false} /><button class="chip">Allow</button></form>
      <Show when={wrong()}><span class="fielderr" role="alert">{wrong()}</span></Show>
      <p class="hintline" style={{ margin: 0 }}>Names under each are included. It can reach nothing else, so a page that needs another site may look broken until you allow that too. Sign-ins stay in this room's own VM. Some shops, such as Smith's, refuse automated browsers, and allowing more sites won't change that. Check that a site's terms allow automated use.</p>
    </section>
  );
}

/** Opens the browser, from a card about it. */
export const OpenBrowser = () => <button class="chip" onClick={() => setView("web")}>Open the browser</button>;
