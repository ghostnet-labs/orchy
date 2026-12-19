import { For, Show, createEffect, createResource, on, onCleanup } from "solid-js";
import { usage, type KeyUsage as Usage } from "../lib/conn";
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

// What each installed key has cost this month, what is left of the limit set
// with its provider, and when the month starts over.
export default function KeyUsage() {
  const timer = setInterval(refetchUsage, 60_000);
  onCleanup(() => clearInterval(timer));
  createEffect(on(() => room.runOrder.filter((id) => room.runs[id].end).length, () => refetchUsage(), { defer: true }));
  return (
    <section class="pnl" style={{ padding: "12px 14px" }} aria-label="API usage">
      <div class="pnl-head" style={{ "margin-bottom": "8px" }}>
        <span class="lbl">API usage</span>
        <span class="m" style={{ "font-size": "11px", color: "var(--fg-3)" }}>this month · all rooms</span>
      </div>
      <For each={keyUsage().filter((u) => u.installed)} fallback={<p class="hintline" style={{ margin: 0 }}>No API keys installed yet.</p>}>{(u) => {
        const left = () => u.limit - u.spent;
        const share = () => (u.limit ? Math.min(1, u.spent / u.limit) : 0);
        const colour = () => (share() >= 1 ? "var(--red)" : share() > 0.85 ? "var(--amber)" : "var(--lime)");
        return (
          <div class="usage">
            <div class="usage-row"><b>{providerName[u.provider] ?? u.provider}</b>
              <Show when={u.limit} fallback={<button class="linkbtn" onClick={() => setView("settings")}>Set your monthly limit</button>}>
                <span class="m" style={{ color: left() > 0 ? undefined : "var(--red)" }}>{left() > 0 ? `${money(left())} left` : `${money(-left())} over`}</span>
              </Show>
            </div>
            <Show when={u.limit}><span class="bar"><span class="grow" style={{ width: `${100 * share()}%`, background: colour() }} /></span></Show>
            <div class="usage-row m dim">
              <span>{money(u.spent)} spent{u.limit ? ` of ${money(u.limit)}` : ""}</span>
              <span title={`Resets ${when(u.resets)}, your time`}>resets in {until(Date.parse(u.resets) - now())}</span>
            </div>
          </div>
        );
      }}</For>
    </section>
  );
}
