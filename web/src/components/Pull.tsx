import { For, Show, createEffect, createResource, createSignal, on, onCleanup } from "solid-js";
import { pull, pullLog, type Check, type Pull as P } from "../lib/conn";
import { now } from "../lib/derive";
import { clock, dayOf, dur, plural } from "../lib/look";
import { room } from "../lib/state";
import { setOpen } from "./Detail";

const looks: Record<Check["state"], [string, string]> = {
  failed: ["✗", "var(--red)"], stopped: ["■", "var(--amber)"], running: ["●", "var(--blue)"], queued: ["○", "var(--muted)"], passed: ["✓", "var(--green)"], skipped: ["–", "var(--faint)"],
};
const order = Object.keys(looks) as Check["state"][];
const going = (p: P) => p.checks.some((c) => c.state === "running" || c.state === "queued");

/** What it waits for, in words. */
function stands(p: P): [string, string] {
  const needed = p.checks.some((c) => c.required) ? p.checks.filter((c) => c.required) : p.checks;
  const failed = needed.filter((c) => c.state === "failed" || c.state === "stopped").length;
  if (p.state === "MERGED") return [`Merged into ${p.base}${p.merged ? ` at ${clock(Date.parse(p.merged))}, ${dayOf(Date.parse(p.merged)).toLowerCase()}` : ""}.`, "var(--violet)"];
  if (p.state === "CLOSED") return ["Closed without merging.", "var(--muted)"];
  if (p.draft) return ["A draft, so it can't merge yet.", "var(--muted)"];
  if (p.conflict) return [`Can't merge: it conflicts with ${p.base}.`, "var(--red)"];
  if (failed) return [`Can't merge until ${failed === 1 ? "a failed check passes" : `${failed} failed checks pass`}.`, "var(--red)"];
  if (p.review === "CHANGES_REQUESTED") return ["Can't merge until the changes someone asked for are made.", "var(--amber)"];
  const then = p.auto ? "It merges by itself once" : "It can merge once";
  if (needed.some((c) => c.state === "running" || c.state === "queued")) return [`${then} its checks pass.`, "var(--blue)"];
  if (p.review === "REVIEW_REQUIRED") return [`${then} someone approves it.`, "var(--amber)"];
  if (p.behind) return [`${then} it has the latest ${p.base}.`, "var(--amber)"];
  if (p.blocked) return ["The repository's rules hold it back.", "var(--amber)"];
  return ["Ready to merge.", "var(--green)"];
}

const Out = (p: { to: string; label: string }) => <Show when={p.to}><a href={p.to} target="_blank" rel="noreferrer" aria-label={p.label} title={p.label}>↗</a></Show>;

