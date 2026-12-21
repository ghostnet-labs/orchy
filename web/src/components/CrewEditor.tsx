import { For, Show, createResource, createSignal, onCleanup, onMount } from "solid-js";
import { Effort, Provider, Role } from "../gen/orchy/v1/common_pb";
import { command, keys, models } from "../lib/conn";
import { duty, hue, kilo, roleName, shortModel, stateName } from "../lib/look";
import { room, type Member } from "../lib/state";
import { small } from "../lib/view";
import { hold, holdHere } from "../lib/fresh";

// What a provider's agents start with; orchyd lists the rest, with prices.
const first: Record<number, string> = { [Provider.ANTHROPIC]: "claude-opus-5-6", [Provider.OPENAI]: "gpt-6.3-astra" };
export const [offered] = createResource(models, { initialValue: [] });
const [present] = createResource(keys);
function choicesFor(provider: Provider, current: string) {
  const known = offered().filter((m) => (m.provider === "anthropic") === (provider === Provider.ANTHROPIC))
    .map((m) => ({ id: m.id, label: `${m.name} · $${m.in} in, $${m.out} out · ${m.note}` }));
  // One set earlier, or by hand, stays choosable.
  return current && !known.some((m) => m.id === current) ? [{ id: current, label: current }, ...known] : known;
}
const efforts: [Effort, string][] = [[Effort.LOW, "low"], [Effort.MEDIUM, "medium"], [Effort.HIGH, "high"], [Effort.XHIGH, "xhigh"], [Effort.MAX, "max"]];
// Opus runs at medium or above and Sonnet at high or above; orchyd refuses less.
const least = (model: string) => (model.startsWith("claude-opus-") ? Effort.MEDIUM : model.startsWith("claude-sonnet-") ? Effort.HIGH : Effort.LOW);
export const effortsFor = (model: string) => efforts.filter(([e]) => e >= least(model));
/** The effort, or the nearest one the model runs at. */
export const fit = (model: string, e: Effort) => (effortsFor(model).some(([x]) => x === e) ? e : Math.max(least(model), Effort.MEDIUM) as Effort);
const roles: Role[] = [Role.DIRECTOR, Role.TECH_LEAD, Role.ENGINEER, Role.REVIEWER, Role.OPERATOR];

// Defaults per role, from PLAN's Default numbers. The Tech Lead and Reviewer
// are meant for another model family, and get it once there is an OpenAI key.
const preset: Record<number, { name: string; provider: Provider; model: string; effort: Effort; ctxCap: number; budget: number }> = {
  [Role.DIRECTOR]: { name: "Morgan", provider: Provider.ANTHROPIC, model: "claude-sonnet-5-6", effort: Effort.HIGH, ctxCap: 40_000, budget: 3 },
  [Role.TECH_LEAD]: { name: "Quinn", provider: Provider.ANTHROPIC, model: "claude-opus-5-6", effort: Effort.HIGH, ctxCap: 120_000, budget: 4 },
  [Role.ENGINEER]: { name: "Kai", provider: Provider.ANTHROPIC, model: "claude-opus-5-6", effort: Effort.HIGH, ctxCap: 0, budget: 12 },
  [Role.REVIEWER]: { name: "Rowan", provider: Provider.ANTHROPIC, model: "claude-opus-5-6", effort: Effort.HIGH, ctxCap: 200_000, budget: 5 },
  [Role.OPERATOR]: { name: "Wren", provider: Provider.ANTHROPIC, model: "claude-opus-5-6", effort: Effort.MEDIUM, ctxCap: 200_000, budget: 5 },
};

type Draft = { id: string; name: string; role: Role; provider: Provider; model: string; effort: Effort; budget: number; ctxCap: number; instructions: string; tools: string[]; helperModel: string; helperEffort: Effort };
const draftOf = (m: Member): Draft => ({ id: m.id, name: m.name, role: m.role, provider: m.provider, model: m.model, effort: m.effort, budget: m.budget, ctxCap: m.ctxCap, instructions: m.instructions, tools: m.tools, helperModel: m.helperModel, helperEffort: m.helperEffort });

