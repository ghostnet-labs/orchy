// orchy on the person's phone or another of their computers: whether this page
// is on one, Face ID or Touch ID for approving, and notifications.
import { createResource, createSignal } from "solid-js";
import { ApprovalAnswer } from "../gen/orchy/v1/events_pb";
import { command } from "./conn";

export type Phone = { here: boolean; lock: "" | "locked" | "open"; host: string; passkeys: number; notified: number; macs: number; touchid: number; copies: Record<string, string>; current: string[] | null; push: string };
export const [phone, { refetch: refetchPhone }] = createResource<Phone | undefined>((_, was) => fetch("/api/phone").then((r) => r.json()).catch(() => was.value));

async function post<T>(path: string, body: unknown = {}): Promise<T> {
  const r = await fetch(path, { method: "POST", headers: { "content-type": "application/json" }, body: typeof body === "string" ? body : JSON.stringify(body) });
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json();
}
// One at a time: a new one ends the one before, which iOS may never have shown.
let asking: AbortController | undefined;
const only = () => { asking?.abort(); asking = new AbortController(); return asking.signal; };

// Has the passkey sign what orchyd asks for, and sends that back.
async function withPasskey(path: string, body: unknown = {}) {
  const signal = only();
  const { id, options } = await post<{ id: string; options: PublicKeyCredentialRequestOptionsJSON }>(path, body);
  const signed = (await navigator.credentials.get({ signal, publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options) })) as PublicKeyCredential;
  await post(`${path}/done?id=${id}`, JSON.stringify(signed.toJSON()));
}
/** Opens this phone with Face ID. Returns what went wrong, or "". */
export async function unlockPhone(): Promise<string> {
  try { await withPasskey("/api/phone/unlock"); await refetchPhone(); return ""; } catch (e) { return plain(e); }
}
export const phoneDo = (what: "code" | "forget" | "off" | "push/try") => post<{ code: string; minutes: number }>(`/api/phone/${what}`);

/**
 * How tall the screen is for the app on an iPhone's Home Screen. Once a keyboard
 * or Face ID's sheet has been up there, iOS goes on giving a shorter height until
 * the app is closed, so it is the tallest that was given.
 */
export function fullHeight() {
  const v = visualViewport!, key = `orchy-full-${v.width}`, full = Math.max(v.height, Number(sessionStorage.getItem(key)));
  sessionStorage.setItem(key, String(full));
  return full;
}

/** An iPhone or iPad; an iPad says it is a Mac, but has a touch screen. */
export const isIPhone = /iPhone|iPad/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
export const onMac = !isIPhone && /Macintosh/.test(navigator.userAgent);

// The app on this Mac opens pages with app=1, so from then on this browser knows
// that it is there and shows the notifications itself.
const asked = new URL(location.href);
if (asked.searchParams.has("app")) {
  if (asked.searchParams.get("app") === "1") localStorage.setItem("orchy.app", "1"); else localStorage.removeItem("orchy.app");
  asked.searchParams.delete("app");
  history.replaceState(history.state, "", asked);
}
// In the app's own window, which can't use passkeys: the app signs instead.
type Said = { linked: boolean; problem: string };
const app = (window as { webkit?: { messageHandlers?: { orchy?: { postMessage(x: object): Promise<Said> } } } }).webkit?.messageHandlers?.orchy;
const [linked, setLinked] = createSignal(true);
const viaApp = async (x: object): Promise<string> => { const said = await app!.postMessage(x); setLinked(said.linked); return said.problem; };
if (app) viaApp({ do: "linked" }).catch(() => {});
/** Whether this device can approve. */
export const canApprove = () => (app ? linked() : !!phone()?.passkeys);

export const hasApp = onMac && (!!app || localStorage.getItem("orchy.app") === "1");
/** What puts orchy on another Mac. */
export const getApp = () => `curl -fsS https://${phone()?.host}/mac | sh`;

export const unlock = isIPhone ? "Face ID" : onMac ? "Touch ID" : "a passkey";

// What went wrong, as a person would want it. Cancelling Face ID isn't an error
// worth its browser's words.
const plain = (e: unknown) => (e instanceof DOMException && e.name === "NotAllowedError" ? `${unlock[0].toUpperCase()}${unlock.slice(1)} didn't go through, so nothing was done.` : e instanceof Error ? e.message : String(e));

