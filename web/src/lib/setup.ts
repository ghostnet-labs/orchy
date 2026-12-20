// Setting up the Mac the rooms run on. Only its own page is told how that is.
import { createSignal } from "solid-js";

export type Part = { ready: boolean; busy: boolean; doing: string; problem: string; name: string; code: string; link: string };
export type Repo = Part & { path: string; from: string };
export type Setup = {
  done: boolean; mac: string; rooms: number; key: boolean;
  net: { installed: boolean; host: string; open: boolean; problem: string };
  tools: Part; linux: Part; macos: Part; needsMac: boolean; github: Part; name: string; email: string; repos: Repo[] | null;
};
export type Found = { address: string; mac: string; rooms: string[] };

export const [setup, setSetup] = createSignal<Setup | null>(null);
export const [wanted, want] = createSignal(false); // the person opened it themselves

type Brief = { needed: boolean; moved: { mac: string; address: string } | null };
/** What is known before anything is drawn; null away from that Mac. */
export const [brief, setBrief] = createSignal<Brief | null>(null);
/** Whether the wizard is what there is to see. */
export const settingUp = () => wanted() || !!brief()?.needed;
export const ask = async () => { const r = await fetch("/api/setup/brief").catch(() => null); if (r?.ok) setBrief(await r.json()); };

export async function look(): Promise<void> {
  const r = await fetch("/api/setup").catch(() => null);
  if (r?.ok) setSetup(await r.json());
}

/** Does one thing; says what went wrong, or "". */
export async function act(what: string, body: object = {}): Promise<string> {
  const r = await fetch(`/api/setup/${what}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) }).catch(() => null);
  if (!r) return "orchyd isn't answering. Try again in a moment.";
  const said = r.ok ? "" : (await r.text()).trim();
  await look();
  return said;
}

export async function find(): Promise<Found[] | string> {
  const r = await fetch("/api/setup/found").catch(() => null);
  return !r ? "orchyd isn't answering" : r.ok ? r.json() : (await r.text()).trim();
}

export async function takeBack(): Promise<void> {
  await fetch("/api/moved/back", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" });
  setTimeout(() => location.reload(), 4000);
}
