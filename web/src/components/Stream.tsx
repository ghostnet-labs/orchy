import { For, Show, createEffect, createMemo, createSignal, on } from "solid-js";
import { MessageKind } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { pinBottom } from "../lib/pin";
import { agents } from "../lib/derive";
import { clock, hueOf } from "../lib/look";
import { MemberState } from "../gen/orchy/v1/common_pb";
import { nameOf, room, type Kind, type Row } from "../lib/state";

const kindColour: Record<Kind, string> = {
  CHAT: "#838A95", ASK: "#E6E8EB", QUEUE: "#5CC8FF", STEER: "#FF8A4C", DIGEST: "#838A95", STATUS: "#5CC8FF",
  HEARTBEAT: "#5E6570", EVENT: "#838A95", CONSULT: "#E6E8EB", FIXED: "#4CE0B3", BEHIND: "#FFB224",
  "NEEDS YOU": "#D4FF3F", DECIDED: "#B79CFF",
};
const filters: [string, (r: Row) => boolean][] = [
  ["All", () => true],
  ["Chat", (r) => ["CHAT", "ASK", "QUEUE", "STEER", "DIGEST"].includes(r.kind)],
  ["Status", (r) => ["STATUS", "BEHIND"].includes(r.kind)], // heartbeats stay out of Status
  ["Consults", (r) => r.kind === "CONSULT"],
  ["Fixes", (r) => r.kind === "FIXED"],
  ["Decisions", (r) => r.kind === "DECIDED" || r.kind === "NEEDS YOU"],
];

