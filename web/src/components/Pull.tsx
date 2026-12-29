import { For, Show, createEffect, createResource, createSignal, on, onCleanup, type JSX } from "solid-js";
import { pull, pullLog, type Check, type Pull as P, type PullSaid } from "../lib/conn";
import { now } from "../lib/derive";
import { ago, clock, dur, plural } from "../lib/look";
import { room } from "../lib/state";
import { setOpen } from "./Detail";
import { Octicon, type Sign } from "./Octicon";

// It looks as it does on GitHub, in GitHub's words and colours, whatever the
// theme: the person knows that page.

type State = Check["state"];
const looks: Record<State, [Sign, string, string]> = { // its sign, its colour, and how GitHub counts it
  failed: ["x", "bad", "failing"], stopped: ["x", "off", "cancelled"], running: ["dot", "wait", "in progress"], queued: ["dot", "wait", "queued"], passed: ["check", "good", "successful"], skipped: ["skip", "off", "skipped"],
};
const order = Object.keys(looks) as State[];
const going = (c: Check) => c.state === "running" || c.state === "queued";
const broken = (c: Check) => c.state === "failed" || c.state === "stopped";

type Part = [sign: Sign, tone: string, title: string, more: string];

/** How its checks stand, in one line and with their counts. */
function checked(p: P): Part {
  const counts = order.map((s) => [p.checks.filter((c) => c.state === s).length, looks[s][2]] as const).filter(([n]) => n);
  const more = `${counts.map(([n, s]) => `${n} ${s}`).join(", ")} check${p.checks.length === 1 ? "" : "s"}${p.moreChecks ? ", and more on GitHub" : ""}`;
  if (p.checks.some(broken)) return ["x", "bad", "Some checks were not successful", more];
  if (p.checks.some(going)) return ["dot", "wait", "Some checks haven't completed yet", more];
  return ["check", "good", "All checks have passed", more];
}

function reviewed(p: P): Part | undefined {
  if (p.review === "CHANGES_REQUESTED") return ["x", "bad", "Changes requested", "Someone asked for changes before this can merge."];
  if (p.review === "REVIEW_REQUIRED") return ["dot", "wait", "Review required", "Someone with write access has to approve it."];
  if (p.review === "APPROVED") return ["check", "good", "Changes approved", "Nobody is asking for changes."];
}

/** Whether it can merge, and what that waits for. */
function merging(p: P): Part {
  const needed = p.checks.some((c) => c.required) ? p.checks.filter((c) => c.required) : p.checks;
  const auto = p.auto ? "It merges by itself once it can." : "";
  if (p.draft) return ["dot", "off", "This pull request is still a work in progress", "A draft can't be merged."];
  if (p.conflict) return ["x", "bad", "This branch has conflicts that must be resolved", `They are with ${p.base}.`];
  if (needed.some(broken) || needed.some(going) || p.blocked || p.behind || p.review === "CHANGES_REQUESTED") {
    const why = needed.some(broken) ? "A failed check has to pass first." : needed.some(going) ? "Its checks have to pass first."
      : p.review === "REVIEW_REQUIRED" || p.review === "CHANGES_REQUESTED" ? "Someone has to approve it first." : p.behind ? `It needs the latest ${p.base} first.` : "The repository's rules hold it back.";
    return [needed.some(broken) ? "x" : "dot", needed.some(broken) ? "bad" : "wait", "Merging is blocked", `${why} ${auto}`];
  }
  return ["check", "good", `This branch has no conflicts with ${p.base}`, auto || "Merging can be performed."];
}

const stateOf = (p: P): [Sign, string, string] => p.state === "MERGED" ? ["merged", "merged", "Merged"] : p.state === "CLOSED" ? ["open", "closed", "Closed"] : p.draft ? ["open", "draft", "Draft"] : ["open", "open", "Open"];

const since = (at: string) => { const ms = now() - Date.parse(at); return ms > 30 * 86_400_000 ? `on ${new Date(at).toLocaleDateString([], { month: "short", day: "numeric", year: "numeric" })}` : ago(ms); };

