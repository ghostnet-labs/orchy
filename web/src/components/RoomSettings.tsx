import { For, Show, createEffect, createSignal, on, onCleanup } from "solid-js";
import { Isolation } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { agents } from "../lib/derive";
import { room, type Settings } from "../lib/state";
import { PutAway } from "./Archive";
import { RepoPick, type Repo } from "./RepoPick";
import { Cell, Sect } from "./Sect";
import { hold, holdHere } from "../lib/fresh";
import { tell } from "../lib/toast";
import { setView, small } from "../lib/view";

// Until a room's first task, it can be given another repository.
function OtherRepo() {
  const [to, setTo] = createSignal<Repo>();
  const [msg, setMsg] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const give = async (e: Event) => {
    e.preventDefault();
    setBusy(true); setMsg("");
    const r = await command({ case: "setRepo", value: { repo: { url: to()!.url, baseBranch: to()!.branch } } });
    setBusy(false);
    if (r.ok) tell(`${room.name} works on ${to()!.name || to()!.url} now`);
    setMsg(r.ok ? "Changed." : r.message);
  };
  return (
    <div class="cell wide">
      <span class="cname">{room.repo ? "Another repository" : "Give it a repository"}</span>
      <form class="newroom repoform" onSubmit={give}>
        <RepoPick pick={setTo} />
        <button class="approve small" disabled={busy() || !to()?.url}>{busy() ? "Changing it…" : "Change it"}</button>
      </form>
      <span class="hintline">Possible until its first task. <Show when={msg()}><span class={msg() === "Changed." ? "okmsg" : "fielderr"} role="status">{msg()}</span></Show></span>
    </div>
  );
}

// PLAN's Default numbers.
const defaults: Settings = {
  dailyCap: 20, heartbeatMinutes: 15, activeGoalLimit: 1, hopLimit: 8, fixAttempts: 3, peerConsults: 2,
  consultTokens: 50_000, taskBudgetFactor: 1.5, needsYouReminderMinutes: 30, summaryAfterMessages: 30, summaryAfterTokens: 20_000,
  registries: [], digestHour: 0, helpers: 2, sites: [],
};

type Field = { key: Exclude<keyof Settings, "registries" | "sites">; label: string; unit: string; step: number; min: number; max: number; help: string; choices?: [number, string][] };
const hours: [number, string][] = [[0, "Off"], ...Array.from({ length: 24 }, (_, i): [number, string] => [i + 1, i === 23 ? "Midnight" : `${String(i + 1).padStart(2, "0")}:00`])];
const groups: { title: string; about: string; half?: boolean; fields: Field[] }[] = [
  { title: "Money", about: "What it may spend before it stops.", half: true, fields: [
    { key: "dailyCap", label: "Daily cap", unit: "dollars", step: 1, min: 0, max: 1000, help: "When today's spend reaches this, the room stops and asks you." },
    { key: "taskBudgetFactor", label: "A task may use", unit: "× its estimate", step: 0.1, min: 1, max: 5, help: "Past this it stops and is planned again." },
  ] },
  { title: "When you hear from it", about: "Nothing is ever approved for you.", half: true, fields: [
    { key: "needsYouReminderMinutes", label: "Remind me of a decision after", unit: "minutes", step: 5, min: 1, max: 1440, help: "Once for each decision that waits." },
    { key: "digestHour", label: "Daily summary", unit: "", step: 1, min: 0, max: 24, choices: hours, help: "The Director sums up the day, if anything happened." },
    { key: "heartbeatMinutes", label: "A sign of life every", unit: "minutes", step: 1, min: 1, max: 1440, help: "From an agent at work with nothing new to say." },
  ] },
  { title: "How the crew works", about: "How much they do side by side, and how long they try before asking.", fields: [
    { key: "helpers", label: "Helpers", unit: "at once", step: 1, min: 0, max: 4, help: "Join in when three or more tasks can be done apart. Faster, and spends faster. Linux rooms only." },
    { key: "fixAttempts", label: "Tries at a fix", unit: "per problem", step: 1, min: 1, max: 10, help: "Then they ask another agent." },
    { key: "peerConsults", label: "Second opinions", unit: "per problem", step: 1, min: 0, max: 10, help: "From another agent, before it goes to you." },
    { key: "consultTokens", label: "Size of a second opinion", unit: "tokens", step: 5000, min: 0, max: 1_000_000, help: "The most that one may use." },
    { key: "hopLimit", label: "Replies going nowhere", unit: "in a row", step: 1, min: 1, max: 50, help: "Between agents, with no progress. Then the Director steps in." },
  ] },
  { title: "Memory", about: "Agents see the last 30 messages in full, and a summary of what came before.", half: true, fields: [
    { key: "summaryAfterMessages", label: "Sum up after", unit: "messages", step: 5, min: 5, max: 500, help: "Older ones, not summed up yet. Opus writes it." },
    { key: "summaryAfterTokens", label: "Or after", unit: "tokens", step: 1000, min: 1000, max: 500_000, help: "Whichever comes first." },
  ] },
];