// The little markdown agents write: paragraphs, - bullets, **bold** and `code`.
// Built as text nodes, so nothing an agent writes can become markup.
function Said(p: { text: string }) {
  const inline = (t: string) => t.split(/(\*\*[^*]+\*\*|`[^`]+`)/).map((x) =>
    x.startsWith("**") && x.length > 4 ? <b>{x.slice(2, -2)}</b> : x.startsWith("`") && x.length > 2 ? <code class="m">{x.slice(1, -1)}</code> : x);
  // A fenced block becomes one piece of code; everything else goes by line.
  const lines = () => p.text.split(/^```.*$/m).flatMap((part, i) =>
    i % 2 ? [`\0${part.replace(/^\n|\n$/g, "")}`] : part.split("\n").map((l) => l.trim()).filter(Boolean));
  return <For each={lines()}>{(l, i) => {
    if (l[0] === "\0") return <pre class="block">{l.slice(1)}</pre>;
    const bullet = /^([-*•]|\d+\.)\s+/.exec(l);
    if (bullet) return <span class="li"><span>{/\d/.test(bullet[1]) ? bullet[1] : "•"}</span><span>{inline(l.slice(bullet[0].length))}</span></span>;
    return <span class="para" classList={{ first: i() === 0 }}>{inline(l)}</span>;
  }}</For>;
}

// The part of a long text worth reading first: as many of its opening sentences
// as fit, or the start of one that doesn't. The rest is one click away.
function brief(text: string, max: number) {
  const t = text.trim();
  if (t.length <= max && t.split("\n").length <= 8) return { head: t, cut: false };
  const line = t.split("\n")[0];
  if (line.length <= max) return { head: line, cut: true };
  const ends = [...line.slice(0, max).matchAll(/[.!?](?=\s)/g)];
  if (ends.length) return { head: line.slice(0, ends.at(-1)!.index + 1), cut: true };
  return { head: `${line.slice(0, line.lastIndexOf(" ", max))}…`, cut: true };
}
const talk: Kind[] = ["CHAT", "ASK", "QUEUE", "STEER", "DIGEST", "CONSULT"];

// One row of the room. What someone says gets room to be read; what happened is
// a line, with the evidence behind "more".
function Entry(p: { r: Row }) {
  const [open, setOpen] = createSignal(false);
  const said = () => talk.includes(p.r.kind);
  const short = () => brief(p.r.text, said() ? 320 : 200);
  const more = () => short().cut || !!p.r.detail || !!p.r.replies?.length;
  const label = () => (open() ? "less" : p.r.replies?.length ? `${p.r.replies.length} ${p.r.replies.length === 1 ? "reply" : "replies"}` : "more");
  return (
    <div class="x" classList={{ saying: said(), oneline: !said() && !p.r.lead && !p.r.status }}>
      <div class="by">
        <Who id={p.r.actor} />
        <Show when={p.r.to}><span class="dim">→</span><Who id={p.r.to!} /></Show>
        <Show when={p.r.lead}><span>{p.r.lead}</span><span class="dim about">{p.r.about}</span></Show>
        <Show when={p.r.status}>{(s) => <>
          <span class="m track" classList={{ late: !s().onTrack }}>{s().onTrack ? "on track" : "behind"}</span>
          <Show when={s().eta}><span class="m dim">ready about {clock(s().eta)}</span></Show>
        </>}</Show>
        <Show when={p.r.repeats}><span class="m dim">×{p.r.repeats} since {clock(p.r.since!)}</span></Show>
      </div>
      <Show when={p.r.status} fallback={<Show when={p.r.text}><div class="msg"><Said text={open() ? p.r.text : short().head} /></div></Show>}>{(s) => (
        <dl class="status">
          <For each={[["Done", s().done], ["Now", s().doing], ["Next", s().next], ["Why", s().onTrack ? "" : s().why]]}>{([k, v]) => (
            <Show when={v}><dt>{k}</dt><dd>{open() ? v : brief(v, 130).head}</dd></Show>
          )}</For>
        </dl>
      )}</Show>
      <Show when={p.r.link}><a class="m" href={p.r.link} target="_blank" rel="noreferrer">{p.r.link!.replace("https://", "")} ↗</a></Show>
      <Show when={open() && p.r.detail}><div class="detail"><Said text={p.r.detail!} /></div></Show>
      <Show when={open() && p.r.replies?.length}>
        <div class="replies"><For each={p.r.replies}>{(x) => <div><Who id={x.actor} /> <Said text={x.text} /></div>}</For></div>
      </Show>
      <Show when={p.r.status ? [p.r.status.done, p.r.status.doing, p.r.status.next, p.r.status.why].some((v) => brief(v, 130).cut) : more()}>
        <button class="expand" aria-expanded={open()} onClick={() => setOpen(!open())}>{label()}</button>
      </Show>
    </div>
  );
}

function Who(p: { id: string }) {
  return <b style={{ color: p.id === "you" ? "#E6E8EB" : hueOf(room.members[p.id]) }}>{nameOf(room, p.id)}</b>;
}

// The room stream: every message kind in its own colour, filters, consult rows
// that open to their thread, and who is thinking right now.
export function Stream() {
  const [filter, setFilter] = createSignal(0);
  const rows = createMemo(() => room.rows.filter(filters[filter()][1]));
  const thinking = createMemo(() => agents().filter((m) => m.state === MemberState.THINKING));

  // Another room or filter, and anything you say yourself, starts at the newest.
  const pin = pinBottom();
  createEffect(on([() => room.id, filter, () => room.rows.filter((r) => r.actor === "you").length], pin.reset));

  return (
    <section class="pnl roomp" aria-label="Room">
      <div class="filters" role="toolbar" aria-label="Filter the room">
        <span class="lbl" style={{ color: "var(--fg)", "margin-right": "8px" }}>Room</span>
        <For each={filters}>{([label], i) => (
          <button aria-pressed={filter() === i()} onClick={() => setFilter(i())}>{label}</button>
        )}</For>
      </div>
      <div class="streambox">
      <div class="stream" ref={pin.box} onScroll={pin.onScroll} aria-live="polite">
      <div ref={pin.content}>
        <For each={rows()}>{(r) => (
          <div class={`srow ${r.kind === "HEARTBEAT" ? "muted" : ""} ${room.loaded && r.seq > room.loadedSeq ? "fresh" : ""}`}>
            <span class="t m">{clock(r.at)}</span>
            <span class="k m" style={{ color: kindColour[r.kind] }}>{r.kind}</span>
            <Entry r={r} />
          </div>
        )}</For>
        <For each={thinking()}>{(m) => (
          <div class="srow">
            <span class="t m">now</span><span class="k m" style={{ color: hueOf(m) }}>TYPING</span>
            <span class="x" style={{ color: "var(--fg-3)" }}><b style={{ color: hueOf(m) }}>{m.name}</b> is thinking
              <span class="pulse" style={{ display: "inline-block", width: "6px", height: "6px", "border-radius": "50%", background: hueOf(m), "margin-left": "6px" }} /></span>
          </div>
        )}</For>
      </div>
      </div>
      <Show when={pin.away()}><button class="newest" onClick={pin.reset}>↓ Newest</button></Show>
      </div>
      <Composer />
    </section>
  );
}

const modes: { kind: MessageKind; label: string; hint: string }[] = [
  { kind: MessageKind.ASK, label: "Ask", hint: "A question or chat. Morgan answers unless you @mention someone; the work doesn't change." },
  { kind: MessageKind.QUEUE, label: "Queue", hint: "New work for the Queue; Morgan replies with its place in line." },
  { kind: MessageKind.STEER, label: "Steer", hint: "About the active task; the agent takes it at its next safe point." },
];

export const [mode, setMode] = createSignal(0);
let input!: HTMLInputElement;
export const focusComposer = (text = "", m?: number) => {
  if (m !== undefined) setMode(m);
  input.value = text; input.focus();
};

function Composer() {
  const [error, setError] = createSignal("");
  const [draft, setDraft] = createSignal("");
  const partial = () => /(?:^|\s)@(\w*)$/.exec(draft())?.[1];
  const suggestions = () => {
    const p = partial();
    if (p === undefined) return [];
    return agents().filter((m) => m.name.toLowerCase().startsWith(p.toLowerCase())).slice(0, 5);
  };
  const complete = (name: string) => {
    input.value = draft().replace(/@(\w*)$/, `@${name.toLowerCase()} `);
    setDraft(input.value); input.focus();
  };

  async function submit() {
    const text = input.value.trim();
    if (!text) return;
    setError("");
    const [, slash, rest] = /^\/(\w+)\s*(.*)$/.exec(text) ?? [];
    let res;
    if (slash === "pause") res = await command({ case: "pauseRoom", value: { reason: rest } });
    else if (slash === "resume") res = await command({ case: "resumeRoom", value: {} });
    else if (slash === "queue") res = await command({ case: "sendMessage", value: { kind: MessageKind.QUEUE, text: rest } });
    else if (slash === "steer") res = await command({ case: "sendMessage", value: { kind: MessageKind.STEER, text: rest } });
    else if (slash) { setError(`/${slash} isn't a command: try /pause, /resume, /queue or /steer`); return; }
    else res = await command({ case: "sendMessage", value: { kind: modes[mode()].kind, text } });
    if (!res.ok) { setError(res.message); return; }
    input.value = ""; setDraft("");
  }

  return (
    <form class="composer" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <div class="composer-row">
        <div class="modes m" role="radiogroup" aria-label="Message kind">
          <For each={modes}>{(m, i) => (
            <button type="button" role="radio" aria-pressed={mode() === i()} aria-checked={mode() === i()} onClick={() => setMode(i())}>{m.label}</button>
          )}</For>
        </div>
        <label for="composer" class="sr">Message the room</label>
        <input id="composer" ref={input} autocomplete="off" placeholder="@agent, /command, or plain words"
          onInput={(e) => setDraft(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); submit(); }
            if (e.key === "Tab" && suggestions().length) { e.preventDefault(); complete(suggestions()[0].name); }
          }} />
        <button class="chip" type="submit">Send <kbd>⌘↵</kbd></button>
      </div>
      <div class="hint">
        <Show when={error()} fallback={
          <Show when={suggestions().length} fallback={<span>{modes[mode()].hint}</span>}>
            <span class="mentions">
              <For each={suggestions()}>{(m) => <button type="button" onClick={() => complete(m.name)} style={{ color: hueOf(m) }}>@{m.name.toLowerCase()}</button>}</For>
            </span>
            <span>Tab completes</span>
          </Show>
        }><span class="err" role="alert">{error()}</span></Show>
      </div>
    </form>
  );
}
