import { For, Show, createResource, createSignal } from "solid-js";
import { Isolation, Role, type Effort } from "../gen/orchy/v1/common_pb";
import { createRoom, keys, online, rooms, startsWith, type StartsAs } from "../lib/conn";
import { hue, roleName } from "../lib/look";
import { effortsFor, fit, offered } from "./CrewEditor";
import { Archived } from "./Archive";
import { RepoPick, type Repo } from "./RepoPick";
import { focusComposer } from "./Stream";
import { home, setView } from "../lib/view";

// Making a room: the repository its crew works on, picked from those on the Mac,
// a name, and the kind of VM the work happens in. With a repository it starts with Morgan, Kai and Rowan.
export default function NewRoom() {
  const [error, setError] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [present] = createResource(keys);
  const [mac, setMac] = createSignal(false);
  const [like, setLike] = createSignal("");
  const [repo, setRepo] = createSignal<Repo>({ url: "", branch: "", name: "" });
  const [web, setWeb] = createSignal(false);
  const [usual] = createResource(() => ({ like: like(), repo: !!repo().url, sites: web() }), startsWith, { initialValue: [] });
  const [changed, setChanged] = createSignal<Record<string, { model: string; effort: Effort }>>({});
  const crew = (): StartsAs[] => usual.latest.map((m) => ({ ...m, ...(changed()[m.id] ?? { effort: fit(m.model, m.effort) }) }));
  const run = (m: StartsAs, model: string, effort: Effort) => setChanged({ ...changed(), [m.id]: { model, effort: fit(model, effort) } });
  // An Engineer's coding tool is Anthropic's; the others can use OpenAI once there is a key.
  const choices = (m: StartsAs) => {
    const list = offered().filter((x) => x.provider === "anthropic" || (m.role !== Role.ENGINEER && present()?.openai)).map((x) => ({ id: x.id, name: `${x.name} · $${x.in} in, $${x.out} out` }));
    return list.some((x) => x.id === m.model) ? list : [{ id: m.model, name: `${offered().find((x) => x.id === m.model)?.name ?? m.model}${m.model.startsWith("claude-") || present()?.openai ? "" : " · needs an OpenAI key"}` }, ...list];
  };
  const codes = () => crew().some((m) => m.role === Role.ENGINEER), inVM = () => codes() || crew().some((m) => m.role === Role.OPERATOR);
  let name!: HTMLInputElement, sites!: HTMLInputElement;
  let named = false; // the person wrote the name; until then it is the repository's
  const choose = (r: Repo) => { if (!named && r.name !== repo().name) name.value = r.name; setRepo(r); setError(""); };

  async function submit(e: Event) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    const failed = await createRoom(name.value.trim(), repo().url, repo().branch, mac() && codes() ? Isolation.MACOS_VM : Isolation.LINUX_VM, like(),
      sites.value.toLowerCase().split(/[\s,]+/).map((s) => s.replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, "")).filter(Boolean), crew());
    setBusy(false);
    setError(failed);
    if (!failed) { setView(home()); queueMicrotask(() => focusComposer()); }
  }

  return (
    <div class="page">
      <section class="pnl" style={{ "max-width": "620px", padding: "20px 22px" }} aria-labelledby="new-room">
        <h1 id="new-room" style={{ margin: "0 0 4px", "font-size": "18px" }}>New room</h1>
        <p style={{ margin: "0 0 16px", color: "var(--fg-3)" }}>
          Morgan plans, Kai writes the code in a VM, Rowan checks it. Without a repository it's just you and Morgan. Name a website or more, and Wren can use them for you in a browser of its own.
        </p>
        <form onSubmit={submit} class="newroom">
          <RepoPick none="None, just you and Morgan" pick={choose} />
          <label><span>Name</span><input ref={name} required maxlength="63" autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="my-app" onInput={(e) => { named = !!e.currentTarget.value; }} /></label>
          <label><span>Websites</span><input ref={sites} autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="example.com (optional)" class="m" onInput={(e) => setWeb(!!e.currentTarget.value.trim())} /></label>
          <Show when={rooms().length}>
            <label><span>Crew and settings</span>
              <select value={like()} onChange={(e) => { setLike(e.currentTarget.value); setChanged({}); }}>
                <option value="">The usual: {["Morgan", ...(repo().url ? ["Kai", "Rowan"] : []), ...(web() ? ["Wren"] : [])].join(", ")}</option>
                <For each={rooms()}>{(r) => <option value={r.id}>The same as {r.name}</option>}</For>
              </select>
            </label>
          </Show>
          <Show when={crew().length}>
            <div role="group" aria-labelledby="runs-on">
              <span class="lbl2" id="runs-on">What each runs on, in dollars per million tokens. You can change it later in Room settings.</span>
              <div class="runson"><For each={crew()}>{(m) => (
                <div>
                  <span class="tile" aria-hidden="true" style={{ background: hue(m.role) }}>{m.name[0]}</span>
                  <span class="who"><b>{m.name}</b><span class="note">{roleName[m.role]}</span></span>
                  <select aria-label={`${m.name}'s model`} onChange={(e) => run(m, e.currentTarget.value, m.effort)}><For each={choices(m)}>{(x) => <option value={x.id} selected={x.id === m.model}>{x.name}</option>}</For></select>
                  <select aria-label={`${m.name}'s effort`} onChange={(e) => run(m, m.model, Number(e.currentTarget.value) as Effort)}><For each={effortsFor(m.model)}>{([e, label]) => <option value={e} selected={e === m.effort}>{label}</option>}</For></select>
                </div>
              )}</For></div>
            </div>
          </Show>
          <Show when={codes()}><div>
            <span class="lbl2" id="vm-kind">Work happens in</span>
            <div class="effort" role="radiogroup" aria-labelledby="vm-kind">
              <button type="button" role="radio" aria-checked={!mac()} onClick={() => setMac(false)}>Linux VM</button>
              <button type="button" role="radio" aria-checked={mac()} onClick={() => setMac(true)}>macOS VM</button>
            </div>
          </div></Show>
          <Show when={inVM()}><p class="note">The VM can't reach the internet or the files on your Mac, only the usual package sites (npm, Go, PyPI, crates.io, RubyGems), which you can turn off in Room settings. Your clone is only read.</p></Show>
          <Show when={present() && !present()!.anthropic}>
            <p class="err" role="alert">orchy has no Anthropic key yet. orchy settings shows the command that adds it.</p>
          </Show>
          <Show when={error()}><p class="err" role="alert">{error()}</p></Show>
          <button type="submit" class="approve" disabled={busy() || !online()}>{busy() ? "Making it…" : "Make the room"}</button>
        </form>
      </section>
      <Archived />
    </div>
  );
}
