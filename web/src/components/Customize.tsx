import { For, Show, createSignal, onCleanup, onMount } from "solid-js";
import { all, apart, cards, change, look, ownLook, setTheme, theme, usual, type Card } from "../lib/theme";
import { room } from "../lib/state";
import { panel } from "../lib/steps";
import { small } from "../lib/view";

const [shown, setShown] = createSignal(false);
export const openCustomize = () => setShown(true);

// Customize: the theme, text size and spacing, and which cards are where.
// Every change shows at once and is kept in this browser.
export default function Customize() {
  const [held, setHeld] = createSignal<Card | null>(null);
  panel("look", shown, setShown, false);
  onMount(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === "Escape" && shown()) setShown(false); };
    addEventListener("keydown", esc);
    onCleanup(() => removeEventListener("keydown", esc));
  });
  const place = (card: Card, col: number, at: number) => {
    const columns = look().columns.map((c) => c.filter((x) => x !== card));
    columns[col].splice(at, 0, card);
    change({ columns });
  };
  const toggle = (c: Card) => change({ hidden: look().hidden.includes(c) ? look().hidden.filter((x) => x !== c) : [...look().hidden, c] });
  return (
    <Show when={shown()}>
      <aside class="drawer custom" role="dialog" aria-label="Customize">
        <button class="close" aria-label="Close" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => setShown(false)}>×</button>
        <header><h2>{small() ? "Look and text size" : "Customize"}</h2><p class="facts m">kept in this browser</p></header>
        <section><span class="lbl">Theme</span>
          <div class="themes" role="radiogroup" aria-label="Theme"><For each={Object.entries(all())}>{([name, c]) => (
            <button role="radio" aria-checked={theme() === name} onClick={() => setTheme(name)} style={{ background: c.bg, color: c.fg, "border-color": theme() === name ? c.lime : c["line-strong"] }}>
              <span class="dots"><For each={["lime", "green", "violet", "orange", "pink"]}>{(k) => <i style={{ background: c[k] }} />}</For></span>{name[0].toUpperCase() + name.slice(1)}
            </button>
          )}</For></div>
          <p class="hintline">For one of your own, put the colours you want to change in theme.json in orchy's data folder, named as in design/themes.json.</p>
        </section>
        <section class="two">
          <div><span class="lbl">Text size</span><div class="effort" role="radiogroup" aria-label="Text size"><For each={[90, 100, 110, 125]}>{(n) => <button role="radio" aria-checked={look().size === n} onClick={() => change({ size: n })}>{n}%</button>}</For></div></div>
          <div><span class="lbl">Spacing</span><div class="effort" role="radiogroup" aria-label="Spacing"><button role="radio" aria-checked={!look().compact} onClick={() => change({ compact: false })}>roomy</button><button role="radio" aria-checked={look().compact} onClick={() => change({ compact: true })}>compact</button></div></div>
        </section>
        <Show when={!small()}><section><span class="lbl">Cards</span>
          <div class="cardcols"><For each={look().columns}>{(list, col) => (
            <div onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); if (held()) place(held()!, col(), list.length); setHeld(null); }}>
              <span class="m hintline">{["left", "middle", "right"][col()]}</span>
              <For each={list}>{(c, i) => (
                <div class="cardrow" classList={{ off: look().hidden.includes(c) }} draggable="true" onDragStart={() => setHeld(c)} onDragEnd={() => setHeld(null)}
                  onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); e.stopPropagation(); if (held() && held() !== c) place(held()!, col(), i()); setHeld(null); }}>
                  <button class="opens" aria-pressed={!look().hidden.includes(c)} title={look().hidden.includes(c) ? "Show it" : "Hide it"} onClick={() => toggle(c)}>{cards[c]}</button>
                  <span><button aria-label={`Move ${cards[c]} up`} disabled={i() === 0} onClick={() => place(c, col(), i() - 1)}>↑</button>
                    <button aria-label={`Move ${cards[c]} to the next column`} onClick={() => place(c, (col() + 1) % 3, 0)}>→</button></span>
                </div>
              )}</For>
            </div>
          )}</For></div>
          <p class="hintline">Click a card to hide or show it, and drag it or use the arrows to move it. Drag between the columns on the page to resize them.</p>
        </section></Show>
        <footer>
          <button class="chip roomy" onClick={() => change({ columns: [...look().columns].reverse(), widths: [look().widths[1], look().widths[0]] })}>Swap sides</button>
          <Show when={room.id}><button class="chip" aria-pressed={ownLook()} onClick={() => apart(!ownLook())}>{ownLook() ? "Use the look of every room" : `Make this only for ${room.name}`}</button></Show>
          <button class="chip" onClick={() => change(usual)}>Reset</button>
        </footer>
      </aside>
    </Show>
  );
}