const providerOf = (model: string) => (!model ? Provider.UNSPECIFIED : model.startsWith("claude-") ? Provider.ANTHROPIC : Provider.OPENAI);
const helpersOf = (x: { helperModel: string; helperEffort: Effort }) => ({ helperModel: x.helperModel, helperEffort: x.helperModel ? x.helperEffort : Effort.UNSPECIFIED, helperProvider: providerOf(x.helperModel) });

/** A member as orchyd takes it. */
export const configOf = (m: Member) => ({
  name: m.name, role: m.role, provider: m.provider, model: m.model, effort: fit(m.model, m.effort),
  budget: { micros: BigInt(Math.round(m.budget * 1e6)) }, contextCapTokens: BigInt(Math.round(m.ctxCap)), parentId: "", instructions: m.instructions, tools: m.tools, ...helpersOf(m),
});

// The crew editor: change anyone's name, role, model, effort, budget and
// context cap, add someone, or remove them. Every change lands as an event,
// and the agent's next call uses it, with no restart.
export default function CrewEditor() {
  const members = () => room.order.map((id) => room.members[id]).filter((m) => m && !m.left && m.role !== Role.PERSON && m.role !== Role.SUBAGENT);
  const subs = (id: string) => room.order.map((x) => room.members[x]).filter((m) => m && !m.left && m.parent === id);
  const [adding, setAdding] = createSignal<Draft | null>(null);

  const startAdd = (role: Role) => {
    const p = { ...preset[role] };
    if (present()?.openai && (role === Role.TECH_LEAD || role === Role.REVIEWER)) Object.assign(p, { provider: Provider.OPENAI, model: first[Provider.OPENAI] });
    const taken = members().some((m) => m.id === p.name.toLowerCase());
    const name = taken ? `${roleName[role]} ${members().filter((m) => m.role === role).length + 1}` : p.name;
    setAdding({ id: name.toLowerCase().replace(/\s+/g, "-"), name, role, provider: p.provider, model: p.model, effort: p.effort, budget: p.budget, ctxCap: p.ctxCap, instructions: "", tools: [], helperModel: "", helperEffort: Effort.UNSPECIFIED });
  };

  return (
    <div class="page crewpage" data-knows>
      <header class="page-head">
        <div>
          <h1>Crew · {room.name}</h1>
          <p>Only for this room: every room has a crew of its own. Changes land at once, from each agent's next model call. Opus is the default, and Sonnet for the Director; prices are per million tokens.</p>
        </div>
        <div style={{ display: "flex", gap: "6px", "flex-wrap": "wrap" }}>
          <span class="hintline">Add</span>
          <For each={roles}>{(r) => <button class="chip" title={duty[r].does} onClick={() => startAdd(r)}>+ {roleName[r]}</button>}</For>
        </div>
      </header>
      <div class="cards">
        <Show when={adding()}>
          <MemberCard draft={adding()!} fresh onDone={() => setAdding(null)} />
        </Show>
        <For each={members()}>{(m) => (
          <MemberCard draft={draftOf(m)} member={m} subs={subs(m.id)} />
        )}</For>
      </div>
    </div>
  );
}

// What was changed and not saved when the page was left, for coming back to.
const unsaved: Record<string, Draft> = {};
hold(() => Object.keys(unsaved).length > 0);

