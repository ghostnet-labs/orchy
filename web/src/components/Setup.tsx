import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup, type JSX } from "solid-js";
import { type Found, type Part, act, ask, brief, find, look, setup, takeBack, want } from "../lib/setup";
import { setView } from "../lib/view";

// The first thing anyone sees of orchy: one step at a time, each done here
// where it can be, with the long ones running on while the person does the next.
// Every step says how it is by looking, so it can be closed and opened again.
type Step = { id: string; name: string; done: () => boolean; busy?: () => boolean };

const KEY = "orchy-setup";

// The ring from orchy's mark, filling as steps are done.
function Ring(p: { of: number; done: number }) {
  const gap = 8, size = () => 360 / p.of - gap;
  const at = (deg: number) => { const r = ((deg - 90) * Math.PI) / 180; return `${50 + 40 * Math.cos(r)} ${50 + 40 * Math.sin(r)}`; };
  return (
    <svg class="su-ring" viewBox="0 0 100 100" aria-hidden="true">
      <For each={[...Array(p.of).keys()]}>{(i) => {
        const a = () => i * (size() + gap) + gap / 2;
        return <path d={`M ${at(a())} A 40 40 0 0 1 ${at(a() + size())}`} classList={{ on: i < p.done }} />;
      }}</For>
      <circle cx="50" cy="50" r="12" classList={{ on: p.done === p.of }} />
    </svg>
  );
}

// How a long part is getting on.
function Progress(p: { part: Part; ready: string; children?: JSX.Element }) {
  return (
    <div class="su-part" classList={{ ready: p.part.ready, busy: p.part.busy }} role="status">
      <i class="su-dot" aria-hidden="true" />
      <div>
        <Switch fallback={p.children}>
          <Match when={p.part.ready}>{p.ready}</Match>
          <Match when={p.part.busy}><span class="m">{p.part.doing}</span></Match>
        </Switch>
        <Show when={p.part.problem && !p.part.busy}><p class="fielderr" role="alert">{p.part.problem}</p></Show>
      </div>
    </div>
  );
}

export default function SetupWizard() {
  look();
  return <Show when={setup()} fallback={<main class="su"><section class="su-main"><p class="m">Looking at this Mac…</p></section></main>}><Wizard /></Show>;
}

