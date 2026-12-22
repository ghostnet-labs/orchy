import { For, Show, createEffect, createMemo, createResource, createRoot, createSignal, on } from "solid-js";
import { Effort, Provider, Role } from "../gen/orchy/v1/common_pb";
import { command, keys, models } from "../lib/conn";
import { duty, hue, kilo, roleName, shortModel, stateName } from "../lib/look";
import { room, type Member } from "../lib/state";
import { openPart } from "../lib/view";
import { hold } from "../lib/fresh";
import { Cell, type Part } from "./Sect";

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

const members = () => room.order.map((id) => room.members[id]).filter((m) => m && !m.left && m.role !== Role.PERSON && m.role !== Role.SUBAGENT);
const isMember = (id: string) => members().some((m) => m.id === id);

// What was changed and isn't saved, by room and member, and someone who isn't
// added yet. It is kept while other pages are open, until it is what orchyd has too.
const NEW = "new";
const [drafts, setDrafts] = createSignal<Record<string, Draft>>({});
const at = (id: string) => `${room.id} ${id}`;
const keep = (key: string, d: Draft) => setDrafts({ ...drafts(), [key]: d });
const drop = (key: string) => setDrafts(Object.fromEntries(Object.entries(drafts()).filter(([k]) => k !== key)));
hold(() => Object.keys(drafts()).length > 0);
createRoot(() => createEffect(() => {
  for (const [key, d] of Object.entries(drafts())) {
    const m = key === at(d.id) ? room.members[d.id] : undefined;
    if (m && (m.left || JSON.stringify(d) === JSON.stringify(draftOf(m)))) drop(key);
  }
}));

/** Who has changes that aren't saved. */
export const crewChanged = () => members().filter((m) => drafts()[at(m.id)]);
export const undoCrew = () => crewChanged().forEach((m) => drop(at(m.id)));
/** Goes up with each change someone makes. */
export const [crewEdits, setCrewEdits] = createSignal(0);

const save = (x: Draft) => command({ case: "upsertMember", value: { memberId: x.id, config: {
  name: x.name, role: x.role, provider: x.provider, model: x.model, effort: x.effort,
  budget: { micros: BigInt(Math.round(x.budget * 1e6)) }, contextCapTokens: BigInt(Math.round(x.ctxCap)), parentId: "",
  instructions: x.instructions, tools: x.tools, ...helpersOf(x),
} } });
const tidy = (x: Draft): Draft => ({ ...x, name: x.name.trim(), instructions: x.instructions.trim(), ctxCap: Math.round(x.ctxCap) });

/** Saves everyone's changes, and says what was wrong with the first that was refused. */
export async function saveCrew() {
  for (const m of crewChanged()) {
    const key = at(m.id), x = tidy(drafts()[key]);
    keep(key, x);
    const r = x.name ? await save(x) : { ok: false, message: "give them a name" };
    if (!r.ok) return `${m.name}: ${r.message}`;
  }
  return "";
}

function start(role: Role) {
  const p = { ...preset[role] };
  if (present()?.openai && (role === Role.TECH_LEAD || role === Role.REVIEWER)) Object.assign(p, { provider: Provider.OPENAI, model: first[Provider.OPENAI] });
  const taken = members().some((m) => m.id === p.name.toLowerCase());
  const name = taken ? `${roleName[role]} ${members().filter((m) => m.role === role).length + 1}` : p.name;
  keep(at(NEW), { id: name.toLowerCase().replace(/\s+/g, "-"), name, role, provider: p.provider, model: p.model, effort: p.effort, budget: p.budget, ctxCap: p.ctxCap, instructions: "", tools: [], helperModel: "", helperEffort: Effort.UNSPECIFIED });
  openPart(`Crew/${NEW}`);
}

const modelName = (id: string) => offered().find((m) => m.id === id)?.name ?? shortModel(id);
const effortName = (e: Effort) => efforts.find(([x]) => x === e)?.[1] ?? "";
const Tile = (p: { d: { name: string; role: Role } }) => <span class="tile big" style={{ background: hue(p.d.role) }}>{p.d.name[0] ?? "?"}</span>;

