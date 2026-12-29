import { For, Show, createEffect, createMemo, createSignal, on, onCleanup, onMount, untrack } from "solid-js";
import { MessageKind } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { pinBottom } from "../lib/pin";
import { agents, runOf } from "../lib/derive";
import { attach, clear, coming, waiting } from "../lib/attach";
import { hold } from "../lib/fresh";
import { replies, replying, replyTo, threadOf } from "../lib/reply";
import { Coming, Sent } from "./Attached";
import { missed, openBrief } from "./Brief";
import { Files } from "./Changes";
import { setOpen } from "./Detail";
import { clock, dayOf, hueOf } from "../lib/look";
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import { nameOf, room, type Kind, type Row } from "../lib/state";
import { setView, setWatching, small } from "../lib/view";

const kindColour: Record<Kind, string> = {
  CHAT: "var(--muted)", ASK: "var(--fg)", QUEUE: "var(--blue)", STEER: "var(--orange)", DIGEST: "var(--muted)", STATUS: "var(--blue)",
  HEARTBEAT: "var(--faint)", EVENT: "var(--muted)", CONSULT: "var(--fg)", FIXED: "var(--green)", BEHIND: "var(--amber)",
  "NEEDS YOU": "var(--lime)", DECIDED: "var(--violet)",
};
// The room opens on what people say, what was decided and asked, and tasks
// moving; status lines, fixes and the like are under All.
const filters: [string, (r: Row) => boolean][] = [
  ["Main", (r) => ["CHAT", "ASK", "QUEUE", "STEER", "DIGEST", "CONSULT", "DECIDED", "NEEDS YOU"].includes(r.kind) || !!r.lead || !!r.main],
  ["All", () => true],
  ["Status", (r) => ["STATUS", "BEHIND"].includes(r.kind)], // heartbeats stay out of Status
  ["Consults", (r) => r.kind === "CONSULT"],
  ["Fixes", (r) => r.kind === "FIXED"],
  ["Decisions", (r) => r.kind === "DECIDED" || r.kind === "NEEDS YOU" || !!r.main],
];

const [filter, setFilter] = createSignal(0);
/** The same choice as a phone's picker. */
export const FilterPick = () => (
  <select class="mpick" aria-label="What to show" onChange={(e) => setFilter(e.currentTarget.selectedIndex)}><For each={filters}>{([label], i) => <option selected={filter() === i()}>{label}</option>}</For></select>
);

