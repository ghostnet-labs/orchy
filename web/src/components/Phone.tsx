import { Show, createSignal } from "solid-js";
import { addPasskey, canNotify, notifyMe, onHomeScreen, phone, phoneDo, refetchPhone } from "../lib/phone";

// On the Mac: whether the phone can get in, and the code that lets one approve.
export function PhoneCard() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const run = async (f: () => Promise<unknown>) => { setMsg(""); try { await f(); } catch (e) { setMsg(String((e as Error).message)); } refetchPhone(); };
  return (
    <Show when={!phone()?.here}>
      <section class="pnl card" aria-label="Your phone">
        <span class="lbl" style={{ color: "var(--fg)" }}>Your phone</span>
        <Show when={phone()?.host} fallback={<>
          <p class="hintline" style={{ margin: 0 }}>Open orchy on your iPhone from anywhere, over your own Tailscale network. Once Tailscale is signed in on both, run this on the Mac:</p>
          <pre class="cmd">orchy phone on</pre></>}>
          <p class="hintline" style={{ margin: 0 }}>On your phone, open <b class="m">https://{phone()!.host}</b>, then Share → Add to Home Screen. From there you can read, talk and pause. Approving takes Face ID, and everything else is done here.</p>
          <div class="keyrow"><span>Phones that can approve</span><span class="m">{phone()!.passkeys}</span></div>
          <div class="keyrow"><span>Phones that get notifications</span><span class="m">{phone()!.notified}</span></div>
          <Show when={code()}><p class="bigcode m" aria-live="polite">{code().slice(0, 3)} {code().slice(3)}</p><p class="hintline" style={{ margin: 0 }}>Type this into orchy on your phone. It works once, for five minutes.</p></Show>
          <div class="card-foot">
            <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show><span style={{ flex: 1 }} />
            <Show when={phone()!.notified}><button class="chip" onClick={() => run(() => phoneDo("push/try"))}>Try a notification</button></Show>
            <Show when={phone()!.passkeys || phone()!.notified}><button class="chip danger" onClick={() => run(async () => { await phoneDo("forget"); setCode(""); })}>Forget phones</button></Show>
            <button class="chip" onClick={() => run(async () => setCode((await phoneDo("code")).code))}>Let a phone approve</button>
          </div>
        </Show>
      </section>
    </Show>
  );
}

// On the phone: what is left to set up, until it is done.
export function PhoneSetup() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [later, setLater] = createSignal(false);
  const run = async (f: () => Promise<string>) => { setBusy(true); setMsg(await f()); setBusy(false); };
  const step = () => (!onHomeScreen() ? "home" : !phone()!.passkeys ? "key" : canNotify() && Notification.permission !== "granted" ? "push" : "");
  return (
    <Show when={phone()?.here && !later() && step()}>
      <section class="pnl setup" aria-label="Set up this phone">
        <Show when={step() === "home"}><h2>Add orchy to your Home Screen</h2><p>Tap Share, then Add to Home Screen, and open it from there. Notifications only work that way.</p></Show>
        <Show when={step() === "key"}>
          <h2>Approve with Face ID</h2><p>On your Mac, open Settings in orchy and choose “Let a phone approve”. Type the code it shows.</p>
          <form onSubmit={(e) => { e.preventDefault(); run(() => addPasskey(code())); }}>
            <input inputmode="numeric" autocomplete="one-time-code" maxlength="7" placeholder="000 000" aria-label="The code from your Mac" onInput={(e) => setCode(e.currentTarget.value)} />
            <button class="approve small" disabled={busy() || code().replace(/\D/g, "").length !== 6}>Set up Face ID</button>
          </form>
        </Show>
        <Show when={step() === "push"}><h2>Get told when you're needed</h2><p>A notification for each decision waiting on you, and one reminder.</p><button class="approve small" disabled={busy()} onClick={() => run(notifyMe)}>Turn on notifications</button></Show>
        <Show when={msg()}><p class="fielderr" role="alert">{msg()}</p></Show>
        <button class="chip" onClick={() => setLater(true)}>Later</button>
      </section>
    </Show>
  );
}
