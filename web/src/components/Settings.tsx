import { For, Show, createEffect, createResource, createSignal, on, onCleanup } from "solid-js";
import { Isolation, Provider } from "../gen/orchy/v1/common_pb";
import { cap, command, keys, menuBar } from "../lib/conn";
import { room, type Settings } from "../lib/state";
import { keyUsage, providerName, refetchUsage } from "./KeyUsage";
import { PutAway } from "./Archive";
import { RepoPick, type Repo } from "./RepoPick";
import { PhoneCard } from "./Phone";
import { openCustomize } from "./Customize";
import { brief, want } from "../lib/setup";
import { look, theme } from "../lib/theme";
import { tell } from "../lib/toast";
import { setView, small, view, type View } from "../lib/view";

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
    <section class="pnl card" aria-label="Repository">
      <span class="lbl" style={{ color: "var(--fg)" }}>Repository</span>
      <p class="hintline" style={{ margin: "6px 0 10px" }}>{room.repo ? <>It works on <b class="m">{room.repo}</b>.</> : "It has none."} You can change that until its first task.</p>
      <form class="newroom" onSubmit={give}>
        <RepoPick pick={setTo} />
        <div class="card-foot"><Show when={msg()}><span class={msg() === "Changed." ? "okmsg" : "fielderr"} role="status">{msg()}</span></Show><span style={{ flex: 1 }} />
          <button class="approve small" disabled={busy() || !to()?.url}>{busy() ? "Changing it…" : "Change it"}</button></div>
      </form>
    </section>
  );
}

// PLAN's Default numbers.
const defaults: Settings = {
  dailyCap: 20, heartbeatMinutes: 15, activeGoalLimit: 1, hopLimit: 8, fixAttempts: 3, peerConsults: 2,
  consultTokens: 50_000, taskBudgetFactor: 1.5, needsYouReminderMinutes: 30, summaryAfterMessages: 30, summaryAfterTokens: 20_000,
  registries: [], digestHour: 0, helpers: 2, sites: [],
};

