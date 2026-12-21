import { Show, type JSX } from "solid-js";

/** One topic of a settings page: what it is for, and its settings beside each other. Two halves share a row where there is room. */
export const Sect = (p: { title: string; about: JSX.Element; half?: boolean; children: JSX.Element }) => (
  <section class="pnl sect" classList={{ half: p.half }} aria-label={p.title}>
    <header><h2>{p.title}</h2><p>{p.about}</p></header>
    <div class="cells">{p.children}</div>
  </section>
);

/** One setting: its name, the control, and what it does. */
export const Cell = (p: { label: JSX.Element; note?: string; help?: JSX.Element; wide?: boolean; field?: boolean; children?: JSX.Element }) => {
  const inside = () => <>
    <span class="cname">{p.label}<Show when={p.note}><span class="cnote" classList={{ changed: p.note!.startsWith("was") }}>{p.note}</span></Show></span>
    <Show when={p.children}><span class="cval">{p.children}</span></Show>
    <Show when={p.help}><span class="hintline">{p.help}</span></Show>
  </>;
  return <Show when={p.field} fallback={<div class="cell" classList={{ wide: p.wide }}>{inside()}</div>}><label class="cell" classList={{ wide: p.wide }}>{inside()}</label></Show>;
};
