import { For, Show, createResource, createSignal } from "solid-js";
import { repos, type RepoHere } from "../lib/conn";
import { small } from "../lib/view";

const elsewhere = "elsewhere";
export type Repo = { url: string; branch: string; name: string };

// Picking a repository: those on the Mac, the last worked on first, or a folder
// or address typed in. The branch comes with it.
export function RepoPick(p: { none?: string; pick: (r: Repo) => void }) {
  const [found] = createResource(repos);
  const [at, setAt] = createSignal(""); // a path, elsewhere, or none
  const [typed, setTyped] = createSignal("");
  const [branch, setBranch] = createSignal("");
  const lately = () => [...(found() ?? [])].sort((a, b) => b.last - a.last).slice(0, 6);
  const rest = () => found()?.filter((r) => !lately().includes(r)) ?? [];
  const picked = () => found()?.find((r) => r.path === at());
  const Group = (g: { label: string; of: RepoHere[] }) => <Show when={g.of.length}><optgroup label={g.label}><For each={g.of}>{(r) => <option value={r.path}>{r.name}, in {r.path.slice(0, -r.name.length - 1)}</option>}</For></optgroup></Show>;
  const tell = () => p.pick({ url: at() === elsewhere ? typed().trim() : at(), branch: branch().trim(), name: picked()?.name ?? "" });
  return (
    <>
      <label><span>Repository</span>
        <select value={at()} onChange={(e) => { setAt(e.currentTarget.value); setBranch(picked()?.branch ?? ""); tell(); }} autofocus={!small()}>
          <option value="" disabled={!p.none && !found.loading}>{found.loading ? "Looking for your repositories…" : p.none ?? "Pick one"}</option>
          <Group label="Worked on lately" of={lately()} />
          <Group label="The rest, by name" of={rest()} />
          <option value={elsewhere}>Another folder, or an address…</option>
        </select>
      </label>
      <Show when={at() === elsewhere}>
        <label><span>Its folder or address</span><input value={typed()} onInput={(e) => { setTyped(e.currentTarget.value); tell(); }} required autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="~/code/my-app or https://github.com/you/my-app" class="m" /></label>
      </Show>
      <Show when={at()}>
        <label><span>Finished work goes to this branch</span>
          <Show when={picked()} fallback={<input value={branch()} onInput={(e) => { setBranch(e.currentTarget.value); tell(); }} autocomplete="off" autocapitalize="none" autocorrect="off" placeholder="its main branch" class="m" />}>
            {(r) => <select value={branch()} onChange={(e) => { setBranch(e.currentTarget.value); tell(); }}><For each={r().branches}>{(b) => <option value={b} selected={b === r().branch}>{b}</option>}</For></select>}
          </Show>
        </label>
      </Show>
    </>
  );
}