type Field = { key: Exclude<keyof Settings, "registries" | "sites">; label: string; unit: string; step: number; min: number; max: number; help: string };
const groups: { title: string; fields: Field[] }[] = [
  { title: "Spending", fields: [
    { key: "dailyCap", label: "Daily cap", unit: "$", step: 1, min: 0, max: 1000, help: "The room stops and asks you when today's spend reaches this." },
    { key: "taskBudgetFactor", label: "Task budget", unit: "× estimate", step: 0.1, min: 1, max: 5, help: "Past this, a task stops and goes back to be re-planned." },
  ] },
  { title: "Limits", fields: [
    { key: "hopLimit", label: "Hop limit", unit: "replies", step: 1, min: 1, max: 50, help: "Agent-to-agent replies in a thread with no task progress before the Director steps in." },
    { key: "fixAttempts", label: "Fix attempts", unit: "per problem", step: 1, min: 1, max: 10, help: "Tries at a fix before asking a peer." },
    { key: "helpers", label: "Helpers", unit: "at once", step: 1, min: 0, max: 4, help: "With three or more separate tasks, the Engineer and Reviewer work beside this many helpers, on their own budget. Work goes faster and money with it. Linux rooms only." },
    { key: "peerConsults", label: "Peer consults", unit: "per problem", step: 1, min: 0, max: 10, help: "Second opinions before escalating." },
    { key: "consultTokens", label: "Consult size", unit: "tokens", step: 5000, min: 0, max: 1_000_000, help: "Most a single consult may use." },
  ] },
  { title: "Rhythm", fields: [
    { key: "heartbeatMinutes", label: "Heartbeat", unit: "minutes", step: 1, min: 1, max: 1440, help: "How often a working agent reports when nothing changed." },
    { key: "needsYouReminderMinutes", label: "Needs-you reminder", unit: "minutes", step: 5, min: 1, max: 1440, help: "A reminder for an unanswered decision. Nothing is ever approved for you." },
    { key: "digestHour", label: "Daily digest", unit: "o'clock, 1–24", step: 1, min: 0, max: 24, help: "When the Director sums up the day, if anything happened. 0 for none." },
  ] },
  { title: "Memory", fields: [
    { key: "summaryAfterMessages", label: "Sum up older talk after", unit: "messages", step: 5, min: 5, max: 500, help: "Agents see the last 30 messages in full and a summary of the rest, written by Opus at medium effort." },
    { key: "summaryAfterTokens", label: "…or after", unit: "tokens", step: 1000, min: 1000, max: 500_000, help: "Whichever comes first." },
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

// Room settings, seeded with PLAN's defaults. Effort and context caps are per
// member, in Crew.
export default function SettingsPage() {
  const [form, setForm] = createSignal<Settings>({ ...defaults });
  const [msg, setMsg] = createSignal<{ ok: boolean; text: string } | null>(null);
  const [present] = createResource(keys);
  // Load the room's settings, and again when another room is shown.
  createEffect(on(() => room.settings, () => {
    if (unsaved?.room === room.id) { setForm(unsaved.form); unsaved = null; } else if (room.settings) setForm({ ...room.settings });
  }));
  onCleanup(() => { if (room.settings && dirty()) { unsaved = { room: shown, form: form() }; if (small()) tell("Not saved yet, but kept for you"); } });
  let shown = room.id;
  createEffect(() => { shown = room.id; });
  createEffect(on(() => room.id, () => setMsg(null)));
  // Two pages, this room's and orchy's; on a phone the devices are a third.
  const part = (v: View) => view() === v || (!small() && v !== "settings" && view() !== "settings");
  const dirty = () => JSON.stringify(form()) !== JSON.stringify(room.settings);
  const changed = (k: Field["key"]) => room.settings && form()[k] !== room.settings[k];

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

  const [all, { refetch }] = createResource(cap);
  const [capMsg, setCapMsg] = createSignal("");
  const [inBar, { refetch: lookAgain }] = createResource(menuBar);
  async function saveCap(dollars: number) {
    const res = await command({ case: "setDailyCap", value: { limit: { micros: BigInt(Math.round((dollars || 0) * 1e6)) } } });
    setCapMsg(res.ok ? "Saved." : res.message);
    refetch();
  }

  const [limitMsg, setLimitMsg] = createSignal("");
  async function saveLimit(provider: string, dollars: number, day: number) {
    const res = await command({ case: "setMonthlyLimit", value: {
      provider: provider === "openai" ? Provider.OPENAI : Provider.ANTHROPIC, limit: { micros: BigInt(Math.round((dollars || 0) * 1e6)) }, day: Math.round(day) || 1 } });
    setLimitMsg(res.ok ? "Saved." : res.message);
    refetchUsage();
  }

  return (
    <div class="page">
      <Show when={part("settings")}><header class="page-head">
        <div>
          <h1>Room settings · {room.name}</h1>
          <p>{room.repo || "no repository"} · {room.branch || "—"} · {room.isolation === Isolation.MACOS_VM ? "macOS VM" : room.isolation === Isolation.LINUX_VM ? "Linux VM" : "—"}.
            Effort and context caps are set per member in <button class="linkbtn" onClick={() => setView("crew")}>Crew</button>.</p>
        </div>
        <div style={{ display: "flex", gap: "6px", "align-items": "center" }}>
          <Show when={msg()}><span class={msg()!.ok ? "okmsg" : "fielderr"} role={msg()!.ok ? "status" : "alert"}>{msg()!.text}</span></Show>
          <button class="chip" onClick={() => { setForm({ ...defaults, registries: form().registries, sites: form().sites }); setMsg(null); }}>Defaults</button>
          <button class="approve small" disabled={!dirty()} onClick={save}>Save</button>
        </div>
      </header></Show>
      <Show when={!small() && part("app")}><header class="page-head"><div><h1>orchy settings</h1><p>For every room, and for this Mac. What one room does is in its own settings.</p></div></header></Show>
      <div class="cards">
        <Show when={part("settings") && !room.taskOrder.length}><OtherRepo /></Show>
        <Show when={!small() && part("app")}><section class="pnl card" aria-label="Look">
          <span class="lbl" style={{ color: "var(--fg)" }}>Look</span>
          <div class="setting">
            <span class="setting-top"><span>{theme()[0].toUpperCase() + theme().slice(1)}, text at {look().size}%</span><button class="chip" onClick={openCustomize}>Change</button></span>
            <span class="hintline">The theme, text size and spacing, and which cards Mission control shows and where. Hold ⌘ to see every shortcut.</span>
          </div>
        </section></Show>
        <Show when={part("settings")}><For each={groups}>{(g) => (
          <section class="pnl card" aria-label={g.title}>
            <span class="lbl" style={{ color: "var(--fg)" }}>{g.title}</span>
            <For each={g.fields}>{(f) => (
              <label class="setting">
                <span class="setting-top">
                  <span>{f.label}<Show when={changed(f.key)}><span class="m changed"> · was {room.settings![f.key]}</span></Show></span>
                  <span class="num">
                    <input type="number" step={f.step} min={f.min} max={f.max} value={form()[f.key]}
                      onInput={(e) => { setForm({ ...form(), [f.key]: Number(e.currentTarget.value) }); setMsg(null); }} />
                    <span class="m unit">{f.unit}</span>
                  </span>
                </span>
                <span class="hintline">{f.help}</span>
              </label>
            )}</For>
          </section>
        )}</For>
        <section class="pnl card" aria-label="Package registries">
          <span class="lbl" style={{ color: "var(--fg)" }}>Package registries</span>
          <p class="hintline" style={{ margin: 0 }}>Where this room's VM may download packages from. Off, it has only what is already installed. On, code in the VM can also send data there, so allow only what the repository needs.</p>
          <div class="toggles">
            <For each={registries}>{([name, hosts]) => {
              const on = () => hosts.every((h) => form().registries.includes(h));
              return <button type="button" class="chip" aria-pressed={on()} title={hosts.join(", ")} onClick={() => allow(hosts, !on())}>{name}</button>;
            }}</For>
          </div>
          <label class="setting">
            <span class="setting-top"><span>Others</span></span>
            <input class="m" placeholder="npm.example.com" value={others().join(", ")} autocomplete="off" autocapitalize="none" autocorrect="off"
              onChange={(e) => { const named = form().registries.filter((h) => !others().includes(h)); setForm({ ...form(), registries: [...named, ...e.currentTarget.value.toLowerCase().split(/[\s,]+/).filter(Boolean)] }); setMsg(null); }} />
            <span class="hintline">Host names, with commas between them.</span>
          </label>
        </section></Show>
        <Show when={part("app")}><section class="pnl card" aria-label="All rooms">
          <span class="lbl" style={{ color: "var(--fg)" }}>All rooms together</span>
          <label class="setting">
            <span class="setting-top">
              <span>Daily cap</span>
              <span class="num">
                <input type="number" min="0" step="5" value={all()?.limit ?? 0} onChange={(e) => saveCap(Number(e.currentTarget.value))} />
                <span class="m unit">$ a day</span>
              </span>
            </span>
            <span class="hintline">Every room stops when they have spent this much between them today. 0 leaves it to each room's own cap. Saved as you leave the field. Spent today: ${(all()?.spent ?? 0).toFixed(2)}.</span>
            <Show when={capMsg()}><span class={capMsg() === "Saved." ? "okmsg" : "fielderr"}>{capMsg()}</span></Show>
          </label>
          <div class="setting">
            <span class="setting-top"><span>Menu bar</span>
              <button class="chip" role="switch" aria-checked={!!inBar()} onClick={async () => { await command({ case: "setMenuBar", value: { on: !inBar() } }); lookAgain(); }}>{inBar() ? "On" : "Off"}</button></span>
            <span class="hintline">An item in your Mac's menu bar: what waits on you, how each room is, and pausing them all.</span>
          </div>
        </section>
        <section class="pnl card" aria-label="Provider keys">
          <span class="lbl" style={{ color: "var(--fg)" }}>Provider keys</span>
          <p class="hintline" style={{ margin: "6px 0 10px" }}>orchy's own keys live in your Keychain; this only checks they exist. No key ever enters a VM.</p>
          <For each={[["anthropic", "Anthropic"], ["openai", "OpenAI"]] as const}>{([id, name]) => (
            <div class="keyrow">
              <span>{name}</span>
              <Show when={present()} fallback={<span class="m unit">checking…</span>}>
                <Show when={present()![id]} fallback={
                  <span class="m" style={{ color: "var(--amber)" }}>missing</span>
                }><span class="m" style={{ color: "var(--green)" }}>✓ in Keychain (orchy-{id})</span></Show>
              </Show>
            </div>
          )}</For>
          <div class="keyrow"><span>Anthropic account, for its total cost</span>
            <span class="m" style={{ color: keyUsage()[0]?.admin ? "var(--green)" : "var(--muted)" }}>{keyUsage()[0]?.admin ? "✓ in Keychain (orchy-anthropic-admin)" : "not added"}</span></div>
          <Show when={keyUsage().length && (!keyUsage()[0].admin || keyUsage()[0].problem)}>
            <p class="hintline" style={{ margin: "0 0 4px" }}>Optional. An ordinary key can't see what the account has spent in all; an <a href="https://platform.claude.com/keys/admin-keys" target="_blank" rel="noreferrer">admin key</a> can. If that page isn't found, yours is probably an individual account: first choose Convert to team in the Console's <a href="https://platform.claude.com/settings/organization" target="_blank" rel="noreferrer">Organization settings</a>, which is not the Team plan on claude.ai. The key could also manage the account, so give it an expiry. orchy only ever reads the cost report and the names of your keys with it. Add it in Terminal. Where it asks for "password data", paste the key, not your Mac's password:</p>
            <pre class="cmd">security add-generic-password -U -s orchy-anthropic-admin -a orchy -w</pre>
          </Show>
          <For each={keyUsage().filter((u) => u.installed)}>{(u) => (
            <label class="setting">
              <span class="setting-top">
                <span>{providerName[u.provider]} monthly limit</span>
                <span class="num">
                  <input type="number" min="0" step="10" value={u.limit} onChange={(e) => saveLimit(u.provider, Number(e.currentTarget.value), u.day)} />
                  <span class="m unit">$ a month</span>
                </span>
              </span>
              <span class="setting-top"><span>Starts over on day</span><span class="num"><input type="number" min="1" max="31" step="1" aria-label={`Day of the month ${providerName[u.provider]}'s limit starts over`} value={u.day} onChange={(e) => saveLimit(u.provider, u.limit, Number(e.currentTarget.value))} /><span class="m unit">of the month</span></span></span>
              <span class="hintline">For showing how much is used, and telling you at 80% and at the end; it doesn't stop anything. Without an admin key, enter what is really left under API usage. For credits that come with a Claude plan, use their amount and your billing day. For a spend limit, use day 1 and copy it from{" "}
                <a href="https://platform.claude.com/spending/spend-limits" target="_blank" rel="noreferrer">your spend limits</a> in Anthropic's Console. Saved as you leave the field, for every room.</span>
              <Show when={limitMsg()}><span class={limitMsg() === "Saved." ? "okmsg" : "fielderr"}>{limitMsg()}</span></Show>
            </label>
          )}</For>
          <Show when={present() && Object.values(present()!).some((v) => !v)}>
            <p class="hintline" style={{ margin: "8px 0 4px" }}>Add a missing key in Terminal; where it asks for "password data", paste the key, not your Mac's password:</p>
            <For each={Object.entries(present()!).filter(([, v]) => !v)}>{([id]) => (
              <pre class="cmd">security add-generic-password -U -s orchy-{id} -a orchy -w</pre>
            )}</For>
          </Show>
        </section>
        </Show>
        <Show when={part("devices")}><PhoneCard /></Show>
        <Show when={part("app") && brief()}>
          <section class="pnl card" aria-label="This Mac">
            <span class="lbl" style={{ color: "var(--fg)" }}>This Mac</span>
            <p class="hintline" style={{ margin: 0 }}>Its sign-ins, virtual machines and repositories, one step at a time.</p>
            <div class="card-foot"><span style={{ flex: 1 }} /><button class="chip" onClick={() => want(true)}>Open setup</button></div>
          </section>
        </Show>
        <Show when={part("settings")}><PutAway /></Show>
      </div>
    </div>
  );
}
