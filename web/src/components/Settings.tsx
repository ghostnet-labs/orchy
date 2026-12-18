import { For, Show, createEffect, createResource, createSignal, on } from "solid-js";
import { Isolation, Provider } from "../gen/orchy/v1/common_pb";
import { command, keys } from "../lib/conn";
import { room, type Settings } from "../lib/state";
import { keyUsage, providerName, refetchUsage } from "./KeyUsage";
import { setView } from "./Tabs";

// PLAN's Default numbers.
const defaults: Settings = {
  dailyCap: 20, heartbeatMinutes: 15, activeGoalLimit: 1, hopLimit: 8, fixAttempts: 3, peerConsults: 2,
  consultTokens: 50_000, taskBudgetFactor: 1.5, needsYouReminderMinutes: 30, summaryAfterMessages: 30, summaryAfterTokens: 20_000,
};

type Field = { key: keyof Settings; label: string; unit: string; step: number; min: number; max: number; help: string };
const groups: { title: string; fields: Field[] }[] = [
  { title: "Spending", fields: [
    { key: "dailyCap", label: "Daily cap", unit: "$", step: 1, min: 0, max: 1000, help: "The room stops and asks you when today's spend reaches this." },
    { key: "taskBudgetFactor", label: "Task budget", unit: "× estimate", step: 0.1, min: 1, max: 5, help: "Past this, a task stops and goes back to be re-planned." },
  ] },
  { title: "Limits", fields: [
    { key: "hopLimit", label: "Hop limit", unit: "replies", step: 1, min: 1, max: 50, help: "Agent-to-agent replies in a thread with no task progress before the Director steps in." },
    { key: "fixAttempts", label: "Fix attempts", unit: "per problem", step: 1, min: 1, max: 10, help: "Tries at a fix before asking a peer." },
    { key: "peerConsults", label: "Peer consults", unit: "per problem", step: 1, min: 0, max: 10, help: "Second opinions before escalating." },
    { key: "consultTokens", label: "Consult size", unit: "tokens", step: 5000, min: 0, max: 1_000_000, help: "Most a single consult may use." },
  ] },
  { title: "Rhythm", fields: [
    { key: "heartbeatMinutes", label: "Heartbeat", unit: "minutes", step: 1, min: 1, max: 1440, help: "How often a working agent reports when nothing changed." },
    { key: "activeGoalLimit", label: "Active goals", unit: "at once", step: 1, min: 1, max: 10, help: "Work in progress; the Queue waits behind it." },
    { key: "needsYouReminderMinutes", label: "Needs-you reminder", unit: "minutes", step: 5, min: 1, max: 1440, help: "A reminder for an unanswered decision. Nothing is ever approved for you." },
  ] },
  { title: "Memory", fields: [
    { key: "summaryAfterMessages", label: "Summarize a thread after", unit: "messages", step: 5, min: 5, max: 500, help: "Running summaries by Opus at medium effort." },
    { key: "summaryAfterTokens", label: "…or after", unit: "tokens", step: 1000, min: 1000, max: 500_000, help: "Whichever comes first." },
  ] },
];

// Room settings, seeded with PLAN's defaults. Effort and context caps are per
// member, in Crew.
export default function SettingsPage() {
  const [form, setForm] = createSignal<Settings>({ ...defaults });
  const [msg, setMsg] = createSignal<{ ok: boolean; text: string } | null>(null);
  const [present] = createResource(keys);
  // Load the room's settings, and again when another room is shown.
  createEffect(on(() => room.settings, () => { if (room.settings) setForm({ ...room.settings }); }));
  createEffect(on(() => room.id, () => setMsg(null)));
  const dirty = () => JSON.stringify(form()) !== JSON.stringify(room.settings);
  const changed = (k: keyof Settings) => room.settings && form()[k] !== room.settings[k];

  async function save() {
    const f = form();
    const res = await command({ case: "updateRoomSettings", value: { settings: {
      dailyCap: { micros: BigInt(Math.round(f.dailyCap * 1e6)) }, heartbeatMinutes: f.heartbeatMinutes, activeGoalLimit: f.activeGoalLimit,
      hopLimit: f.hopLimit, fixAttempts: f.fixAttempts, peerConsults: f.peerConsults, consultTokens: BigInt(f.consultTokens),
      taskBudgetFactor: f.taskBudgetFactor, needsYouReminderMinutes: f.needsYouReminderMinutes,
      summaryAfterMessages: f.summaryAfterMessages, summaryAfterTokens: BigInt(f.summaryAfterTokens),
    } } });
    setMsg({ ok: res.ok, text: res.ok ? "Saved. The crew works to these from now on." : res.message });
  }

  const [limitMsg, setLimitMsg] = createSignal("");
  async function saveLimit(provider: string, dollars: number) {
    const res = await command({ case: "setMonthlyLimit", value: {
      provider: provider === "openai" ? Provider.OPENAI : Provider.ANTHROPIC, limit: { micros: BigInt(Math.round((dollars || 0) * 1e6)) } } });
    setLimitMsg(res.ok ? "Saved." : res.message);
    refetchUsage();
  }

  return (
    <div class="page">
      <header class="page-head">
        <div>
          <h1>Settings · {room.name}</h1>
          <p>{room.repo || "no repository"} · {room.branch || "—"} · {room.isolation === Isolation.MACOS_VM ? "macOS VM" : room.isolation === Isolation.LINUX_VM ? "Linux VM" : "—"}.
            Effort and context caps are set per member in <button class="linkbtn" onClick={() => setView("crew")}>Crew</button>.</p>
        </div>
        <div style={{ display: "flex", gap: "6px", "align-items": "center" }}>
          <Show when={msg()}><span class={msg()!.ok ? "okmsg" : "fielderr"} role={msg()!.ok ? "status" : "alert"}>{msg()!.text}</span></Show>
          <button class="chip" onClick={() => { setForm({ ...defaults }); setMsg(null); }}>Defaults</button>
          <button class="approve small" disabled={!dirty()} onClick={save}>Save</button>
        </div>
      </header>
      <div class="cards">
        <For each={groups}>{(g) => (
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
          <For each={keyUsage().filter((u) => u.installed)}>{(u) => (
            <label class="setting">
              <span class="setting-top">
                <span>{providerName[u.provider]} monthly limit</span>
                <span class="num">
                  <input type="number" min="0" step="10" value={u.limit} onChange={(e) => saveLimit(u.provider, Number(e.currentTarget.value))} />
                  <span class="m unit">$ a month</span>
                </span>
              </span>
              <span class="hintline">For showing what's left; it doesn't stop anything. Copy it from{" "}
                <a href="https://platform.claude.com/spending/spend-limits" target="_blank" rel="noreferrer">your spend limits</a> in Anthropic's Console. orchy can't read it, nor what else the account is used for. Saved as you leave the field, for every room.</span>
              <Show when={limitMsg()}><span class={limitMsg() === "Saved." ? "okmsg" : "fielderr"}>{limitMsg()}</span></Show>
            </label>
          )}</For>
          <Show when={present() && Object.values(present()!).some((v) => !v)}>
            <p class="hintline" style={{ margin: "8px 0 4px" }}>Add a missing key in Terminal; it prompts for the key, so it never lands in your shell history:</p>
            <For each={Object.entries(present()!).filter(([, v]) => !v)}>{([id]) => (
              <pre class="cmd">security add-generic-password -s orchy-{id} -a orchy -w</pre>
            )}</For>
          </Show>
        </section>
      </div>
    </div>
  );
}