// The little markdown agents write: paragraphs, # headings, - bullets with
// indented ones under them, **bold** and `code`. Built as text nodes, so nothing an agent
// writes can become markup.
export function Said(p: { text: string }) {
  const inline = (t: string) => t.split(/(\*\*[^*]+\*\*|`[^`]+`)/).map((x) =>
    x.startsWith("**") && x.length > 4 ? <b>{x.slice(2, -2)}</b> : x.startsWith("`") && x.length > 2 ? <code class="m">{x.slice(1, -1)}</code> : x);
  // A fenced block becomes one piece of code; everything else goes by line.
  const lines = () => p.text.split(/^```.*$/m).flatMap((part, i) =>
    i % 2 ? [`\0${part.replace(/^\n|\n$/g, "")}`] : part.split("\n").map((l) => l.trimEnd()).filter(Boolean));
  return <For each={lines()}>{(l, i) => {
    if (l[0] === "\0") return <pre class="block">{l.slice(1)}</pre>;
    const heading = /^#{1,6}\s+(.*)$/.exec(l);
    if (heading) return <span class="h" classList={{ first: i() === 0 }}>{inline(heading[1])}</span>;
    const bullet = /^(\s*)([-*•]|\d+\.)\s+/.exec(l);
    if (bullet) {
      const under = bullet[1].replace(/\t/g, "  ").length >= 2;
      return <span class="li" classList={{ under }}><span>{/\d/.test(bullet[2]) ? bullet[2] : under ? "◦" : "•"}</span><span>{inline(l.slice(bullet[0].length))}</span></span>;
    }
    return <span class="para" classList={{ first: i() === 0 }}>{inline(l.trim())}</span>;
  }}</For>;
}

// Task moves from before their evidence was kept apart have it in the text;
// what they open with is the part meant for the person.
function opening(text: string) {
  if (text.length <= 280) return text;
  const line = text.split("\n")[0].slice(0, 280);
  const ends = [...line.matchAll(/[.!?](?=\s)/g)];
  return ends.length ? line.slice(0, ends.at(-1)!.index + 1) : `${line.slice(0, line.lastIndexOf(" "))}…`;
}
const talk: Kind[] = ["CHAT", "ASK", "QUEUE", "STEER", "DIGEST", "CONSULT"];

// One row of the room, all of it in view. The evidence behind a task's move is
// the crew's: it stays in the record, and anyone can be asked for it.
export function Entry(p: { r: Row; alone?: boolean }) {
  const said = () => talk.includes(p.r.kind);
  const oneline = () => !said() && !p.r.lead && !p.r.status;
  const Reply = () => <Show when={!p.alone && p.r.id && p.r.kind !== "HEARTBEAT" && !(p.r.main && p.r.re)}><button class="answer" aria-label={`Reply to ${nameOf(room, p.r.actor)}`} title="Reply" onClick={() => { replyTo(p.r); focusComposer(); }}><Arrow /></button></Show>;
  return (
    <div class="x" classList={{ saying: said(), oneline: oneline() }}>
      <Show when={!p.alone && p.r.re}>{(re) => (
        <button class="re" title="Open the thread" onClick={() => setOpen({ thread: threadOf(p.r) })}><Arrow /><Who id={re().actor} /><span>{re().text}</span></button>
      )}</Show>
      <div class="by">
        <Who id={p.r.actor} />
        <Show when={p.r.to}><span class="dim">→</span><Who id={p.r.to!} /></Show>
        <Show when={p.r.lead}><button class="opens" onClick={() => setOpen({ task: p.r.task! })}>{p.r.lead}</button><span class="dim">{p.r.about}</span></Show>
        <Show when={p.r.status}>{(s) => <>
          <span class="m track" classList={{ late: !s().onTrack }}>{s().onTrack ? "on track" : "behind"}</span>
          <Show when={s().eta}><span class="m dim">ready about {clock(s().eta)}</span></Show>
        </>}</Show>
        <Show when={p.r.repeats}><span class="m dim">×{p.r.repeats} since {clock(p.r.since!)}</span></Show>
        <Show when={!oneline()}><Reply /></Show>
      </div>
      <Show when={p.r.status} fallback={<Show when={p.r.text}><div class="msg"><Said text={p.r.lead ? opening(p.r.text) : p.r.text} /></div></Show>}>{(s) => (
        <dl class="status">
          <For each={[["Done", s().done], ["Now", s().doing], ["Next", s().next], ["Why", s().onTrack ? "" : s().why]]}>{([k, v]) => (
            <Show when={v}><dt>{k}</dt><dd><Said text={v} /></dd></Show>
          )}</For>
        </dl>
      )}</Show>
      <Show when={oneline()}><Reply /></Show>
      <Show when={p.r.files}><Sent of={p.r.files!} /></Show>
      <Show when={p.r.changed}><Files of={p.r.changed!} most={6} /></Show>
      <Show when={p.r.link}><Show when={room.tasks[p.r.task ?? ""]?.pr?.url === p.r.link} fallback={<a class="m" href={p.r.link} target="_blank" rel="noreferrer">{p.r.link!.replace("https://", "")} ↗</a>}>
        <button class="m pulls" onClick={() => setOpen({ pull: p.r.task! })}>{p.r.link!.replace("https://github.com/", "").replace("/pull/", "#")}: checks and comments</button></Show></Show>
      <Show when={p.r.replies?.length}>
        <div class="replies"><For each={p.r.replies}>{(x) => <div><Who id={x.actor} /><div class="msg"><Said text={x.text} /></div></div>}</For></div>
      </Show>
      <Show when={!p.alone && p.r.answers}><button class="answers" onClick={() => setOpen({ thread: threadOf(p.r) })}>{replies(p.r.answers!)}</button></Show>
    </div>
  );
}

const Arrow = () => <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M9 7l-5 5 5 5M4 12h10a6 6 0 0 1 6 6v1" /></svg>;

export function Who(p: { id: string }) {
  return <b style={{ color: p.id === "you" ? "var(--fg)" : hueOf(room.members[p.id]) }}>{nameOf(room, p.id)}</b>;
}

const Face = (p: { id: string }) => <span class="tile" aria-hidden="true" style={{ background: p.id === "you" ? "var(--fg-2)" : hueOf(room.members[p.id]) }}>{nameOf(room, p.id)[0]}</span>;

// The room stream: who said it by their face, what isn't plain talk marked at the end in its own colour, filters, consult rows
// that open to their thread, and who is thinking right now.
const PAGE = 100;
export function Stream(p: { quiet?: boolean }) {
  let box!: HTMLDivElement;
  const rows = createMemo(() => room.rows.filter(filters[filter()][1]));
  const thinking = createMemo(() => agents().filter((m) => m.state === MemberState.THINKING));

  // Another room or filter, and anything you say yourself, starts at the newest.
  const pin = pinBottom();
  // Only the latest are drawn, and those before them once you scroll up to the
  // first: a long record is thousands. While you read, what is drawn holds still.
  const [from, setFrom] = createSignal(Infinity);
  const first = () => Math.min(from(), Math.max(0, rows().length - PAGE));
  const drawn = createMemo(() => rows().slice(first()));
  createEffect(on(pin.away, (reading) => setFrom(reading ? untrack(first) : Infinity)));
  const older = () => {
    if (!pin.away() || !first() || box.scrollTop > 400) return;
    const below = box.scrollHeight - box.scrollTop;
    setFrom(first() - Math.min(PAGE, first()));
    box.scrollTop = box.scrollHeight - below;
  };
  const said = createMemo(() => room.rows.filter((r) => r.actor === "you").length); // a memo, or anyone's new row would count
  createEffect(on([() => room.id, filter, said], pin.reset));

  return (
    <section class="pnl roomp" aria-label="Room">
      <div class="filters" role="toolbar" aria-label="Filter the room">
        <span class="lbl" style={{ color: "var(--fg)", "margin-right": "8px" }}>Room</span>
        <For each={filters}>{([label], i) => (
          <button aria-pressed={filter() === i()} onClick={() => setFilter(i())}>{label}</button>
        )}</For>
        <button class="brief" onClick={openBrief} title="What happened since you last looked">Brief me<Show when={missed()}><span class="m count">{missed()}</span></Show></button>
      </div>
      <div class="streambox">
      <div class="stream" ref={(e) => { box = e; pin.box(e); }} onScroll={() => { pin.onScroll(); older(); }} aria-live="polite">
      <div ref={pin.content}>
        <For each={drawn()}>{(r, i) => (<>
          <Show when={dayOf(r.at) !== (i() ? dayOf(drawn()[i() - 1].at) : "Today")}><div class="day-rule"><span>{dayOf(r.at)}</span></div></Show>
          <div class={`srow ${r.kind === "HEARTBEAT" ? "muted" : ""} ${room.loaded && r.seq > room.loadedSeq ? "fresh" : ""}`}>
            <span class="t m">{clock(r.at)}</span>
            <span class="k m" data-kind={r.kind} style={{ color: kindColour[r.kind] }}>{r.kind}</span>
            <Face id={r.actor} />
            <Entry r={r} />
          </div>
        </>)}</For>
        <For each={thinking()}>{(m) => (
          <div class="srow">
            <span class="t m">now</span><span class="k m" style={{ color: hueOf(m) }}>{runOf(m.id)?.writing ? "WRITING" : ""}</span>
            <Face id={m.id} />
            <Show when={runOf(m.id)?.writing} fallback={<span class="x" style={{ color: "var(--fg-3)" }}><b style={{ color: hueOf(m) }}>{m.name}</b> is thinking
              <span class="pulse" style={{ display: "inline-block", width: "6px", height: "6px", "border-radius": "50%", background: hueOf(m), "margin-left": "6px" }} /></span>}>
              <div class="x saying"><div class="by"><b style={{ color: hueOf(m) }}>{m.name}</b></div><div class="msg"><Said text={runOf(m.id)!.writing} /></div></div>
            </Show>
          </div>
        )}</For>
      </div>
      </div>
      <Show when={pin.away()}><button class="newest" onClick={pin.reset}>↓ Newest</button></Show>
      </div>
      <Show when={!p.quiet}><Composer /></Show>
    </section>
  );
}

let input!: HTMLTextAreaElement;
const drafts: Record<string, string> = {}; // what was half written in each room
hold(() => Object.values(drafts).some((x) => x.trim()) || waiting());
/** Puts the person in the box, wherever they are. What they write needs no kind: the Director sorts it. */
export const focusComposer = (text = "") => {
  setWatching("");
  if (!input?.isConnected) setView(small() ? "chat" : "mission"); // the screen you are on has nowhere to write
  // Starting to write to someone keeps what was half written.
  queueMicrotask(() => { input.value = text.startsWith("@") && !input.value.startsWith(text) ? text + input.value.replace(/^@\S+\s*/, "") : text || input.value; input.dispatchEvent(new InputEvent("input", { bubbles: true })); input.focus(); });
};

/** What the person has sent here, the newest first, as they would type it again. */
const sent = () => [...new Set(room.rows.filter((r) => r.actor === "you" && ["CHAT", "ASK", "QUEUE", "STEER"].includes(r.kind)).map((r) => (r.kind === "QUEUE" ? "/queue " : r.kind === "STEER" ? "/steer " : "") + r.text).reverse())];

export function Composer() {
  const [error, setError] = createSignal("");
  const [draft, setDraft] = createSignal("");
  const director = () => agents().find((m) => m.role === Role.DIRECTOR)?.name ?? "The Director";
  const to = () => agents().find((m) => m.id === replying()?.actor);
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

  // As tall as what is in it, up to a few lines. Its row keeps its height while it
  // is measured, or the room above would lose its place at the bottom.
  const fit = () => {
    const row = input.parentElement!;
    row.style.height = `${row.offsetHeight}px`;
    input.style.height = "auto"; input.style.height = `${Math.min(150, input.scrollHeight + 2)}px`;
    row.style.height = "";
  };

  // ↑ goes back through what was sent and ↓ forward again, to what was half
  // written, which `drafts` keeps meanwhile. In the middle of a text they move
  // the cursor, as ever.
  let picker!: HTMLInputElement;
  let back = 0; // how many messages back the box shows; 0 is the person's own draft
  const recall = (e: KeyboardEvent) => {
    const [from, to, end] = [input.selectionStart, input.selectionEnd, input.value.length];
    if (e.shiftKey || e.altKey || e.metaKey || e.ctrlKey || e.isComposing || from !== to || (from !== 0 && !(back && from === end))) return;
    const all = sent(), next = back + (e.key === "ArrowUp" ? 1 : -1);
    if (next < 0 || next > all.length) return;
    e.preventDefault();
    back = next;
    input.value = back ? all[back - 1] : drafts[room.id] ?? "";
    setDraft(input.value); setError(""); fit();
    input.setSelectionRange(input.value.length, input.value.length);
  };
  createEffect(on(() => room.id, (id) => { back = 0; input.value = drafts[id] ?? ""; setDraft(input.value); setError(""); queueMicrotask(fit); }));

  async function submit() {
    const text = input.value.trim(), files = coming();
    if (!text && !files.length) return;
    if (files.some((f) => f.busy)) { setError("One moment: a file is still being added."); return; }
    const attachments = files.filter((f) => f.id).map((f) => f.id);
    if (!text && !attachments.length) return;
    setError("");
    const answers = replying(), re = answers?.id ?? "";
    const [, slash, rest] = /^\/(\w+)\s*([^]*)$/.exec(text) ?? [];
    let res;
    if (slash === "pause") res = await command({ case: "pauseRoom", value: { reason: rest } });
    else if (slash === "resume") res = await command({ case: "resumeRoom", value: {} });
    else if (slash === "queue") res = await command({ case: "sendMessage", value: { kind: MessageKind.QUEUE, text: rest, attachments, replyTo: re } });
    else if (slash === "steer") res = await command({ case: "sendMessage", value: { kind: MessageKind.STEER, text: rest, attachments, replyTo: re } });
    else if (slash) { setError(`/${slash} isn't a command: try /pause, /resume, /queue or /steer`); return; }
    else res = await command({ case: "sendMessage", value: { kind: MessageKind.CHAT, text, attachments, replyTo: re } });
    if (!res.ok) { setError(res.message); return; }
    if (slash !== "pause" && slash !== "resume") { clear(); if (replying() === answers) replyTo(); }
    if (!back) drafts[room.id] = ""; // one sent again leaves what was half written
    back = 0; input.value = drafts[room.id] ?? ""; setDraft(input.value); fit();
  }

  // Files can be dropped anywhere on the room.
  const [over, setOver] = createSignal(false);
  const holds = (e: DragEvent) => [...e.dataTransfer?.types ?? []].includes("Files");
  let form!: HTMLFormElement;
  onMount(() => {
    const box = form.closest<HTMLElement>(".roomp") ?? form;
    const on: [string, (e: DragEvent) => void][] = [
      ["dragover", (e) => { if (holds(e)) { e.preventDefault(); setOver(true); } }],
      ["dragleave", (e) => { if (!box.contains(e.relatedTarget as Node)) setOver(false); }],
      ["drop", (e) => { if (holds(e)) { e.preventDefault(); setOver(false); attach([...e.dataTransfer!.files]); input.focus(); } }],
    ];
    on.forEach(([k, f]) => box.addEventListener(k, f as EventListener));
    onCleanup(() => on.forEach(([k, f]) => box.removeEventListener(k, f as EventListener)));
  });

  return (
    <form class="composer" ref={form} classList={{ over: over() }} onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <Show when={replying()}>{(r) => (
        <div class="re answering"><Arrow /><span>Replying to <Who id={r().actor} /></span><span class="dim">{r().text || r().lead}</span><button type="button" aria-label="Don't reply to it" onClick={() => { replyTo(); input.focus(); }}>×</button></div>
      )}</Show>
      <Coming />
      <div class="composer-row">
        <button type="button" class="chip clip" aria-label="Attach files" title="Attach pictures or files. You can paste or drop them here too." onClick={() => picker.click()}><svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 11.5l-8.2 8.2a5 5 0 0 1-7.1-7.1l8.5-8.5a3.3 3.3 0 0 1 4.7 4.7l-8.4 8.4a1.7 1.7 0 0 1-2.4-2.4l7.7-7.7" /></svg></button>
        <input ref={picker} type="file" multiple hidden aria-hidden="true" tabindex="-1" onChange={(e) => { attach([...e.currentTarget.files ?? []]); e.currentTarget.value = ""; input.focus(); }} />
        <label for="composer" class="sr">Message the room</label>
        <textarea id="composer" ref={input} rows="1" autocomplete="off" placeholder={small() ? "Message the room" : "@agent, /command, or plain words"}
          onInput={(e) => { back = 0; setDraft(drafts[room.id] = e.currentTarget.value); setError(""); fit(); }}
          onPaste={(e) => { const files = [...e.clipboardData?.files ?? []]; if (files.length) { e.preventDefault(); attach(files); } }}
          onKeyDown={(e) => {
            if (e.key === "Escape" && replying()) { e.stopPropagation(); replyTo(); }
            // On a phone Return starts a line, as in its own messages; the button sends.
            if (e.key === "Enter" && !e.shiftKey && !e.isComposing && !small()) { e.preventDefault(); submit(); }
            if (e.key === "ArrowUp" || e.key === "ArrowDown") recall(e);
            if (e.key === "Tab" && suggestions().length) { e.preventDefault(); complete(suggestions()[0].name); }
          }} />
        <button class="chip send" type="submit" aria-label="Send" onMouseDown={(e) => e.preventDefault()}><span>Send</span> <kbd>↵</kbd></button>
      </div>
      <div class="hint">
        <Show when={error()} fallback={
          <Show when={suggestions().length} fallback={<span class="roomy">{to() ? `${to()!.name} answers in the thread.` : `${director()} works out if it's a question, new work or a change.`} @mention someone else to write to them.</span>}>
            <span class="mentions">
              <For each={suggestions()}>{(m) => <button type="button" onClick={() => complete(m.name)} style={{ color: hueOf(m) }}>@{m.name.toLowerCase()}</button>}</For>
            </span>
            <span class="roomy">Tab completes</span>
          </Show>
        }><span class="err" role="alert">{error()}</span></Show>
      </div>
    </form>
  );
}
