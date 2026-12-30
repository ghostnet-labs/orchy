import { Show, createEffect, createSignal } from "solid-js";
import { Cell, type Part } from "./Sect";
import { addPasskey, canApprove, canNotify, getApp, hasApp, isIPhone, later, leaveToApp, notifyMe, onHomeScreen, onMac, phone, phoneDo, putOff, refetchPhone, subscribed, tryNotification, unlock } from "../lib/phone";

// The one command that puts orchy on another Mac, to copy.
function GetApp() {
  const [copied, setCopied] = createSignal(false);
  const copy = () => navigator.clipboard.writeText(getApp()).then(() => setCopied(true));
  return (
    <div class="getapp"><pre class="cmd">{getApp()}</pre><button class="approve small" onClick={copy}>{copied() ? "Copied" : "Copy"}</button></div>
  );
}

const ago = (at: string) => {
  const min = Math.max(0, Math.round((Date.now() - Date.parse(at)) / 60000));
  return min < 60 ? `${min} min ago` : min < 2880 ? `${Math.round(min / 60)} h ago` : `${Math.round(min / 1440)} days ago`;
};

const devices = (n: number) => (n ? `${n} device${n === 1 ? "" : "s"}` : "None yet");

// Which other devices are set up, on any of them. The code that lets one approve
// is shown only on the Mac orchy runs on.
export const devicesPart: Part = {
  name: "Phone and other computers", about: "Open orchy from anywhere, over your own Tailscale network.",
  says: () => (phone()?.host ? "On" : "Off"), body: () => <Devices />,
};
function Devices() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [tried, setTried] = createSignal<{ text: string; hidden?: boolean }>();
  const run = async (f: () => Promise<unknown>) => { setMsg(""); setTried(); try { await f(); } catch (e) { setMsg(String((e as Error).message)); } refetchPhone(); };
  return (
      <Show when={phone()?.host} fallback={
        <Cell label="Turn it on" wide help={<>Once Tailscale is signed in here and on the other device, run this on this Mac:<pre class="cmd">orchy phone on</pre></>} />}>
        <Cell wide label="On your iPhone, or in any browser" help="Open this address. On the iPhone, then choose Share and Add to Home Screen."><b class="m">https://{phone()!.host}</b></Cell>
        <Show when={!(hasApp && phone()!.here)}><Cell label="On another Mac" help={<>For the orchy app there, run this in its Terminal:<GetApp /></>} /></Show>
        <Cell label="Can approve" help={phone()!.here ? "To let another device approve, open this page on the Mac orchy runs on." : "A phone asks for Face ID to open orchy, and again after 15 minutes away. A computer asks for Touch ID for each approval."}>
          <b>{devices(phone()!.passkeys + phone()!.touchid)}</b><Show when={!phone()!.here}><button class="chip" onClick={() => run(async () => setCode((await phoneDo("code")).code))}>Let a device approve</button></Show></Cell>
        <Cell label="Get notifications" help={tried() ? <span role="status">{tried()!.text} <Show when={tried()!.hidden && onMac}><a href="x-apple.systempreferences:com.apple.Notifications-Settings.extension">Open notification settings</a></Show></span> : "When something needs you."}>
          <b>{devices(phone()!.notified + phone()!.macs)}</b><Show when={phone()!.notified + phone()!.macs}><button class="chip" onClick={() => run(async () => { setTried({ text: "Sending…" }); setTried(await tryNotification()); })}>Try one</button></Show></Cell>
        <Cell label="Copies of your rooms" help="If the Mac they are on breaks, a copy brings them back. Every other Mac with orchy keeps one by itself."><b>{Object.entries(phone()!.copies).map(([mac, at]) => `${mac}, ${ago(at)}`).join(" · ") || "None yet"}</b></Cell>
        <Show when={phone()!.current && Object.keys(phone()!.copies).length}><Cell label="orchy on your other Macs" help="Each one updates by itself from the Mac your rooms are on, once it is awake and connected."><b>{Object.keys(phone()!.copies).map((mac) => `${mac}, ${phone()!.current!.includes(mac) ? "up to date" : "an older version"}`).join(" · ")}</b></Cell></Show>
        <Show when={phone()!.passkeys || phone()!.touchid || phone()!.notified}><Cell label="Lost a device?" help="No other device can approve or is notified, and no phone can open orchy, until you set it up again."><button class="chip danger" onClick={() => run(async () => { await phoneDo("forget"); setCode(""); })}>Forget devices</button></Cell></Show>
        <Show when={code()}><div class="cell wide"><p class="bigcode m" aria-live="polite">{code().slice(0, 3)} {code().slice(3)}</p><span class="hintline">Type this into orchy on the other device. In orchy-tui on another Mac, type /link and this code. It works once, for five minutes.</span></div></Show>
        <Show when={msg()}><span class="fielderr" role="alert">{msg()}</span></Show>
      </Show>
  );
}

// On the other device: what is left to set up, until it is done. Only an iPhone
// needs the Home Screen, and no page may add itself to it.
export function PhoneSetup() {
  const [code, setCode] = createSignal("");
  const [msg, setMsg] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  // On a Mac the app comes first; a browser does as well for whoever prefers it.
  const [browser, setBrowser] = createSignal(localStorage.getItem("orchy-browser") === "1");
  const run = async (f: () => Promise<string>) => { setBusy(true); setMsg(await f()); setBusy(false); };
  const step = () => (isIPhone && !onHomeScreen() ? "home" : onMac && !hasApp && !browser() && subscribed() === false ? "app" : !canApprove() ? "key" : !hasApp && canNotify() && (subscribed() === false || !phone()!.notified) ? "push" : "");
  createEffect(() => { if (hasApp && subscribed()) leaveToApp(); });
  return (
    <Show when={phone()?.here && !later() && step()}>
      <section class="pnl setup" aria-label="Set up this device">
        <Show when={step() === "home"}><h2>Add orchy to your Home Screen</h2><p>Tap Share (it may be under •••), then Add to Home Screen (it may be under View More), and open it from there. Apple allows notifications only that way.</p></Show>
        <Show when={step() === "key"}>
          <h2>Approve with {unlock}</h2><p>On the Mac orchy runs on, open orchy settings, then Phone and other computers, and choose “Let a device approve”. Type the code it shows.</p>
          <form onSubmit={(e) => { e.preventDefault(); run(() => addPasskey(code())); }}>
            <input inputmode="numeric" autocomplete="one-time-code" maxlength="7" placeholder="000 000" aria-label="The code from the Mac orchy runs on" onInput={(e) => setCode(e.currentTarget.value)} />
            <button class="approve small" disabled={busy() || code().replace(/\D/g, "").length !== 6}>Set up {unlock}</button>
          </form>
        </Show>
        <Show when={step() === "app"}><h2>Put orchy on this Mac</h2><p>As an app with its own window, notifications, a menu bar item and the orchy commands. Paste this into Terminal, then choose Allow when macOS asks about notifications.</p><GetApp />
          <button class="chip" onClick={() => { localStorage.setItem("orchy-browser", "1"); setBrowser(true); }}>Use this browser instead</button></Show>
        <Show when={step() === "push"}><h2>Get told when you're needed</h2><p>A notification for each decision waiting on you, and one reminder.</p><button class="approve small" disabled={busy()} onClick={() => run(notifyMe)}>Turn on notifications</button></Show>
        <Show when={msg()}><p class="fielderr" role="alert">{msg()}</p></Show>
        <button class="chip" onClick={() => putOff(true)}>Later</button>
      </section>
    </Show>
  );
}