// Everyone in the room, and a way to add someone.
function CrewList() {
  const Who = (p: { id: string; d: Draft; note: string }) => (
    <button class="member" onClick={() => openPart(`Crew/${p.id}`)}>
      <Tile d={p.d} />
      <span><b>{p.d.name}</b><span class="hintline">{roleName[p.d.role]}</span></span>
      <span class="runs"><span>{modelName(p.d.model)}</span><span class="hintline" classList={{ changed: !!p.note }}>{p.note || effortName(p.d.effort)}</span></span>
      <span class="more on" />
    </button>
  );
  return <>
    <For each={members()}>{(m) => <Who id={m.id} d={drafts()[at(m.id)] ?? draftOf(m)} note={drafts()[at(m.id)] ? "Not saved yet" : ""} />}</For>
    <Show when={drafts()[at(NEW)]}>{(d) => <Who id={NEW} d={d()} note="Not added yet" />}</Show>
    <Show when={!drafts()[at(NEW)]}><Cell label="Add someone" wide><For each={roles}>{(r) => <button class="chip" title={duty[r].does} onClick={() => start(r)}>+ {roleName[r]}</button>}</For></Cell></Show>
  </>;
}

/** The crew, in Room settings: a list, and each member's own settings. Every change lands as an event, and the agent's next call uses it, with no restart. */
export const crewPart: Part = {
  name: "Crew", about: "Who works in this room, and what each runs on. A change counts from their next model call.",
  says: () => members().map((m) => m.name).join(", ") || "Nobody yet", changed: () => crewChanged().length > 0,
  body: () => <CrewList />,
  inner: { has: (id) => (id === NEW ? !!drafts()[at(NEW)] : isMember(id)), part: memberPart },
};

function memberPart(id: string) {
  const fresh = id === NEW;
  const d = createMemo<Draft>((was) => drafts()[at(id)] ?? (room.members[id] ? draftOf(room.members[id]) : was!));
  return {
    get name() { return d().name || "New member"; },
    icon: () => <Tile d={d()} />,
    about: <>{roleName[d().role]}. {duty[d().role]?.does} Never {duty[d().role]?.never}.</>,
    body: () => <MemberSettings id={id} fresh={fresh} d={d()} />,
  };
}

