import { For, Index, Show, createMemo, createSignal } from "solid-js";
import { goalTasks } from "../lib/derive";
import { type Changed } from "../lib/state";
import { small } from "../lib/view";
import { setOpen } from "./Detail";

/** Where a file is now: git writes a move as src/{old => new}/x.go. */
const placeOf = (path: string) => path.replace(/\{.* => (.*)\}/, "$1").replace(/^.* => /, "").replace("//", "/");
const sum = (all: Changed[]) => all.reduce((n, f) => [n[0] + f.added, n[1] + f.removed], [0, 0]);

/** Lines added and removed. A file that isn't text has neither. */
export const Counts = (p: { added: number; removed: number }) => (
  <span class="m counts"><Show when={p.added || p.removed} fallback={<span class="dim">changed</span>}><span class="plus">+{p.added}</span> <span class="minus">−{p.removed}</span></Show></span>
);

/** Files and what was changed in each; past `most` the rest are a tap away. */
export function Files(p: { of: Changed[]; most: number; open?: (path: string) => void }) {
  const [all, setAll] = createSignal(false);
  const shown = () => (all() || p.of.length <= p.most + 1 ? p.of : p.of.slice(0, p.most));
  const name = (path: string) => { const at = path.lastIndexOf("/") + 1; return <span class="path" title={path}><span class="dir">{path.slice(0, at)}</span><span>{path.slice(at)}</span></span>; };
  return (
    <div class="changed">
      <For each={shown()}>{(f) => (
        <Show when={p.open} fallback={<div class="cfile m">{name(f.path)}<Counts {...f} /></div>}>
          <button class="cfile m" onClick={() => p.open!(f.path)}>{name(f.path)}<Counts {...f} /></button>
        </Show>
      )}</For>
      <Show when={shown().length < p.of.length}><button class="linkbtn" onClick={() => setAll(true)}>and {p.of.length - shown().length} more</button></Show>
    </div>
  );
}

type Folder = Changed & { name: string; folders: Record<string, Folder>; files: Changed[] };
type Line = Changed & { name: string; depth: number; folder: boolean };
/** Files under their folders, each folder with the lines changed in it. Click a folder to shut it. */
function Tree(p: { of: Changed[]; open: (path: string) => void }) {
  const [shut, setShut] = createSignal<string[]>([]);
  const lines = createMemo(() => {
    const top: Folder = { path: "", name: "", added: 0, removed: 0, folders: {}, files: [] };
    for (const f of p.of) {
      let at = top;
      for (const name of f.path.split("/").slice(0, -1)) {
        at = at.folders[name] ??= { path: `${at.path}${name}/`, name: `${name}/`, added: 0, removed: 0, folders: {}, files: [] };
        at.added += f.added; at.removed += f.removed;
      }
      at.files.push(f);
    }
    const list = (at: Folder, depth: number): Line[] => [
      ...Object.values(at.folders).sort((a, b) => a.name.localeCompare(b.name)).flatMap((f) => {
        let name = f.name; // a folder with only another in it shares its line
        while (!f.files.length && Object.keys(f.folders).length === 1) { f = Object.values(f.folders)[0]; name += f.name; }
        return [{ path: f.path, name, added: f.added, removed: f.removed, depth, folder: true }, ...(shut().includes(f.path) ? [] : list(f, depth + 1))];
      }),
      ...at.files.sort((a, b) => a.path.localeCompare(b.path)).map((f) => ({ ...f, name: f.path.slice(at.path.length), depth, folder: false })),
    ];
    return list(top, 0);
  });
  const click = (l: Line) => (l.folder ? setShut(shut().includes(l.path) ? shut().filter((x) => x !== l.path) : [...shut(), l.path]) : p.open(l.path));
  return (
    <div class="tree"><Index each={lines()}>{(l) => (
      <button class="cfile m" classList={{ folder: l().folder }} title={l().folder ? l().path : `${l().path}: open the task that changed it last`} aria-expanded={l().folder ? !shut().includes(l().path) : undefined} style={{ "--depth": l().depth }} onClick={() => click(l())}>
        <span class="file">{l().name}</span><Counts added={l().added} removed={l().removed} />
      </button>
    )}</Index></div>
  );
}

// Every file the goal's tasks have changed, as handed in: as a tree, or on a phone the most changed first.
export function Changes() {
  const all = createMemo(() => {
    const by: Record<string, Changed> = {};
    for (const t of goalTasks()) for (const f of t.changed) {
      const path = placeOf(f.path), x = (by[path] ??= { path, added: 0, removed: 0 });
      x.added += f.added; x.removed += f.removed;
    }
    return Object.values(by).sort((a, b) => b.added + b.removed - a.added - a.removed || a.path.localeCompare(b.path));
  });
  const show = (path: string) => setOpen({ task: goalTasks().filter((t) => t.changed.some((f) => placeOf(f.path) === path)).at(-1)!.id });
  return (
    <Show when={all().length}>
      <section class="pnl filescard" style={{ padding: "12px 14px" }} aria-label="Files changed">
        <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Files changed {all().length}</span><Counts added={sum(all())[0]} removed={sum(all())[1]} /></div>
        <Show when={small()} fallback={<Tree of={all()} open={show} />}><Files of={all()} most={8} open={show} /></Show>
      </section>
    </Show>
  );
}