function Face(p: { who: string; at: string }) {
  const [gone, setGone] = createSignal(false);
  return <Show when={p.at && !gone()} fallback={<span class="face" aria-hidden="true">{p.who[0]?.toUpperCase()}</span>}><img class="face" src={p.at} alt="" referrerpolicy="no-referrer" onError={() => setGone(true)} /></Show>;
}

/** One part of the box that says whether it can merge. */
const Part = (p: { of: Part; children?: JSX.Element }) => (
  <section class="part">
    <span class={`ring ${p.of[1]}`}><Octicon of={p.of[0]} /></span>
    <div><h3>{p.of[2]}</h3><p>{p.of[3]}</p></div>
    {p.children}
  </section>
);

// A task's pull request as GitHub has it now, looked at again while it is open.
export function PullDetail(p: { task: string }) {
  const [got, { refetch }] = createResource(() => p.task, async (t) => ({ pull: await pull(t), at: Date.now() }));
  const [last, setLast] = createSignal<{ pull: P; at: number }>();
  createEffect(() => { if (!got.error && got()) setLast(got()); });
  createEffect(on(() => p.task, () => setLast(undefined), { defer: true }));
  const timer = setInterval(() => {
    const g = last();
    if (document.hidden || got.loading || (g && g.pull.state !== "OPEN")) return;
    if (Date.now() - (g?.at ?? 0) >= (g && !g.pull.checks.some(going) ? 60_000 : 15_000)) refetch();
  }, 5000);
  onCleanup(() => clearInterval(timer));
  const pr = () => last()?.pull;
  // The five squares: how much of the change adds and how much removes.
  const squares = () => { const { added, removed } = pr()!, all = added + removed, n = all ? Math.round((added / all) * 5) : 0; return [0, 1, 2, 3, 4].map((i) => (!all ? "" : i < n ? "plus" : "minus")); };
  return (
    <div class="gh">
      <Show when={pr()} fallback={<header><h2>Pull request</h2><p class="by" role={got.error ? "alert" : undefined}>{got.error ? `Couldn't read it: ${got.error.message}` : "Asking GitHub…"}</p></header>}>
        <header>
          <h2>{pr()!.title} <span class="n">#{pr()!.number}</span></h2>
          <div class="by">
            <span class={`pill ${stateOf(pr()!)[1]}`}><Octicon of={stateOf(pr()!)[0]} />{stateOf(pr()!)[2]}</span>
            <span><b>{(pr()!.state === "MERGED" && pr()!.mergedBy) || pr()!.author}</b> {pr()!.state === "MERGED" ? "merged" : "wants to merge"} {plural(pr()!.commits, "commit")} into <code>{pr()!.base}</code> from <code>{pr()!.head}</code>{pr()!.merged ? ` ${since(pr()!.merged!)}` : ""}</span>
          </div>
          <p class="stat">{plural(pr()!.files, "file")} changed <b class="good">+{pr()!.added}</b> <b class="bad">−{pr()!.removed}</b> <span class="squares" aria-hidden="true"><For each={squares()}>{(s) => <i class={s} />}</For></span></p>
        </header>
        <div class="box" role="group" aria-label="Checks and merging">
          <Show when={pr()!.state === "OPEN" && reviewed(pr()!)}>{(r) => <Part of={r()} />}</Show>
          <Show when={pr()!.checks.length} fallback={<Part of={["skip", "off", "No checks", "Nothing runs on this pull request."]} />}>
            <Part of={checked(pr()!)}>
              <ul class="checks"><For each={pr()!.checks.map((c) => `${c.workflow}/${c.name}`)}>{(_, i) => <Show when={pr()!.checks[i()]}>{(c) => <CheckRow c={c()} task={p.task} />}</Show>}</For></ul>
            </Part>
          </Show>
          <Show when={pr()!.state === "OPEN"}><Part of={merging(pr()!)} /></Show>
          <Show when={pr()!.state === "MERGED"}><Part of={["merged", "merged", "Pull request successfully merged and closed", `It is in ${pr()!.base}.`]} /></Show>
          <Show when={pr()!.state === "CLOSED"}><Part of={["open", "bad", "Closed with unmerged commits", "It was closed without merging."]} /></Show>
        </div>
        <ol class="talk">
          <Comment x={{ author: pr()!.author, avatar: pr()!.avatar, bot: false, verdict: "", text: pr()!.body || "No description provided.", path: "", line: 0, resolved: false, at: pr()!.created, url: pr()!.url }} />
          <For each={pr()!.said}>{(x) => <Comment x={x} />}</For>
        </ol>
        <Show when={pr()!.moreSaid}><p class="note">The older ones are on GitHub.</p></Show>
        <footer>
          <a class="btn" href={pr()!.url} target="_blank" rel="noreferrer">Open on GitHub</a>
          <Show when={room.tasks[p.task]}><button class="btn" onClick={() => setOpen({ task: p.task })}>Open {p.task}</button></Show>
          <span class="note" role="status">{got.error ? `GitHub didn't answer just now, so this is from ${clock(last()!.at)}.` : `As of ${clock(last()!.at, true)}${pr()!.state === "OPEN" ? ", refreshed while open" : ""}`}</span>
        </footer>
      </Show>
    </div>
  );
}