function MemberSettings(p: { id: string; fresh: boolean; d: Draft }) {
  const [msg, setMsg] = createSignal("");
  const [confirming, setConfirming] = createSignal(false);
  createEffect(on(() => room.id, () => { setMsg(""); setConfirming(false); }));
  const subs = () => room.order.map((x) => room.members[x]).filter((m) => m && !m.left && m.parent === p.id);
  const change = (v: Partial<Draft>) => {
    const x = { ...p.d, ...v };
    if (x.role === Role.ENGINEER && x.provider === Provider.OPENAI && p.d.role !== Role.ENGINEER) Object.assign(x, { provider: Provider.ANTHROPIC, model: first[Provider.ANTHROPIC] });
    x.effort = fit(x.model, x.effort);
    if (x.helperModel) x.helperEffort = fit(x.helperModel, x.helperEffort);
    keep(at(p.id), x); setMsg(""); setCrewEdits(crewEdits() + 1);
  };
  async function add() {
    const x = tidy(p.d);
    x.id = x.id.trim().toLowerCase().replace(/[^a-z0-9-]/g, "-");
    if (!x.id || !x.name) { setMsg("Give them a name and a handle."); return; }
    if (isMember(x.id)) { setMsg(`@${x.id} is someone else here. Give them another handle.`); return; }
    const r = await save(x);
    if (r.ok) leave(); else setMsg(r.message);
  }
  const leave = () => { drop(at(p.id)); openPart("Crew"); };
  async function remove() {
    const r = await command({ case: "removeMember", value: { memberId: p.id } });
    if (r.ok) leave(); else setMsg(r.message);
  }
  const sums = () => kilo(Math.max(100_000, p.d.ctxCap || 200_000));
  // An Engineer runs on Claude only, unless one was set otherwise.
  const makes = () => ([[Provider.ANTHROPIC, "Anthropic"], [Provider.OPENAI, "OpenAI"]] as [Provider, string][]).filter(([v]) => v === Provider.ANTHROPIC || p.d.role !== Role.ENGINEER || p.d.provider === v);
  return <>
    <Cell field label="Name"><input value={p.d.name} autocomplete="off" onInput={(e) => change({ name: e.currentTarget.value })} /></Cell>
    <Show when={p.fresh}><Cell field label="Handle" help="For @mentions. It stays as it is once they are added."><input class="m" value={p.d.id} autocomplete="off" autocapitalize="none" autocorrect="off" onInput={(e) => change({ id: e.currentTarget.value })} /></Cell></Show>
    <Cell field label="Role"><select onChange={(e) => change({ role: Number(e.currentTarget.value) as Role })}><For each={roles}>{(r) => <option value={r} selected={r === p.d.role}>{roleName[r]}</option>}</For></select></Cell>
    <Cell field wide label="Model" help={<>Prices are in dollars per million tokens.<Show when={p.d.provider === Provider.OPENAI && present() && !present()!.openai}> <span class="fielderr">There's no OpenAI key yet, so they can't run. orchy settings says how to add one.</span></Show></>}>
      <select onChange={(e) => { const model = e.currentTarget.value; change({ model, provider: providerOf(model) }); }}>
        <For each={makes()}>{([v, name]) => <optgroup label={name}><For each={choicesFor(v, v === p.d.provider ? p.d.model : "")}>{(m) => <option value={m.id} selected={m.id === p.d.model}>{m.label}</option>}</For></optgroup>}</For>
      </select>
    </Cell>
    <Cell wide label="Effort" help="How long they think. More costs more.">
      <div class="effort" role="radiogroup" aria-label="Effort"><For each={effortsFor(p.d.model)}>{([e, label]) => <button type="button" role="radio" aria-checked={p.d.effort === e} onClick={() => change({ effort: e })}>{label}</button>}</For></div>
    </Cell>
    <Cell field label="Budget"><input type="number" inputmode="decimal" min="0" step="0.5" value={p.d.budget} onInput={(e) => change({ budget: Number(e.currentTarget.value) })} /><span class="unit">dollars a day</span></Cell>
    <Cell field label="Context limit" help={p.d.role === Role.ENGINEER ? `Sums itself up at ${sums()}. Lower is cheaper; higher forgets less. At least 100k, and 0 for the usual 200k.` : `Shown up to this much as a turn begins. A turn that grows past ${sums()} is summed up.`}>
      <input type="number" inputmode="numeric" min="0" step="1000" value={p.d.ctxCap} onInput={(e) => change({ ctxCap: Number(e.currentTarget.value) })} /><span class="unit">tokens</span></Cell>
    <Show when={p.d.role !== Role.DIRECTOR}>
      <Cell label="Helpers run on" wide>
        <select aria-label="Helpers' model" onChange={(e) => change({ helperModel: e.currentTarget.value, helperEffort: e.currentTarget.value ? Effort.MEDIUM : Effort.UNSPECIFIED })}>
          <option value="" selected={!p.d.helperModel}>The same as {p.d.name || "them"}</option>
          <For each={offered().filter((m) => p.d.role !== Role.ENGINEER || m.provider === "anthropic")}>{(m) => <option value={m.id} selected={m.id === p.d.helperModel}>{m.name}</option>}</For>
        </select>
        <Show when={p.d.helperModel}><select aria-label="Helpers' effort" onChange={(e) => change({ helperEffort: Number(e.currentTarget.value) as Effort })}>
          <For each={effortsFor(p.d.helperModel)}>{([e, label]) => <option value={e} selected={e === p.d.helperEffort}>{label}</option>}</For></select></Show>
      </Cell>
    </Show>
    <Cell field wide label="Your own instructions" help={p.d.tools.length ? `Limited to these tools, by its crew file: ${p.d.tools.join(", ")}.` : undefined}>
      <textarea rows="3" maxlength="8000" placeholder="Anything they in particular should always do" value={p.d.instructions} onInput={(e) => change({ instructions: e.currentTarget.value })} /></Cell>
    <Show when={subs().length}><Cell label="Helpers now"><b>{subs().map((s) => `${s.name}, ${stateName[s.state].toLowerCase()}`).join(" · ")}</b></Cell></Show>
    <Show when={!p.fresh} fallback={<div class="acts"><button class="chip" onClick={leave}>Cancel</button><button class="approve small" onClick={add}>Add to the crew</button></div>}>
      <Cell label={`Remove ${room.members[p.id]?.name}`} help="Their messages stay; open tasks go back to the Director.">
        <Show when={confirming()} fallback={<button class="chip danger" onClick={() => setConfirming(true)}>Remove…</button>}>
          <button class="chip danger" onClick={remove}>Remove them</button><button class="chip" onClick={() => setConfirming(false)}>Keep</button></Show>
      </Cell>
    </Show>
    <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
  </>;
}