// "Later" is a week, not until the app is next opened.
const [later, setLater] = createSignal(Date.now() - Number(localStorage.getItem("orchy-setup-later") ?? 0) < 7 * 86_400_000);
export { later };
export const putOff = (on: boolean) => { if (on) localStorage.setItem("orchy-setup-later", String(Date.now())); else localStorage.removeItem("orchy-setup-later"); setLater(on); };

/** Makes this phone's passkey, or the app's key, with the code the Mac shows. Returns what went wrong, or "". */
export async function addPasskey(code: string): Promise<string> {
  try {
    if (app) {
      const bad = await viaApp({ do: "link", code });
      await refetchPhone();
      return bad;
    }
    const { id, options } = await post<{ id: string; options: PublicKeyCredentialCreationOptionsJSON }>("/api/phone/passkey", { code });
    const made = (await navigator.credentials.create({ signal: only(), publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options) })) as PublicKeyCredential;
    await post(`/api/phone/passkey/done?id=${id}`, JSON.stringify(made.toJSON()));
    await refetchPhone();
    return "";
  } catch (e) { return plain(e); }
}

/** Answers a card: from another computer, approving it takes Touch ID, or its passkey. A phone is open already. Returns what went wrong, or "". */
export async function answerCard(room: string, approval: string, answer: ApprovalAnswer, option: number): Promise<string> {
  const approving = answer === ApprovalAnswer.APPROVE || answer === ApprovalAnswer.CHOOSE_OPTION;
  if (!phone()?.here || !approving || phone()?.lock === "open") {
    const r = await command({ case: "answerApproval", value: { approvalId: approval, answer, chosenOption: option } }, room);
    return r.ok ? "" : r.message;
  }
  try {
    if (app) {
      const bad = await viaApp({ do: "approve", room, card: approval, ...(answer === ApprovalAnswer.CHOOSE_OPTION ? { option } : {}) });
      if (!linked()) { putOff(false); return "This Mac can't approve yet. Set up Touch ID in the box on this page."; }
      return bad;
    }
    await withPasskey("/api/phone/answer", { room, approval, option, choose: answer === ApprovalAnswer.CHOOSE_OPTION });
    return "";
  } catch (e) { return plain(e); }
}

/** Whether notifications can work here: on an iPhone, only from the Home Screen. */
export const canNotify = () => "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
export const onHomeScreen = () => matchMedia("(display-mode: standalone)").matches || (navigator as { standalone?: boolean }).standalone === true;

/** Whether this browser gets notifications. */
export const [subscribed, { refetch: refetchSubscribed }] = createResource(async () =>
  canNotify() && Notification.permission === "granted" && !!(await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription()));

/** Leaves the notifications to the app, so that each doesn't show twice. */
export async function leaveToApp() {
  await (await (await navigator.serviceWorker.getRegistration())?.pushManager.getSubscription())?.unsubscribe();
  await refetchSubscribed();
}

export async function notifyMe(): Promise<string> {
  try {
    if ((await Notification.requestPermission()) !== "granted") return `Notifications are off for orchy. Turn them on in your ${isIPhone ? "phone" : "browser"}'s settings.`;
    const worker = await navigator.serviceWorker.register("/sw.js");
    await navigator.serviceWorker.ready;
    const sub = await worker.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: phone()!.push });
    await post("/api/phone/push", JSON.stringify(sub.toJSON()));
    await refetchPhone();
    await refetchSubscribed();
    return "";
  } catch (e) { return plain(e); }
}

/** Sends every device a notification, and says whether it got as far as this one. */
export async function tryNotification(): Promise<{ text: string; hidden?: boolean }> {
  const here = phone()?.here && subscribed();
  let heard!: () => void;
  const got = new Promise<boolean>((r) => { heard = () => r(true); setTimeout(() => r(false), 10_000); });
  if (here) navigator.serviceWorker.addEventListener("message", heard);
  try {
    await phoneDo("push/try");
    if (!here) return hasApp ? { text: "Sent. If you saw nothing, macOS is hiding it: allow notifications for orchy, and check that Focus is off.", hidden: true } : { text: "Sent." };
    return (await got) ? { text: `This browser got it. If you saw nothing, ${onMac ? "macOS" : "your device"} is hiding it: allow notifications for your browser, and check that Focus is off.`, hidden: true }
      : { text: "Sent, but it hasn't reached this browser in ten seconds. Reload the page and try again." };
  } finally { if (here) navigator.serviceWorker.removeEventListener("message", heard); }
}
