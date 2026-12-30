import { For, Show, createEffect, createResource, createSignal } from "solid-js";
import { Provider } from "../gen/orchy/v1/common_pb";
import { cap, command, keys, menuBar, plan, release, type Plan } from "../lib/conn";
import { keyUsage, providerName, refetchUsage } from "./KeyUsage";
import { devicesPart } from "./Phone";
import { Cell, Sect, SetPage, type Part } from "./Sect";
import { openCustomize } from "./Customize";
import { brief, want } from "../lib/setup";
import { look, theme } from "../lib/theme";
import { setPart, small, view } from "../lib/view";

const AddKey = (p: { id: string }) => <>
  In Terminal; where it asks for "password data", paste the key, not your Mac's password:
  <pre class="cmd">security add-generic-password -U -s orchy-{p.id} -a orchy -w</pre>
</>;

// What holds for every room, and for this Mac. On a phone the devices are a page
// of their own, and the look is in its menu.
export default function OrchySettings() {
  const [present] = createResource(keys);
  const [all, { refetch }] = createResource(cap);
  const [capMsg, setCapMsg] = createSignal("");
  const [is] = createResource(release);
  const version = () => {
    const r = is.latest!;
    switch (r.state) {
      case "checkout": return ["Built on this Mac", "It doesn't update itself. The newest release would, once it is installed."];
      case "waiting": return [r.running, `${r.tag} is here, and goes in as soon as no agent is working.`];
      case "trying": return [r.tag, "It was just put in place. orchy goes back to the one before if it doesn't hold."];
      case "back": return [r.running, `${r.tag} didn't work here (${r.why}), so orchy stays on this one. The next release is tried by itself.`];
    }
    return [r.running, "The newest. orchy updates itself when no agent is working, and your other Macs follow."];
  };
  const [inBar, { refetch: lookAgain }] = createResource(menuBar);
  async function saveCap(dollars: number) {
    const res = await command({ case: "setDailyCap", value: { limit: { micros: BigInt(Math.round((dollars || 0) * 1e6)) } } });
    setCapMsg(res.ok ? "Saved." : res.message);
    refetch();
  }

  const [claude, { refetch: lookAtPlan }] = createResource(plan);
  const [planMsg, setPlanMsg] = createSignal("");
  async function savePlan(to: Partial<Plan>) {
    const { on, share, thenApi } = { ...claude.latest!, ...to };
    const res = await command({ case: "setClaudePlan", value: { on, share: Math.round(share) || 0, thenApi } });
    setPlanMsg(res.ok ? "Saved." : res.message);
    lookAtPlan();
  }
  const planUsed = () => [["five_hour", "of these 5 hours"], ["seven_day", "of this week"]].flatMap(([k, what]) => {
    const w = claude.latest?.used[k];
    return w ? [`${Math.round(w.used * 100)}% ${what}`] : [];
  }).join(", ");

  const [limitMsg, setLimitMsg] = createSignal("");
  async function saveLimit(provider: string, dollars: number, day: number) {
    const res = await command({ case: "setMonthlyLimit", value: {
      provider: provider === "openai" ? Provider.OPENAI : Provider.ANTHROPIC, limit: { micros: BigInt(Math.round((dollars || 0) * 1e6)) }, day: Math.round(day) || 1 } });
    setLimitMsg(res.ok ? "Saved." : res.message);
    refetchUsage();
  }

  const parts: Part[] = [
    { name: "Money", about: "What all rooms may spend between them.", says: () => [claude.latest?.on ? "Claude plan" : "API key", all()?.limit ? `$${all()!.limit} a day` : "no shared cap"].join(", "), body: () => <>
      <Cell field label="Claude runs on" help={<>Your plan is used through the Claude Code you are signed in to on the Mac orchy runs on.<Show when={claude.latest?.problem}>{(why) => <> <span class="fielderr">Not possible yet: {why()}.</span></>}</Show><Show when={planMsg()}> <span class={planMsg() === "Saved." ? "okmsg" : "fielderr"}>{planMsg()}</span></Show></>}>
        <select disabled={!claude.latest || (!claude.latest.on && !!claude.latest.problem)} value={claude.latest?.on ? "plan" : "api"} onChange={(e) => savePlan({ on: e.currentTarget.value === "plan" })}>
          <option value="api">The API key</option><option value="plan">Your Claude plan</option>
        </select>
      </Cell>
      <Show when={claude.latest?.on}>
        <Cell field label="Crews' share of your plan" help={<>Crews stop once this much of either limit is used, by you or by them, so the rest is yours.{planUsed() ? ` Used at their last answer: ${planUsed()}.` : ""}</>}>
          <input type="number" inputmode="numeric" min="1" max="100" step="5" value={claude.latest!.share} onChange={(e) => savePlan({ share: Number(e.currentTarget.value) })} /><span class="unit">percent</span>
        </Cell>
        <Cell field label="After that" help="Waiting costs nothing. The API key costs money, within the caps below and each room's own.">
          <select value={claude.latest!.thenApi ? "api" : "wait"} onChange={(e) => savePlan({ thenApi: e.currentTarget.value === "api" })}>
            <option value="wait">Wait until it resets</option><option value="api">Go on with the API key</option>
          </select>
        </Cell>
      </Show>
      <Cell field label="Daily cap, all rooms" help={<>At this, every room stops. 0 leaves it to each room's own cap. Spent today: ${(all()?.spent ?? 0).toFixed(2)}.<Show when={capMsg()}> <span class={capMsg() === "Saved." ? "okmsg" : "fielderr"}>{capMsg()}</span></Show></>}>
        <input type="number" inputmode="decimal" min="0" step="5" value={all()?.limit ?? 0} onChange={(e) => saveCap(Number(e.currentTarget.value))} /><span class="unit">dollars</span>
      </Cell>
      <For each={keyUsage().filter((u) => u.installed)}>{(u) => (
        <Cell label={`Your ${providerName[u.provider]} monthly limit`} wide help={<>Shows what is left and tells you at 80%; it stops nothing. Copy it from <a href="https://platform.claude.com/spending/spend-limits" target="_blank" rel="noreferrer">your spend limits</a>, with day 1. For credits from a Claude plan, use their amount and your billing day. Without the account key, enter what is really left under API usage.<Show when={limitMsg()}> <span class={limitMsg() === "Saved." ? "okmsg" : "fielderr"}>{limitMsg()}</span></Show></>}>
          <input type="number" inputmode="decimal" min="0" step="10" aria-label={`${providerName[u.provider]} monthly limit, in dollars`} value={u.limit} onChange={(e) => saveLimit(u.provider, Number(e.currentTarget.value), u.day)} /><span class="unit">dollars</span>
          <span class="cday"><span class="unit">from day</span><input class="short" type="number" inputmode="numeric" min="1" max="31" step="1" aria-label={`Day of the month ${providerName[u.provider]}'s limit starts over`} value={u.day} onChange={(e) => saveLimit(u.provider, u.limit, Number(e.currentTarget.value))} /><span class="unit">of the month</span></span>
        </Cell>
      )}</For>
    </> },
    { name: "Keys", about: "They are in your Mac's Keychain. orchy never shows one, and none enters a VM.", poor: () => present()?.anthropic === false,
      says: () => (!present() ? "" : !present()!.anthropic ? "Anthropic is missing" : present()!.openai ? "Anthropic and OpenAI" : "Anthropic"), body: () => <>
      <For each={[["anthropic", "Anthropic", "Runs Claude. Every room needs it."], ["openai", "OpenAI", "Optional. Lets the Reviewer and Tech Lead run on another make of model."]] as const}>{([id, name, what]) => (
        <Cell label={name} help={<>{what}<Show when={present() && !present()![id]}><details open={id === "anthropic"}><summary>How to add it</summary><AddKey id={id} /></details></Show></>}>
          <Show when={present()} fallback={<span class="unit">checking…</span>}><b class={present()![id] ? "good" : id === "anthropic" ? "poor" : "none"}>{present()![id] ? "✓ Added" : id === "anthropic" ? "Missing" : "Not added"}</b></Show>
        </Cell>
      )}</For>
      <Cell label="Anthropic account" help={<>Optional. Shows what your whole account has spent, not only orchy.
        <Show when={keyUsage().length && (!keyUsage()[0].admin || keyUsage()[0].problem)}><details open={!!keyUsage()[0].problem}><summary>How to add it</summary>
          Make an <a href="https://platform.claude.com/keys/admin-keys" target="_blank" rel="noreferrer">admin key</a>. If that page isn't found, first choose Convert to team in the Console's <a href="https://platform.claude.com/settings/organization" target="_blank" rel="noreferrer">Organization settings</a>, which is not the Team plan on claude.ai. The key could also manage the account, so give it an expiry; orchy only reads the cost report and your keys' names with it. <AddKey id="anthropic-admin" /></details></Show></>}>
        <b class={keyUsage()[0]?.problem ? "poor" : keyUsage()[0]?.admin ? "good" : "none"}>{keyUsage()[0]?.problem || (keyUsage()[0]?.admin ? "✓ Added" : "Not added")}</b>
      </Cell>
    </> },
    devicesPart,
    { name: "This Mac", about: <>{small() ? "The one orchy runs on." : "How orchy looks here, and how it is set up."}</>, says: () => small() ? `Menu bar item ${inBar() ? "on" : "off"}` : `${theme()[0].toUpperCase() + theme().slice(1)}, text at ${look().size}%`, body: () => <>
      <Show when={!small()}><Cell label="Look" help="Theme, text size, spacing, and which cards Mission control shows. Hold ⌘ to see every shortcut."><b>{theme()[0].toUpperCase() + theme().slice(1)}, text at {look().size}%</b><button class="chip" onClick={openCustomize}>Change</button></Cell></Show>
      <Show when={is.latest}><Cell label="orchy's version" help={version()[1]}><b>{version()[0]}</b></Cell></Show>
      <Cell label="Menu bar" help="What waits on you and how each room is, in your Mac's menu bar.">
        <button class="switch" role="switch" aria-label="Menu bar item" aria-checked={!!inBar()} onClick={async () => { await command({ case: "setMenuBar", value: { on: !inBar() } }); lookAgain(); }}><span /></button><span class="unit">{inBar() ? "On" : "Off"}</span>
      </Cell>
      <Show when={brief()}><Cell label="Setup" help="Its sign-ins, virtual machines and repositories, one step at a time."><button class="chip" onClick={() => want(true)}>Open setup</button></Cell></Show>
    </> },
  ];
  createEffect(() => { if (!small() && view() === "devices") setPart(devicesPart.name); });

  return (
    <Show when={small() && view() === "devices"} fallback={
      <SetPage title="orchy settings" about={<>For every room, and for this Mac. Saved as you change them.<span class="inmenu"> Press ⌘, again to go back.</span></>} parts={small() ? parts.filter((x) => x !== devicesPart) : parts} />}>
      <div class="page setpage"><Sect part={devicesPart} /></div>
    </Show>
  );
}
