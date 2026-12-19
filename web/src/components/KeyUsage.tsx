import { For, Show, createEffect, createResource, createSignal, on, onCleanup } from "solid-js";
import { Provider } from "../gen/orchy/v1/common_pb";
import { command, usage, type KeyUsage as Usage } from "../lib/conn";
import { now } from "../lib/derive";
import { money } from "../lib/look";
import { room } from "../lib/state";
import { setView } from "../lib/view";

export const providerName: Record<string, string> = { anthropic: "Anthropic", openai: "OpenAI" };

// How long until the month ends, in the largest units that matter.
export function until(ms: number) {
  const min = Math.max(0, Math.floor(ms / 60_000)), h = Math.floor(min / 60), d = Math.floor(h / 24);
  if (d >= 2) return `${d} days`;
  if (h >= 1) return d ? `1 day ${h % 24} h` : `${h} h ${min % 60} min`;
  return `${min} min`;
}
const when = (iso: string) => new Date(iso).toLocaleString([], { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

export const [keyUsage, { refetch: refetchUsage }] = createResource<Usage[]>(usage, { initialValue: [] });

const billing: Record<string, string> = { anthropic: "https://platform.claude.com/spending/billing", openai: "https://platform.openai.com/settings/organization/billing/overview" };

// What orchy has used of each provider's month. What is left can't be read, and
// anything else on the account uses it up too, so that is only said after the
// person has looked it up, and from when.
export default function KeyUsage() {
  const timer = setInterval(refetchUsage, 60_000);
  onCleanup(() => clearInterval(timer));
  createEffect(on(() => room.runOrder.filter((id) => room.runs[id].end).length, () => refetchUsage(), { defer: true }));
  const [asking, setAsking] = createSignal("");
  const [wrong, setWrong] = createSignal("");
  const save = (u: Usage) => async (e: Event) => {
    e.preventDefault();
    const text = ((e.currentTarget as HTMLFormElement).elements[0] as HTMLInputElement).value.replace(/[$,\s]/g, ""), dollars = Number(text);
    if (!text || Number.isNaN(dollars)) { setWrong("Type an amount, such as 84.20."); return; }
    const r = await command({ case: "setBalance", value: { provider: u.provider === "openai" ? Provider.OPENAI : Provider.ANTHROPIC, left: { micros: BigInt(Math.round(dollars * 1e6)) } } });
    setWrong(r.ok ? "" : r.message);
    if (r.ok) { setAsking(""); refetchUsage(); }
  };
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="API usage">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">API usage</span>
        <span class="m" style={{ "font-size": "11px", color: "var(--fg-3)" }}>this month · all rooms</span>
      </div>
      <For each={keyUsage().filter((u) => u.installed)} fallback={<p class="hintline" style={{ margin: 0 }}>No API keys installed yet.</p>}>{(u) => {
        const used = () => u.spent + u.elsewhere, left = () => u.limit - used();
        const width = (usd: number) => `${u.limit ? Math.max(0, Math.min(100, (100 * usd) / u.limit)) : 0}%`;
        const colour = () => (used() >= u.limit ? "var(--red)" : used() > 0.85 * u.limit ? "var(--amber)" : "var(--lime)");
        return (
          <div class="usage">
            <div class="usage-row"><b>{providerName[u.provider] ?? u.provider}</b>
              <Show when={u.limit} fallback={<button class="linkbtn" onClick={() => setView("settings")}>Set your monthly limit</button>}>
                <Show when={u.checked} fallback={<span class="m">orchy used {money(u.spent)} of {money(u.limit)}</span>}>
                  <span class="m" style={{ color: left() > 0 ? undefined : "var(--red)" }}>{left() > 0 ? `about ${money(left())} left` : "used up"}</span>
                </Show>
              </Show>
            </div>
            <Show when={u.limit}><span class="bar shared"><span style={{ width: width(u.spent), background: colour() }} title={`orchy: ${money(u.spent)}`} /><Show when={u.checked && u.elsewhere > 0}><span class="other" style={{ width: width(u.elsewhere) }} title={`Elsewhere: ${money(u.elsewhere)}`} /></Show></span></Show>
            <div class="usage-row m dim">
              <span>{!u.limit ? `${money(u.spent)} spent by orchy` : !u.checked ? "what else used the account isn't in this" : u.elsewhere > 0.005 ? `orchy ${money(u.spent)} · elsewhere ${money(u.elsewhere)}` : `orchy ${money(u.spent)}`}</span>
              <span title={`Resets ${when(u.resets)}, your time`}>resets in {until(Date.parse(u.resets) - now())}</span>
            </div>
            <Show when={u.limit}>
              <Show when={asking() === u.provider} fallback={
                <p class="hintline" style={{ margin: 0 }}><Show when={u.checked}>From your balance on {when(u.checked!)}. Use outside orchy since then isn't in it. </Show><button class="linkbtn" onClick={() => { setWrong(""); setAsking(u.provider); }}>{u.checked ? "Update your balance" : "Enter your real balance"}</button></p>
              }>
                <form class="balance" onSubmit={save(u)}>
                  <label class="hintline">What your <a href={billing[u.provider]} target="_blank" rel="noreferrer">Billing page</a> says is left
                    <span><input inputmode="decimal" placeholder="84.20" autocomplete="off" ref={(el) => queueMicrotask(() => el.focus())} onKeyDown={(e) => e.key === "Escape" && setAsking("")} /><button class="chip" type="submit">Save</button></span></label>
                </form>
                <Show when={wrong()}><p class="fielderr" role="alert" style={{ margin: 0 }}>{wrong()}</p></Show>
              </Show>
            </Show>
          </div>
        );
      }}</For>
    </section>
  );
}
