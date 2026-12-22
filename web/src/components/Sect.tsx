import { For, Show, createEffect, createMemo, untrack, type JSX } from "solid-js";
import { openPart, part, small } from "../lib/view";

/** One section of a settings page. What can change is asked for, so that a section isn't drawn anew while something is typed into it. */
export type Part = {
  name: string;
  about: JSX.Element;
  /** What it is set to, in a few words, under its name. */
  says: () => string;
  /** Whether what it says needs looking at. */
  poor?: () => boolean;
  /** Whether something in it isn't saved yet. */
  changed?: () => boolean;
  /** A button beside its title. */
  act?: () => JSX.Element;
  body: () => JSX.Element;
  /** What can be opened in it, by id. */
  inner?: { has: (id: string) => boolean; part: (id: string) => Inner };
};
type Inner = Pick<Part, "name" | "about" | "body"> & { icon?: () => JSX.Element };

/** A section on its own: what it is for, and its settings in rows. */
export const Sect = (p: { part: Inner & Partial<Part>; from?: string }) => (
  <section class="sect" aria-label={p.part.name}>
    <Show when={p.from}><button class="setback" onClick={() => openPart(p.from!)}>{p.from}</button></Show>
    <header><div><h2>{p.part.icon?.()}{p.part.name}</h2><p>{p.part.about}</p></div>{p.part.act?.()}</header>
    <div class="pnl cells">{p.part.body()}</div>
  </section>
);

/** A settings page: its sections at the left and the open one beside them. A phone has the list, and then the section. */
export function SetPage(p: { title: string; about: JSX.Element; swatch?: string; name?: string; parts: Part[]; foot?: JSX.Element }) {
  const open = createMemo(() => p.parts.find((x) => x.name === part().split("/")[0]) ?? (small() ? undefined : p.parts[0]));
  const inside = createMemo(() => { const id = part().split("/")[1]; return id && open()?.inner?.has(id) ? id : ""; });
  let main!: HTMLDivElement;
  createEffect(() => { open(); inside(); main?.scrollTo(0, 0); });
  return (
    <div class="page setpage" data-knows={p.foot !== undefined ? "" : undefined}>
      <Show when={!small() || !open()}>
        <nav class="setnav" aria-label={p.title}>
          <header><h1><Show when={p.swatch}><span class="swatch" style={{ background: p.swatch }} /></Show>{p.name ?? p.title}</h1><p>{p.about}</p></header>
          <div class="rows"><For each={p.parts}>{(x) => (
            <button class="mrow" aria-current={open() === x ? "page" : undefined} onClick={() => openPart(x.name)}>
              <span class="grow2">{x.name}<span class="note one" classList={{ warn: x.changed?.() || x.poor?.() }}>{x.changed?.() ? "Not saved yet" : x.says()}</span></span><span class="more on" />
            </button>
          )}</For></div>
        </nav>
      </Show>
      <Show when={!small() || open() || p.foot}>
        <div class="setmain">
          <div class="setscroll" ref={main}><Show when={open()} keyed>{(x) => <Show when={inside()} keyed fallback={<Sect part={x} />}>{(id) => <Sect part={untrack(() => x.inner!.part(id))} from={x.name} />}</Show>}</Show></div>
          {p.foot}
        </div>
      </Show>
    </div>
  );
}

/** One setting: its name and what it does, and the control at the right. A wide one has it underneath. */
export const Cell = (p: { label: JSX.Element; note?: string; help?: JSX.Element; wide?: boolean; field?: boolean; children?: JSX.Element }) => {
  const inside = () => <>
    <span class="cname">{p.label}<Show when={p.note}><span class="cnote" classList={{ changed: p.note!.startsWith("was") }}>{p.note}</span></Show></span>
    <Show when={p.children}><span class="cval">{p.children}</span></Show>
    <Show when={p.help}><span class="hintline">{p.help}</span></Show>
  </>;
  return <Show when={p.field} fallback={<div class="cell" classList={{ wide: p.wide }}>{inside()}</div>}><label class="cell" classList={{ wide: p.wide }}>{inside()}</label></Show>;
};