function MemberCard(p: { draft: Draft; member?: Member; subs?: Member[]; fresh?: boolean; onDone?: () => void }) {
  const key = `${room.id} ${p.draft.id}`;
  const [d, setD] = createSignal<Draft>({ ...(!p.fresh && unsaved[key]) || p.draft });
  delete unsaved[key];
  onCleanup(() => { if (!p.fresh && room.members[p.draft.id] && dirty()) unsaved[key] = d(); });
  const [msg, setMsg] = createSignal<{ ok: boolean; text: string } | null>(null);
  const [confirming, setConfirming] = createSignal(false);
  const change = (v: Partial<Draft>) => {
    const x = { ...d(), ...v };
    x.effort = fit(x.model, x.effort);
    if (x.helperModel) x.helperEffort = fit(x.helperModel, x.helperEffort);
    setD(x); setMsg(null);
  };
  const set = <K extends keyof Draft>(k: K, v: Draft[K]) => change({ [k]: v });
  const dirty = () => p.fresh || JSON.stringify(d()) !== JSON.stringify(draftOf(p.member!));
  holdHere(() => !!dirty());
  const colour = () => hue(d().role);

  async function save() {
    const x = d();
    const id = x.id.trim().toLowerCase().replace(/[^a-z0-9-]/g, "-");
    if (!id || !x.name.trim()) { setMsg({ ok: false, text: "Give them a name." }); return; }
    const res = await command({ case: "upsertMember", value: { memberId: id, config: {
      name: x.name.trim(), role: x.role, provider: x.provider, model: x.model.trim(), effort: x.effort,
      budget: { micros: BigInt(Math.round(x.budget * 1e6)) }, contextCapTokens: BigInt(Math.round(x.ctxCap)), parentId: "",
      instructions: x.instructions.trim(), tools: x.tools, ...helpersOf(x),
    } } });
    setMsg({ ok: res.ok, text: res.ok ? "Saved. Their next call uses it." : res.message });
    if (res.ok) p.onDone?.();
  }
  async function remove() {
    const res = await command({ case: "removeMember", value: { memberId: p.member!.id } });
    if (!res.ok) setMsg({ ok: false, text: res.message });
  }

  // On a phone each is a row until tapped, as five of these forms are a long way to scroll.
  const [open, setOpen] = createSignal(!small() || !!p.fresh);
  let card: HTMLElement | undefined;
  onMount(() => { if (p.fresh && small()) card?.scrollIntoView({ block: "start" }); });
  return (
    <Show when={open() || !small()} fallback={
      <button class="mrow alone" aria-expanded="false" onClick={() => setOpen(true)}>
        <span class="tile" style={{ background: colour() }}>{d().name[0] ?? "?"}</span>
        <span class="grow2"><b>{d().name}</b><span class="note one">{roleName[d().role]} · {shortModel(d().model)} · {effortsFor(d().model).find(([e]) => e === d().effort)?.[1]}</span></span>
        <Show when={dirty()}><span class="note warn">Not saved</span></Show><span class="more" /></button>
    }>
    <section ref={card} class="pnl card" style={{ "border-top": `2px solid ${colour()}` }} aria-label={`${d().name}, ${roleName[d().role]}`}>
      <div class="card-head">
        <span class="tile big" style={{ background: colour() }}>{d().name[0] ?? "?"}</span>
        <div style={{ flex: 1, "min-width": 0 }}>
          <input class="name-input" aria-label="Name" value={d().name} onInput={(e) => set("name", e.currentTarget.value)} />
          <div class="m sub">
            {p.fresh ? "new member" : `@${p.member!.id} · ${stateName[p.member!.state]}`}
          </div>
        </div>
        <Show when={small() && !p.fresh}><button class="icbtn" aria-label={`Close ${d().name}`} aria-expanded="true" onClick={() => setOpen(false)}><span class="more up" /></button></Show>
      </div>
      <p class="duty">{duty[d().role]?.does} <span>Never {duty[d().role]?.never}.</span></p>
      <div class="fields">
        <label>Role
          <select value={d().role} onChange={(e) => {
            const role = Number(e.currentTarget.value) as Role;
            change(role === Role.ENGINEER && d().provider === Provider.OPENAI ? { role, provider: Provider.ANTHROPIC, model: first[Provider.ANTHROPIC] } : { role });
          }}>
            <For each={roles}>{(r) => <option value={r}>{roleName[r]}</option>}</For>
          </select>
        </label>
        <label>Provider
          <select value={d().provider} onChange={(e) => {
            const pv = Number(e.currentTarget.value) as Provider;
            change({ provider: pv, model: first[pv] });
          }}>
            <option value={Provider.ANTHROPIC}>Anthropic</option>
            <Show when={d().role !== Role.ENGINEER || d().provider === Provider.OPENAI}><option value={Provider.OPENAI}>OpenAI</option></Show>
          </select>
        </label>
        <label class="wide">Model
          <select value={d().model} onChange={(e) => set("model", e.currentTarget.value)}>
            <For each={choicesFor(d().provider, d().model)}>{(m) => <option value={m.id} selected={m.id === d().model}>{m.label}</option>}</For>
          </select>
          <Show when={d().provider === Provider.OPENAI && present() && !present()!.openai}><span class="hintline">There's no OpenAI key yet, so they can't run. orchy settings says how to add one.</span></Show>
        </label>
        <label class="wide">Effort
          <div class="effort" role="radiogroup" aria-label="Effort">
            <For each={effortsFor(d().model)}>{([e, label]) => (
              <button type="button" role="radio" aria-checked={d().effort === e} onClick={() => set("effort", e)}>{label}</button>
            )}</For>
          </div>
        </label>
        <label>Budget, $/day
          <input type="number" inputmode="decimal" min="0" step="0.5" value={d().budget} onInput={(e) => set("budget", Number(e.currentTarget.value))} />
        </label>
        <label>Context limit, tokens
          <input type="number" inputmode="numeric" min="0" step="1000" value={d().ctxCap} onInput={(e) => set("ctxCap", Number(e.currentTarget.value))} />
          <span class="hintline">{d().role === Role.ENGINEER ? `Sums itself up at ${kilo(Math.max(100_000, d().ctxCap || 200_000))}. Lower is cheaper; higher forgets less. At least 100k, and 0 for the usual 200k.`
            : `Shown up to this much as a turn begins. A turn that grows past ${kilo(Math.max(100_000, d().ctxCap || 200_000))} is summed up.`}</span>
        </label>
        <Show when={d().role !== Role.DIRECTOR}>
          <label class="wide">Helpers run on
            <span class="pair">
              <select value={d().helperModel} onChange={(e) => change({ helperModel: e.currentTarget.value, helperEffort: e.currentTarget.value ? Effort.MEDIUM : Effort.UNSPECIFIED })}>
                <option value="" selected={!d().helperModel}>the same as {d().name || "them"}</option>
                <For each={offered().filter((m) => d().role !== Role.ENGINEER || m.provider === "anthropic")}>{(m) => <option value={m.id} selected={m.id === d().helperModel}>{m.name}</option>}</For>
              </select>
              <Show when={d().helperModel}><select aria-label="Helpers' effort" value={d().helperEffort} onChange={(e) => set("helperEffort", Number(e.currentTarget.value) as Effort)}>
                <For each={effortsFor(d().helperModel)}>{([e, label]) => <option value={e} selected={e === d().helperEffort}>{label}</option>}</For></select></Show>
            </span>
          </label>
        </Show>
        <label class="wide">Your own instructions
          <textarea rows="2" maxlength="8000" placeholder="Anything they in particular should always do" value={d().instructions} onInput={(e) => set("instructions", e.currentTarget.value)} />
          <Show when={d().tools.length}><span class="hintline">Limited to these tools, by its crew file: {d().tools.join(", ")}.</span></Show>
        </label>
        <Show when={p.fresh}>
          <label class="wide">Handle (for @mentions)
            <input value={d().id} autocapitalize="none" autocorrect="off" onInput={(e) => set("id", e.currentTarget.value)} />
          </label>
        </Show>
      </div>
      <Show when={p.subs?.length}>
        <div class="subs">
          <span class="lbl">Subagents</span>
          <For each={p.subs}>{(s) => <span class="m">{s.name} · {s.model.replace(/^claude-/, "")} · {stateName[s.state]}</span>}</For>
        </div>
      </Show>
      <div class="card-foot">
        <Show when={msg()}><span class={msg()!.ok ? "okmsg" : "fielderr"} role={msg()!.ok ? "status" : "alert"}>{msg()!.text}</span></Show>
        <span style={{ flex: 1 }} />
        <Show when={!p.fresh} fallback={<button class="chip" onClick={() => p.onDone?.()}>Cancel</button>}>
          <Show when={confirming()} fallback={<button class="chip danger" onClick={() => setConfirming(true)}>Remove</button>}>
            <span class="fielderr">Their messages stay; open tasks go back to the Director.</span>
            <button class="chip danger" onClick={remove}>Remove {d().name}</button>
            <button class="chip" onClick={() => setConfirming(false)}>Keep</button>
          </Show>
        </Show>
        <button class="approve small" disabled={!dirty()} onClick={save}>{p.fresh ? "Add to crew" : "Save"}</button>
      </div>
    </section>
    </Show>
  );
}
