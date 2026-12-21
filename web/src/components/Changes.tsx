import { For, Show, createMemo, createSignal } from "solid-js";
import { goalTasks } from "../lib/derive";
import { type Changed } from "../lib/state";
import { setOpen } from "./Detail";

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

// Every file the goal's tasks have changed, as handed in, the most changed first.
export function Changes() {
  const all = createMemo(() => {
    const by: Record<string, Changed> = {};
    for (const t of goalTasks()) for (const f of t.changed) {
      const x = (by[f.path] ??= { path: f.path, added: 0, removed: 0 });
      x.added += f.added; x.removed += f.removed;
    }
    return Object.values(by).sort((a, b) => b.added + b.removed - a.added - a.removed || a.path.localeCompare(b.path));
  });
  const last = (path: string) => goalTasks().filter((t) => t.changed.some((f) => f.path === path)).at(-1);
  return (
    <Show when={all().length}>
      <section class="pnl" style={{ padding: "12px 14px" }} aria-label="Files changed">
        <div class="pnl-head" style={{ "margin-bottom": "6px" }}><span class="lbl">Files changed {all().length}</span><Counts added={sum(all())[0]} removed={sum(all())[1]} /></div>
        <Files of={all()} most={8} open={(path) => setOpen({ task: last(path)!.id })} />
      </section>
    </Show>
  );
}