// What each kind of package comes from. The VM reaches these hosts and no others.
const registries: [string, string[]][] = [
  ["npm", ["registry.npmjs.org"]],
  ["Go", ["proxy.golang.org", "sum.golang.org"]],
  ["PyPI", ["pypi.org", "files.pythonhosted.org"]],
  ["crates.io", ["index.crates.io", "static.crates.io"]],
  ["RubyGems", ["rubygems.org", "index.rubygems.org"]],
];

// What was changed and not saved when the page was left, for coming back to.
let unsaved: { room: string; form: Settings } | null = null;
hold(() => unsaved !== null);

// What holds for the room on screen. Models, effort and context limits are per
// member, in Crew; what holds for every room is in OrchySettings.tsx.
export default function RoomSettings() {
  const [form, setForm] = createSignal<Settings>({ ...defaults });
  const [msg, setMsg] = createSignal<{ ok: boolean; text: string } | null>(null);
  // Load the room's settings, and again when another room is shown.
  createEffect(on(() => room.settings, () => {
    if (unsaved?.room === room.id) { setForm(unsaved.form); unsaved = null; } else if (room.settings) setForm({ ...room.settings });
  }));
  onCleanup(() => { if (room.settings && dirty()) { unsaved = { room: shown, form: form() }; if (small()) tell("Not saved yet, but kept for you"); } });
  let shown = room.id;
  createEffect(() => { shown = room.id; });
  createEffect(on(() => room.id, () => setMsg(null)));
  const dirty = () => JSON.stringify(form()) !== JSON.stringify(room.settings);
  holdHere(() => !!room.settings && dirty());
  const put = (key: Field["key"], v: number) => { setForm({ ...form(), [key]: v }); setMsg(null); };
  const named = (f: Field, v: number) => f.choices?.find(([n]) => n === v)?.[1].toLowerCase() ?? v.toLocaleString("en-US");
  // What a value was before a change that isn't saved, or what it usually is.
  const aside = (f: Field) => {
    const was = room.settings?.[f.key], now = form()[f.key];
    return was !== undefined && now !== was ? `was ${named(f, was)}` : now !== defaults[f.key] ? `usually ${named(f, defaults[f.key])}` : "";
  };

  async function save() {
    const f = form();
    const res = await command({ case: "updateRoomSettings", value: { settings: {
      dailyCap: { micros: BigInt(Math.round(f.dailyCap * 1e6)) }, heartbeatMinutes: f.heartbeatMinutes, activeGoalLimit: f.activeGoalLimit,
      hopLimit: f.hopLimit, fixAttempts: f.fixAttempts, peerConsults: f.peerConsults, consultTokens: BigInt(f.consultTokens),
      taskBudgetFactor: f.taskBudgetFactor, needsYouReminderMinutes: f.needsYouReminderMinutes,
      summaryAfterMessages: f.summaryAfterMessages, summaryAfterTokens: BigInt(f.summaryAfterTokens),
      registries: f.registries, digestHour: f.digestHour, helpers: f.helpers, sites: f.sites,
    } } });
    setMsg({ ok: res.ok, text: res.ok ? "Saved. The crew works to these from now on." : res.message });
  }

  const allow = (hosts: string[], on: boolean) => {
    const rest = form().registries.filter((h) => !hosts.includes(h));
    setForm({ ...form(), registries: on ? [...rest, ...hosts] : rest });
    setMsg(null);
  };
  const others = () => form().registries.filter((h) => !registries.some(([, hosts]) => hosts.includes(h)));

  return (
    <div class="page setpage" data-knows>
      <header class="page-head">
        <div>
          <h1>Room settings · {room.name}</h1>
          <p>Only for this room.</p>
        </div>
        <div style={{ display: "flex", gap: "6px", "align-items": "center" }}>
          <Show when={msg()}><span class={msg()!.ok ? "okmsg" : "fielderr"} role={msg()!.ok ? "status" : "alert"}>{msg()!.text}</span></Show>
          <button class="chip" onClick={() => { setForm({ ...defaults, registries: form().registries, sites: form().sites }); setMsg(null); }}>Use the defaults</button>
          <button class="approve small" disabled={!dirty()} onClick={save}>Save</button>
        </div>
      </header>
      <Sect title="This room" about="What it works on, where, and who does the work.">
        <Cell label="Repository"><b class="m">{room.repo || "None"}</b></Cell>
        <Show when={room.repo}><Cell label="Finished work goes to"><b class="m">{room.branch || "—"}</b></Cell></Show>
        <Cell label="Work happens in"><b>{room.isolation === Isolation.MACOS_VM ? "A macOS VM" : room.isolation === Isolation.LINUX_VM ? "A Linux VM" : "—"}</b></Cell>
        <Cell label="Crew" help={<button class="linkbtn" onClick={() => setView("crew")}>Change their models and effort</button>}><b>{agents().map((m) => m.name).join(", ")}</b></Cell>
        <Show when={!room.taskOrder.length}><OtherRepo /></Show>
      </Sect>
      <For each={groups}>{(g) => (
        <Sect title={g.title} about={g.about} half={g.half}>
          <For each={g.fields}>{(f) => (
            <Cell field label={f.label} note={aside(f)} help={f.help}>
              <Show when={f.choices} fallback={
                <input type="number" inputmode={f.step < 1 ? "decimal" : "numeric"} step={f.step} min={f.min} max={f.max} value={form()[f.key]} onInput={(e) => put(f.key, Number(e.currentTarget.value))} />}>
                <select onChange={(e) => put(f.key, Number(e.currentTarget.value))}><For each={f.choices}>{([v, name]) => <option value={v} selected={v === form()[f.key]}>{name}</option>}</For></select>
              </Show>
              <Show when={f.unit}><span class="unit">{f.unit}</span></Show>
            </Cell>
          )}</For>
        </Sect>
      )}</For>
      <Sect half title="Downloads" about="Where its VM may get packages from. With none, it has only what is installed already.">
        <div class="cell wide">
          <span class="toggles">
            <For each={registries}>{([name, hosts]) => {
              const on = () => hosts.every((h) => form().registries.includes(h));
              return <button type="button" class="chip" aria-pressed={on()} title={hosts.join(", ")} onClick={() => allow(hosts, !on())}>{on() ? "✓ " : ""}{name}</button>;
            }}</For>
            <input class="m" aria-label="Other host names, with commas between them" placeholder="Others: npm.example.com" value={others().join(", ")} autocomplete="off" autocapitalize="none" autocorrect="off"
              onChange={(e) => { const listed = form().registries.filter((h) => !others().includes(h)); setForm({ ...form(), registries: [...listed, ...e.currentTarget.value.toLowerCase().split(/[\s,]+/).filter(Boolean)] }); setMsg(null); }} />
          </span>
          <span class="hintline">Code in the VM can also send data to these, so allow only what the repository needs.</span>
        </div>
      </Sect>
      <PutAway />
    </div>
  );
}