// A task's pull request as GitHub has it now, looked at again while it is open.
export function PullDetail(p: { task: string }) {
  const [got, { refetch }] = createResource(() => p.task, async (t) => ({ pull: await pull(t), at: Date.now() }));
  const [last, setLast] = createSignal<{ pull: P; at: number }>();
  createEffect(() => { if (!got.error && got()) setLast(got()); });
  createEffect(on(() => p.task, () => setLast(undefined), { defer: true }));
  const timer = setInterval(() => {
    const g = last();
    if (document.hidden || got.loading || (g && g.pull.state !== "OPEN")) return;
    if (Date.now() - (g?.at ?? 0) >= (g && !going(g.pull) ? 60_000 : 15_000)) refetch();
  }, 5000);
  onCleanup(() => clearInterval(timer));
  const pr = () => last()?.pull;
  const count = (s: Check["state"]) => pr()!.checks.filter((c) => c.state === s).length;
  const counts = () => order.map((s) => [s, count(s)] as const).filter(([, n]) => n);
  return (
    <Show when={pr()} fallback={<header><h2>Pull request</h2><p class="m facts" role={got.error ? "alert" : undefined}>{got.error ? `Couldn't read it: ${got.error.message}` : "Asking GitHub…"}</p></header>}>
      <header>
        <span class="m id">#{pr()!.number}</span>
        <h2>{pr()!.title}</h2>
        <p class="m facts">{pr()!.author} · {pr()!.head} → {pr()!.base} · {plural(pr()!.commits, "commit")} · {plural(pr()!.files, "file")} · <span class="plus">+{pr()!.added}</span> <span class="minus">−{pr()!.removed}</span></p>
        <p class="stands" style={{ color: stands(pr()!)[1] }}>{stands(pr()!)[0]}</p>
      </header>
      <section><span class="lbl">Checks</span>
        <Show when={pr()!.checks.length} fallback={<p class="dim">No checks run on it.</p>}>
          <div class="checkbar" aria-hidden="true"><For each={counts()}>{([s, n]) => <i style={{ flex: n, background: looks[s][1] }} />}</For></div>
          <p class="m hintline">{counts().map(([s, n]) => `${n} ${s}`).join(" · ")}{pr()!.moreChecks ? " · more on GitHub" : ""}</p>
          <ul class="checks"><For each={pr()!.checks.map((c) => `${c.workflow}/${c.name}`)}>{(_, i) => <Show when={pr()!.checks[i()]}>{(c) => <CheckRow c={c()} task={p.task} />}</Show>}</For></ul>
        </Show>
      </section>
      <section><span class="lbl">Comments and reviews</span>
        <ol class="thread">
          <For each={pr()!.said} fallback={<li class="none dim">Nobody has written anything.</li>}>{(x) => (
            <li>
              <span class="m t">{clock(Date.parse(x.at))}</span>
              <div>
                <div class="by"><b>{x.author}</b><Show when={x.bot}><span class="m dim">bot</span></Show>
                  <Show when={x.verdict}><span style={{ color: x.verdict === "approved" ? "var(--green)" : "var(--amber)" }}>{x.verdict}</span></Show>
                  <Show when={x.path}><span class="m dim">{x.path}{x.line ? `:${x.line}` : ""}</span></Show>
                  <Show when={x.resolved}><span class="m dim">resolved</span></Show>
                  <Show when={dayOf(Date.parse(x.at)) !== "Today"}><span class="m dim">{dayOf(Date.parse(x.at))}</span></Show>
                  <Out to={x.url} label="Open it on GitHub" /></div>
                <Show when={x.text}><div class="words">{x.text}</div></Show>
              </div>
            </li>
          )}</For>
        </ol>
        <Show when={pr()!.moreSaid}><p class="hintline">The older ones are on GitHub.</p></Show>
      </section>
      <p class="m hintline" role="status">{got.error ? `GitHub didn't answer just now, so this is from ${clock(last()!.at)}.` : `As of ${clock(last()!.at, true)}${pr()!.state === "OPEN" ? ", and looked at again while this is open" : ""}.`}</p>
      <footer>
        <a class="chip" href={pr()!.url} target="_blank" rel="noreferrer">Open on GitHub ↗</a>
        <Show when={room.tasks[p.task]}><button class="chip" onClick={() => setOpen({ task: p.task })}>Open {p.task}</button></Show>
      </footer>
    </Show>
  );
}

function CheckRow(p: { c: Check; task: string }) {
  const [why, setWhy] = createSignal<string>();
  const took = () => (p.c.started && p.c.state !== "skipped" ? dur(Math.max(0, (p.c.ended ? Date.parse(p.c.ended) : now()) - Date.parse(p.c.started))) : "");
  const look = async () => {
    if (why() !== undefined) return setWhy(undefined);
    setWhy("Reading its log…");
    setWhy(await pullLog(p.task, p.c.job).then((t) => t || "GitHub has no log for it.", (e) => `Couldn't read it: ${e.message}`));
  };
  return (
    <li>
      <span class="m sign" style={{ color: looks[p.c.state][1] }} aria-hidden="true">{looks[p.c.state][0]}</span>
      <span class="what">{p.c.name} <Show when={p.c.workflow}><span class="dim">{p.c.workflow}</span></Show></span>
      <Show when={p.c.state === "failed" && p.c.job}><button class="linkbtn" aria-expanded={why() !== undefined} onClick={look}>{why() === undefined ? "Why?" : "Hide"}</button></Show>
      <Show when={p.c.required}><span class="m dim">required</span></Show>
      <span class="m">{p.c.state}{took() ? ` · ${took()}` : ""}</span>
      <Out to={p.c.url} label={`Open ${p.c.name} on GitHub`} />
      <Show when={why() !== undefined}><pre class="block" tabindex="0">{why()}</pre></Show>
    </li>
  );
}
