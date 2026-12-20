import { Show, createSignal } from "solid-js";
import { addPasskey, canNotify, isIPhone, notifyMe, onHomeScreen, onMac, phone, phoneDo, refetchPhone, subscribed, tryNotification, unlock } from "../lib/phone";

// Which other devices are set up, on any of them. The code that lets one approve
// is shown only on the Mac orchy runs on.
export function PhoneCard() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [tried, setTried] = createSignal<{ text: string; hidden?: boolean }>();
  const run = async (f: () => Promise<unknown>) => { setMsg(""); setTried(); try { await f(); } catch (e) { setMsg(String((e as Error).message)); } refetchPhone(); };
  return (
    <section class="pnl card" aria-label="Your other devices">
        <span class="lbl" style={{ color: "var(--fg)" }}>Your phone and other computers</span>
        <Show when={phone()?.host} fallback={<>
          <p class="hintline" style={{ margin: 0 }}>Open orchy on your iPhone or another computer from anywhere, over your own Tailscale network. Once Tailscale is signed in on both, run this on this Mac:</p>
          <pre class="cmd">orchy phone on</pre></>}>
          <p class="hintline" style={{ margin: 0 }}>Open <b class="m">https://{phone()!.host}</b> there. On an iPhone, also choose Share, then Add to Home Screen. You can do everything from there that you can here, except that approving takes Face ID or Touch ID. <Show when={phone()!.here}>To let another device approve, open Settings on the Mac orchy runs on.</Show></p>
          <div class="keyrow"><span>Passkeys that can approve</span><span class="m">{phone()!.passkeys}</span></div>
          <div class="keyrow"><span>Devices that get notifications</span><span class="m">{phone()!.notified}</span></div>
          <Show when={code()}><p class="bigcode m" aria-live="polite">{code().slice(0, 3)} {code().slice(3)}</p><p class="hintline" style={{ margin: 0 }}>Type this into orchy on the other device. It works once, for five minutes.</p></Show>
          <Show when={tried()}><p class="hintline" role="status" style={{ margin: 0 }}>{tried()!.text} <Show when={tried()!.hidden && onMac}><a href="x-apple.systempreferences:com.apple.Notifications-Settings.extension">Open notification settings</a></Show></p></Show>
          <div class="card-foot">
            <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show><span style={{ flex: 1 }} />
            <Show when={phone()!.notified}><button class="chip" onClick={() => run(async () => { setTried({ text: "Sending…" }); setTried(await tryNotification()); })}>Try a notification</button></Show>
            <Show when={phone()!.passkeys || phone()!.notified}><button class="chip danger" onClick={() => run(async () => { await phoneDo("forget"); setCode(""); })}>Forget devices</button></Show>
            <Show when={!phone()!.here}><button class="chip" onClick={() => run(async () => setCode((await phoneDo("code")).code))}>Let a device approve</button></Show>
          </div>
        </Show>
      </section>
  );
}

// On the other device: what is left to set up, until it is done. Only an iPhone
// needs the Home Screen, and no page may add itself to it.
export function PhoneSetup() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [later, setLater] = createSignal(false);
  const run = async (f: () => Promise<string>) => { setBusy(true); setMsg(await f()); setBusy(false); };
  const step = () => (isIPhone && !onHomeScreen() ? "home" : !phone()!.passkeys ? "key" : canNotify() && (subscribed() === false || !phone()!.notified) ? "push" : "");
  return (
    <Show when={phone()?.here && !later() && step()}>
      <section class="pnl setup" aria-label="Set up this device">
        <Show when={step() === "home"}><h2>Add orchy to your Home Screen</h2><p>Tap Share (it may be under •••), then Add to Home Screen, and open it from there. Apple allows notifications only that way.</p></Show>
        <Show when={step() === "key"}>
          <h2>Approve with {unlock}</h2><p>On the Mac orchy runs on, open Settings in orchy and choose “Let a device approve”. Type the code it shows.</p>
          <form onSubmit={(e) => { e.preventDefault(); run(() => addPasskey(code())); }}>
            <input inputmode="numeric" autocomplete="one-time-code" maxlength="7" placeholder="000 000" aria-label="The code from the Mac orchy runs on" onInput={(e) => setCode(e.currentTarget.value)} />
            <button class="approve small" disabled={busy() || code().replace(/\D/g, "").length !== 6}>Set up {unlock}</button>
          </form>
        </Show>
        <Show when={step() === "push"}><h2>Get told when you're needed</h2><p>A notification for each decision waiting on you, and one reminder.</p><button class="approve small" disabled={busy()} onClick={() => run(notifyMe)}>Turn on notifications</button></Show>
        <Show when={msg()}><p class="fielderr" role="alert">{msg()}</p></Show>
        <button class="chip" onClick={() => setLater(true)}>Later</button>
      </section>
    </Show>
  );
}