function Wizard() {
  const [way, setWay] = createSignal(localStorage.getItem(KEY) ?? "");
  const [at, setAt] = createSignal(0);
  const [msg, setMsg] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [macs, setMacs] = createSignal<Found[] | null>(null);
  const [moving, setMoving] = createSignal("");
  let key!: HTMLInputElement, name!: HTMLInputElement, email!: HTMLInputElement;
  const s = () => setup()!;
  const timer = setInterval(look, 1500);
  onCleanup(() => clearInterval(timer));

  const choose = (w: string) => { localStorage.setItem(KEY, w); setWay(w); setMsg(""); setAt(0); };
  const run = async (what: string, body?: object) => { setBusy(true); setMsg(""); const said = await act(what, body); setBusy(false); setMsg(said); return !said; };

  const steps = (): Step[] => [
    { id: "key", name: "Anthropic key", done: () => s().key },
    { id: "machines", name: "Virtual machines", done: () => s().tools.ready && s().linux.ready && (!s().needsMac || s().macos.ready), busy: () => s().tools.busy || s().linux.busy || s().macos.busy },
    { id: "github", name: "GitHub", done: () => s().github.ready && !!s().name && !!s().email, busy: () => s().github.busy },
    ...(s().repos?.length ? [{ id: "repos", name: "Repositories", done: () => s().repos!.every((r) => r.ready), busy: () => s().repos!.some((r) => r.busy) }] : []),
    { id: "devices", name: "Your other devices", done: () => s().net.open },
  ];
  const step = () => steps()[at()];
  const done = () => steps().filter((x) => x.done()).length;
  const next = () => { setMsg(""); setAt(Math.min(at() + 1, steps().length)); };

  // Rooms that came from another Mac: there is nothing left to choose.
  createEffect(() => { if (s().rooms && way() !== "fresh") choose("fresh"); });
  // Look for other Macs until this one is to start fresh. The memo keeps each
  // look at this Mac from starting another search.
  const online = createMemo(() => !!s().net.host);
  createEffect(() => {
    if (way() === "fresh") return;
    if (!online()) { setMacs(null); return; }
    const seek = async () => { const x = await find(); if (typeof x !== "string") setMacs(x); };
    seek();
    const t = setInterval(seek, 8000);
    onCleanup(() => clearInterval(t));
  });

  const finish = async () => {
    if (!(await run("done"))) return;
    localStorage.removeItem(KEY);
    want(false);
    await ask();
    if (!s().rooms) setView("new");
  };
  const take = async (x: Found) => {
    setMoving(`Bringing ${x.rooms.length === 1 ? "your room" : `your ${x.rooms.length} rooms`} over from ${x.mac}…`);
    if (!(await run("bring", { address: x.address }))) setMoving("");
  };
  const join = async (x: Found) => {
    setMoving(`This Mac now works with the rooms on ${x.mac}. Opening them…`);
    if (!(await run("join", { address: x.address }))) { setMoving(""); return; }
    localStorage.removeItem(KEY);
    setInterval(() => fetch("/api/host").then((r) => r.ok && location.replace("/"), () => {}), 2000);
  };

  // Tailscale, which every way of reaching another Mac goes through.
  const Network = () => (
    <Show when={!s().net.host}>
      <Show when={s().net.installed} fallback={<>
        <p>Your Macs and phone find each other over Tailscale, your own private network. It's free for personal use.</p>
        <p><a class="su-go" href="https://tailscale.com/download/mac" target="_blank" rel="noreferrer">Get Tailscale</a></p>
        <p class="hintline">Install it and sign in. This page notices by itself.</p></>}>
        <p>{s().net.problem || "Tailscale isn't signed in yet."}</p>
        <p class="hintline">Use the same account as on your other devices. This page notices by itself.</p>
      </Show>
    </Show>
  );

  // Using another Mac's rooms: its name takes this choice's place once it is
  // found, so nothing moves under the pointer.
  const Other = () => (
    <Show when={macs()?.length === 1 && macs()![0]} fallback={<button onClick={() => choose("join")}><b>Use rooms on another Mac</b><span>They stay where they are. This Mac gets the same app, notifications and commands.</span></button>}>
      {(x) => <button class="found" disabled={busy()} onClick={() => join(x())}><b>Use the rooms on {x().mac}</b><span>{x().rooms.join(", ") || "No rooms yet"}. They stay there. This Mac gets the same app, notifications and commands.</span></button>}
    </Show>
  );

  return (
    <main class="su">
      <aside class="su-side">
        <Ring of={steps().length} done={way() === "fresh" ? done() : 0} />
        <h1>orchy</h1>
        <p class="m">{s().mac}</p>
        <Show when={way() === "fresh"}>
          <ol>
            <For each={steps()}>{(x, i) => (
              <li><button classList={{ now: at() === i(), done: x.done(), busy: !x.done() && !!x.busy?.() }} aria-current={at() === i() ? "step" : undefined} onClick={() => { setMsg(""); setAt(i()); }}>
                <i aria-hidden="true">{x.done() ? "✓" : i() + 1}</i>{x.name}<Show when={!x.done() && x.busy?.()}><span class="m">working</span></Show>
              </button></li>
            )}</For>
          </ol>
        </Show>
      </aside>

      <section class="su-main" aria-live="polite">
        <Switch>
          <Match when={moving()}><h2>{moving()}</h2><p class="hintline">This page comes back by itself.</p></Match>

          <Match when={way() === ""}>
            <h2>What is this Mac for?</h2>
            <p class="m" role="status">{!online() ? "Already have orchy on another Mac? Turn on Tailscale here and this page finds it."
              : !macs() ? "Looking for orchy on your other Macs…"
              : macs()!.length ? `Found orchy on ${macs()!.map((x) => x.mac).join(" and ")}.`
              : "No other Mac with orchy is on. If you have one, wake it first."}</p>
            <div class="su-ways">
              <Show when={online()}><Other /></Show>
              <button onClick={() => choose("fresh")}><b>Start fresh</b><span>Rooms will run on this Mac. Choose this if you've never used orchy.</span></button>
              <button onClick={() => choose("bring")}><b>Bring my rooms here</b><span>This Mac replaces the one they run on, whether that one still works or not.</span></button>
              <Show when={!online()}><Other /></Show>
            </div>
          </Match>

          <Match when={way() === "bring"}>
            <h2>Bring my rooms here</h2>
            <Network />
            <Show when={s().net.host}>
              <Show when={macs()?.filter((x) => x.rooms.length).length} fallback={<p class="m">{macs() ? "No Mac with rooms is on right now. Still looking." : "Looking for your other Macs…"}</p>}>
                <For each={macs()!.filter((x) => x.rooms.length)}>{(x) => (
                  <div class="su-mac"><div><b>{x.mac}</b><span>{x.rooms.join(", ")}</span></div><button class="approve small" disabled={busy()} onClick={() => take(x)}>Move them here</button></div>
                )}</For>
                <p class="hintline">That Mac's crews stop, and it follows this one from then on. Work under way starts again here. Your keys don't come along, and your iPhone has to be set up again.</p>
              </Show>
              <div class="su-gone">
                <h3>Is the old Mac gone?</h3>
                <p>Each of your other Macs with orchy keeps a copy of your rooms. Run this in Terminal on one of them, and say yes when it offers the copy:</p>
                <Show when={s().net.open} fallback={<button class="chip" disabled={busy()} onClick={() => run("reach")}>Show the command</button>}>
                  <pre class="cmd">curl -fsS https://{s().net.host}/mac | sh</pre>
                  <p class="hintline">The rooms appear here by themselves. If you saved a backup file instead, run <span class="m">orchy restore</span> with it on this Mac.</p>
                </Show>
              </div>
            </Show>
          </Match>

          <Match when={way() === "join"}>
            <h2>Use rooms on another Mac</h2>
            <Network />
            <Show when={s().net.host}>
              <Show when={macs()?.length} fallback={<><p class="m">{macs() ? "No other Mac with orchy is on right now. Still looking." : "Looking for your other Macs…"}</p>
                <p class="hintline">It has to be awake, and let your devices in: there, open orchy's Settings, “Your phone and other computers”.</p></>}>
                <For each={macs()!}>{(x) => (
                  <div class="su-mac"><div><b>{x.mac}</b><span>{x.rooms.join(", ") || "no rooms yet"}</span></div><button class="approve small" disabled={busy()} onClick={() => join(x)}>Use this one</button></div>
                )}</For>
              </Show>
            </Show>
          </Match>

          <Match when={at() >= steps().length}>
            <h2>{done() === steps().length ? "This Mac is ready" : "Good enough to start"}</h2>
            <Show when={done() < steps().length}><p>Still to do: {steps().filter((x) => !x.done()).map((x) => x.name.toLowerCase() + (x.busy?.() ? ", under way" : "")).join("; ")}. You can come back to it in Settings.</p></Show>
            <Show when={!s().key}><p class="fielderr">Without an Anthropic key, nobody in a room can think.</p></Show>
            <button class="approve small" disabled={busy()} onClick={finish}>{s().rooms ? "Open my rooms" : "Make my first room"}</button>
          </Match>

          <Match when={step()?.id === "key"}>
            <h2>Give orchy an Anthropic key</h2>
            <p>Agents think with Claude, paid from your Anthropic account. orchy keeps the key in this Mac's Keychain, and it never enters a virtual machine.</p>
            <Show when={!s().key} fallback={<Progress part={{ ready: true } as Part} ready="Your key is in the Keychain." />}>
              <ol class="su-do"><li>Open <a href="https://platform.claude.com/settings/keys" target="_blank" rel="noreferrer">API keys</a> in Anthropic's Console and create one named “orchy”.</li><li>Paste it here. It's checked with Anthropic before it's saved, at no cost.</li></ol>
              <form class="su-row" onSubmit={async (e) => { e.preventDefault(); const v = key.value; if (await run("key", { key: v })) { key.value = ""; next(); } }}>
                <input ref={key} type="password" autocomplete="off" spellcheck={false} placeholder="sk-ant-…" aria-label="Anthropic API key" required />
                <button class="approve small" disabled={busy()}>{busy() ? "Checking…" : "Save"}</button>
              </form>
            </Show>
          </Match>

          <Match when={step()?.id === "machines"}>
            <h2>Give agents a place to work</h2>
            <p>Agents never run anything on your Mac itself. Each works in a virtual machine that reaches nothing but orchy. This installs what runs them, and builds a Linux one: about 5 GB, a few minutes.</p>
            <Progress part={s().tools} ready="The programs that run them are installed."><span>macOS will ask for your Mac password once.</span></Progress>
            <Progress part={s().linux} ready="The Linux machine is built."><span>The Linux machine isn't built yet.</span></Progress>
            <Show when={!(s().tools.ready && s().linux.ready)}><button class="approve small" disabled={busy() || s().tools.busy || s().linux.busy} onClick={() => run("machines")}>{s().tools.busy || s().linux.busy ? "Working…" : s().tools.problem || s().linux.problem ? "Try again" : "Set them up"}</button></Show>
            <div class="su-gone">
              <h3>macOS machine{s().needsMac ? "" : ", only if you need one"}</h3>
              <p>{s().needsMac ? "One of your rooms works in macOS, so it needs this." : "For projects that only build on a Mac."} It's a 35 GB download, so it can take hours. It carries on while you do something else.</p>
              <Progress part={s().macos} ready="The macOS machine is built."><button class="chip" disabled={busy() || !s().tools.ready} onClick={() => run("macos")}>Build it</button></Progress>
            </div>
          </Match>

          <Match when={step()?.id === "github"}>
            <h2>Connect GitHub</h2>
            <p>Finished work goes out as pull requests, only after you approve each one. You sign in on GitHub's own page.</p>
            <Progress part={s().github} ready={`Signed in as ${s().github.name}.`}>
              <button class="approve small" disabled={busy()} onClick={() => run("github")}>Sign in to GitHub</button>
            </Progress>
            <Show when={s().github.code}>
              <p class="bigcode m" aria-label="Your one-time code">{s().github.code}</p>
              <p><a class="su-go" href={s().github.link} target="_blank" rel="noreferrer">Open GitHub and type this code</a></p>
            </Show>
            <Show when={s().github.ready}>
              <h3>Whose name goes on the commits?</h3>
              <form class="su-row" onSubmit={(e) => { e.preventDefault(); run("author", { name: name.value, email: email.value }); }}>
                <input ref={name} value={s().name} placeholder="Your name" aria-label="Your name" required />
                <input ref={email} type="email" value={s().email} placeholder="you@example.com" aria-label="Your email address" required />
                <button class="chip" disabled={busy()}>Save</button>
              </form>
              <p class="hintline">Anyone who can see the repository sees these.</p>
            </Show>
          </Match>

          <Match when={step()?.id === "repos"}>
            <h2>Get your repositories</h2>
            <p>Your rooms work from these folders on this Mac.</p>
            <For each={s().repos}>{(r) => (
              <div class="su-mac"><div><b class="m">{r.path}</b><Progress part={r} ready="Here."><span class="m">{r.from || "It came from nowhere orchy knows"}</span></Progress></div>
                <Show when={!r.ready && r.from}><button class="approve small" disabled={busy() || r.busy} onClick={() => run("clone", { path: r.path })}>Clone it</button></Show></div>
            )}</For>
            <Show when={!s().github.ready}><p class="hintline">Private ones need GitHub connected first.</p></Show>
          </Match>

          <Match when={step()?.id === "devices"}>
            <h2>Reach orchy from anywhere</h2>
            <p class="hintline">Optional. Your phone and other Macs can open your rooms, answer cards and keep a copy of everything, in case this Mac ever breaks.</p>
            <Network />
            <Show when={s().net.host}>
              <Show when={!s().net.open} fallback={<Progress part={{ ready: true } as Part} ready={`Your devices open https://${s().net.host}`} />}>
                <p>They'll find it at <b class="m">https://{s().net.host}</b>. Only devices signed in as you get in.</p>
                <p class="hintline">Its certificate goes in a public log, so that name is public from then on, for good. To change it first, rename this Mac in Tailscale.</p>
                <button class="approve small" disabled={busy()} onClick={() => run("reach")}>{busy() ? "One moment…" : "Let my devices in"}</button>
              </Show>
            </Show>
            <div class="su-gone">
              <h3>Notifications on this Mac</h3>
              <p>One for each decision waiting on you.</p>
              <button class="chip" disabled={busy()} onClick={() => run("notify")}>Turn them on</button>
            </div>
          </Match>
        </Switch>

        <Show when={msg()}><p class="fielderr" role="alert">{msg()}</p></Show>
        <Show when={!moving()}>
          <footer>
            <Show when={way() && !s().rooms}><button class="chip" onClick={() => (way() === "fresh" && at() ? setAt(at() - 1) : choose(""))}>Back</button></Show>
            <span style={{ flex: 1 }} />
            <Show when={s().done || s().rooms}><button class="chip" onClick={finish}>Close</button></Show>
            <Show when={way() === "fresh" && at() < steps().length}>
              <button classList={{ chip: !step()!.done(), "approve small": step()!.done() }} onClick={next}>{step()!.done() ? "Next" : step()!.busy?.() ? "Next, while this runs" : "Skip for now"}</button>
            </Show>
          </footer>
        </Show>
      </section>
    </main>
  );
}

// Shown where the rooms were, once they have gone to another Mac.
export function MovedAway() {
  const m = () => brief()!.moved!;
  return (
    <main class="su"><section class="su-main">
      <h2>Your rooms are on {m().mac || "another Mac"} now</h2>
      <p>Nothing is worked on here any more. This Mac will follow that one as soon as it lets your devices in.</p>
      <p class="hintline">If that Mac is gone for good, you can go on here from where this one stopped. Make sure it isn't running them too: both would work, and spend.</p>
      <footer><button class="chip danger" onClick={takeBack}>Run them here again</button></footer>
    </section></main>
  );
}