function Comment(p: { x: PullSaid }) {
  const did = () => (p.x.verdict === "approved" ? "approved these changes" : p.x.verdict ? "requested changes" : "commented");
  const when = () => <Show when={p.x.url} fallback={since(p.x.at)}><a class="when" href={p.x.url} target="_blank" rel="noreferrer" title="Open it on GitHub">{since(p.x.at)}</a></Show>;
  return (
    <li classList={{ verdict: !!p.x.verdict }}>
      <Show when={p.x.verdict} fallback={<Face who={p.x.author} at={p.x.avatar} />}>
        <span class={`ring ${p.x.verdict === "approved" ? "good" : "bad"}`}><Octicon of={p.x.verdict === "approved" ? "check" : "x"} /></span>
      </Show>
      <div class="said-by"><b>{p.x.author}</b><Show when={p.x.bot}><span class="tag">bot</span></Show> {did()} {when()}<Show when={p.x.resolved}><span class="tag">Resolved</span></Show></div>
      <Show when={p.x.path}><div class="file">{p.x.path}{p.x.line ? `:${p.x.line}` : ""}</div></Show>
      <Show when={p.x.text}><div class="words">{p.x.text}</div></Show>
    </li>
  );
}

function CheckRow(p: { c: Check; task: string }) {
  const [why, setWhy] = createSignal<string>();
  const how = () => {
    const took = p.c.started ? dur(Math.max(0, (p.c.ended ? Date.parse(p.c.ended) : now()) - Date.parse(p.c.started))).replace(/^0m 0?/, "") : "";
    return { failed: `Failing${took && ` after ${took}`}`, stopped: `Cancelled${took && ` after ${took}`}`, running: `In progress${took && ` for ${took}`}`, queued: "Queued", passed: `Successful${took && ` in ${took}`}`, skipped: "Skipped" }[p.c.state];
  };
  const look = async () => {
    if (why() !== undefined) return setWhy(undefined);
    setWhy("Reading its log…");
    setWhy(await pullLog(p.task, p.c.job).then((t) => t || "GitHub has no log for it.", (e) => `Couldn't read it: ${e.message}`));
  };
  return (
    <li>
      <span class={`sign ${looks[p.c.state][1]}`} classList={{ spin: p.c.state === "running" }}><Octicon of={looks[p.c.state][0]} /></span>
      <span class="what"><b>{p.c.workflow ? `${p.c.workflow} / ` : ""}{p.c.name}</b> <span>{how()}</span></span>
      <Show when={p.c.required}><span class="tag">Required</span></Show>
      <Show when={p.c.state === "failed" && p.c.job}><button class="link" aria-expanded={why() !== undefined} onClick={look}>{why() === undefined ? "Why?" : "Hide"}</button></Show>
      <Show when={p.c.url}><a href={p.c.url} target="_blank" rel="noreferrer" aria-label={`${p.c.name} on GitHub`}>Details</a></Show>
      <Show when={why() !== undefined}><pre tabindex="0">{why()}</pre></Show>
    </li>
  );
}
