import { For, Show, createResource, createSignal, onCleanup, onMount } from "solid-js";
import { coming, drop, fileURL, isPicture, sizeOf, type Attached } from "../lib/attach";

const [seen, setSeen] = createSignal<Attached | null>(null);
const readable = (f: Attached) => isPicture(f.type) || f.type.startsWith("text/");

/** What came with a message. A picture or a text opens over the page. */
export const Sent = (p: { of: Attached[] }) => (
  <div class="sentfiles"><For each={p.of}>{(f) => (
    <Show when={isPicture(f.type)} fallback={<button class="filechip" disabled={!readable(f)} onClick={() => setSeen(f)}><b>{f.name}</b><span class="m">{sizeOf(f.size)}</span></button>}>
      <button class="thumb" aria-label={`Open ${f.name}`} title={f.name} onClick={() => setSeen(f)}><img src={fileURL(f.id)} alt={f.name} loading="lazy" /></button>
    </Show>
  )}</For></div>
);

/** What will go with the message being written. */
export const Coming = () => (
  <Show when={coming().length}>
    <div class="coming"><For each={coming()}>{(f) => (
      <div class="filechip" classList={{ bad: !!f.bad }}>
        <Show when={f.id && isPicture(f.type)}><img src={fileURL(f.id)} alt="" /></Show>
        <span class="what"><b>{f.name}</b><span class="m">{f.bad || (f.busy ? "Adding…" : sizeOf(f.size))}</span></span>
        <button type="button" aria-label={`Take ${f.name} off`} onClick={() => drop(f.key)}>×</button>
      </div>
    )}</For></div>
  </Show>
);

export function Viewer() {
  const [text] = createResource(() => { const f = seen(); return f && !isPicture(f.type) ? f : null; }, (f) => fetch(fileURL(f.id)).then((r) => r.text()));
  onMount(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape" && seen()) { e.stopPropagation(); setSeen(null); } };
    addEventListener("keydown", esc, true);
    onCleanup(() => removeEventListener("keydown", esc, true));
  });
  return (
    <Show when={seen()}>{(f) => (
      <div class="viewer" role="dialog" aria-modal="true" aria-label={f().name} onClick={(e) => { if (e.target === e.currentTarget) setSeen(null); }}>
        <header><b>{f().name}</b><button class="chip" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => setSeen(null)}>Close</button></header>
        <Show when={isPicture(f().type)} fallback={<pre class="block">{text()}</pre>}><img src={fileURL(f().id)} alt={f().name} onClick={() => setSeen(null)} /></Show>
      </div>
    )}</Show>
  );
}
