import { For, Show, createResource, createSignal } from "solid-js";
import { Isolation } from "../gen/orchy/v1/common_pb";
import { createRoom, keys, online, repos, rooms, type RepoHere } from "../lib/conn";
import { Archived } from "./Archive";
import { focusComposer } from "./Stream";
import { home, setView, small } from "../lib/view";

const elsewhere = "elsewhere";

// Making a room: the repository its crew works on, picked from those on the Mac,
// a name, and the kind of VM the work happens in. With a repository it starts with Morgan, Kai and Rowan.
export default function NewRoom() {
  const [error, setError] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [present] = createResource(keys);
  const [mac, setMac] = createSignal(false);
  const [like, setLike] = createSignal("");
  const [found] = createResource(repos);
  const [pick, setPick] = createSignal(""); // a path, elsewhere, or none
  const [branch, setBranch] = createSignal("");
  const lately = () => [...(found() ?? [])].sort((a, b) => b.last - a.last).slice(0, 6);
  const rest = () => found()?.filter((r) => !lately().includes(r)) ?? [];
  const Repos = (p: { label: string; of: RepoHere[] }) => <Show when={p.of.length}><optgroup label={p.label}><For each={p.of}>{(r) => <option value={r.path}>{r.name}, in {r.path.slice(0, -r.name.length - 1)}</option>}</For></optgroup></Show>;
  const picked = () => found()?.find((r) => r.path === pick());
  let name!: HTMLInputElement, repo!: HTMLInputElement, sites!: HTMLInputElement;
  let named = false; // the person wrote the name; until then it is the repository's
  const choose = (path: string) => {
    setPick(path);
    setBranch(picked()?.branch ?? "");
    if (!named) name.value = picked()?.name ?? "";
    setError("");
  };

  async function submit(e: Event) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    const failed = await createRoom(name.value.trim(), pick() === elsewhere ? repo.value.trim() : pick(), branch().trim(), mac() ? Isolation.MACOS_VM : Isolation.LINUX_VM, like(),
      sites.value.toLowerCase().split(/[\s,]+/).map((s) => s.replace(/^https?:\/\//, "").replace(/^www\./, "").replace(/\/.*$/, "")).filter(Boolean));
    setBusy(false);
    setError(failed);
    if (!failed) { setView(home()); queueMicrotask(() => focusComposer()); }
  }

  return (
    <div class="page">
      <section class="pnl" style={{ "max-width": "620px", padding: "20px 22px" }} aria-labelledby="new-room">
        <h1 id="new-room" style={{ margin: "0 0 4px", "font-size": "18px" }}>New room</h1>
        <p style={{ margin: "0 0 16px", color: "var(--fg-3)" }}>
          Morgan plans, Kai writes the code in a VM, Rowan checks it{present()?.openai ? ". Rowan runs on OpenAI, the others on Claude Opus 5.5" : ", all on Claude Opus 5.5"}. Without a repository it's just you and Morgan. Name a website or more, and Wren can use them for you in a browser of its own.
        </p>
        <form onSubmit={submit} class="newroom">
          <label><span>Repository</span>
            <select value={pick()} onChange={(e) => choose(e.currentTarget.value)} autofocus={!small()}>
              <option value="">{found.loading ? "Looking for your repositories…" : "None, just you and Morgan"}</option>
              <Repos label="Worked on lately" of={lately()} />
              <Repos label="The rest, by name" of={rest()} />
              <option value={elsewhere}>Another folder, or an address…</option>
            </select>
          </label>
          <Show when={pick() === elsewhere}>
            <label><span>Its folder or address</span><input ref={repo} required autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="~/code/my-app or https://github.com/you/my-app" class="m" /></label>
          </Show>
          <Show when={pick()}>
            <label><span>Finished work goes to this branch</span>
              <Show when={picked()} fallback={<input value={branch()} onInput={(e) => setBranch(e.currentTarget.value)} autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="its main branch" class="m" />}>
                {(r) => <select value={branch()} onChange={(e) => setBranch(e.currentTarget.value)}><For each={r().branches}>{(b) => <option value={b} selected={b === r().branch}>{b}</option>}</For></select>}
              </Show>
            </label>
          </Show>
          <label><span>Name</span><input ref={name} required maxlength="63" autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="my-app" onInput={(e) => { named = !!e.currentTarget.value; }} /></label>
          <label><span>Websites</span><input ref={sites} autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="example.com (optional)" class="m" /></label>
          <Show when={rooms().length}>
            <label><span>Crew and settings</span>
              <select value={like()} onChange={(e) => setLike(e.currentTarget.value)}>
                <option value="">The usual: Morgan, Kai and Rowan</option>
                <For each={rooms()}>{(r) => <option value={r.id}>The same as {r.name}</option>}</For>
              </select>
            </label>
          </Show>
          <div>
            <span class="lbl2" id="vm-kind">Work happens in</span>
            <div class="effort" role="radiogroup" aria-labelledby="vm-kind">
              <button type="button" role="radio" aria-checked={!mac()} onClick={() => setMac(false)}>Linux VM</button>
              <button type="button" role="radio" aria-checked={mac()} onClick={() => setMac(true)}>macOS VM</button>
            </div>
          </div>
          <p class="note">The VM can reach nothing but orchyd: no internet, no files on your Mac. Package registries are off until you allow them in Settings. Your clone is only read.</p>
          <Show when={present() && !present()!.anthropic}>
            <p class="err" role="alert">orchy has no Anthropic key yet. Settings shows the command that adds it.</p>
          </Show>
          <Show when={error()}><p class="err" role="alert">{error()}</p></Show>
          <button type="submit" class="approve" disabled={busy() || !online()}>{busy() ? "Making it…" : "Make the room"}</button>
        </form>
      </section>
      <Archived />
    </div>
  );
}
