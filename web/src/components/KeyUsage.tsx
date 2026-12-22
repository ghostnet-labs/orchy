import { For, Show, createEffect, createResource, createSignal, on, onCleanup } from "solid-js";
import { Provider } from "../gen/orchy/v1/common_pb";
import { command, usage, type KeyUsage as Usage } from "../lib/conn";
import { now } from "../lib/derive";
import { money } from "../lib/look";
import { room } from "../lib/state";
import { setPart, setView } from "../lib/view";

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

// What is used of each provider's month. With an admin key that is the whole
// account's, as the provider counts it, and orchy's since. Without one, anything
// else on the account is out of sight, so what is left is only said after the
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
        <span class="m" style={{ "font-size": "12px", color: "var(--fg-3)" }}>this month · all rooms</span>
      </div>
      <For each={keyUsage().filter((u) => u.installed)} fallback={<p class="hintline" style={{ margin: 0 }}>No API keys installed yet.</p>}>{(u) => {
        const parts = (): [string, number][] => u.report
          ? [...u.report.keys.map((k): [string, number] => [k.name, k.spent]), ...(u.report.live > 0.005 ? [["orchy since then", u.report.live] as [string, number]] : [])]
          : [["orchy", u.spent], ...(u.checked && u.elsewhere > 0.005 ? [["elsewhere", u.elsewhere] as [string, number]] : [])];
        const known = () => !!u.report || !!u.checked; // whether what is left can be said
        const used = () => (u.report ? u.report.total + u.report.live : u.spent + u.elsewhere), left = () => u.limit - used();
        const width = (usd: number) => `${u.limit ? Math.max(0, Math.min(100, (100 * usd) / u.limit)) : 0}%`;
        const colour = () => (used() >= u.limit ? "var(--red)" : used() > 0.85 * u.limit ? "var(--amber)" : "var(--lime)");
        return (
          <div class="usage">
            <div class="usage-row"><b>{providerName[u.provider] ?? u.provider}</b>
              <Show when={u.limit} fallback={<button class="linkbtn" onClick={() => { setView("app"); setPart("Money"); }}>Set your monthly limit</button>}>
                <Show when={known()} fallback={<span class="m">orchy used {money(u.spent)} of {money(u.limit)}</span>}>
                  <span class="m" style={{ color: left() > 0 ? undefined : "var(--red)" }}>{left() > 0 ? `about ${money(left())} left` : "used up"}</span>
                </Show>
              </Show>
            </div>
            <Show when={u.limit}><span class="bar shared"><For each={parts()}>{([name, usd], i) => <span classList={{ other: i() > 0 }} style={{ width: width(usd), background: i() ? undefined : colour(), opacity: i() > 1 ? 0.6 : 1 }} title={`${name}: ${money(usd)}`} />}</For></span></Show>
            <div class="usage-row m dim">
              <span class="keyed"><Show when={known() || !u.limit} fallback="what else used the account isn't in this">
                <Show when={u.report}><span>by API key:</span></Show><For each={parts()}>{([name, usd], i) => <span><Show when={u.limit}><i style={{ background: i() ? "var(--muted)" : colour(), opacity: i() > 1 ? 0.6 : 1 }} /></Show>{name} {money(usd)}</span>}</For></Show></span>
              <span title={`Resets ${when(u.resets)}, your time`}>resets in {until(Date.parse(u.resets) - now())}</span>
            </div>
            <Show when={u.problem}><p class="hintline" role="alert" style={{ margin: 0, color: "var(--amber)" }}>{u.problem}.</p></Show>
            <Show when={u.report}>{(r) => <p class="hintline" style={{ margin: 0 }}>The whole account, by Anthropic's count up to {when(r().at)}, and orchy's since.</p>}</Show>
            <Show when={u.limit && !u.report}>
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
