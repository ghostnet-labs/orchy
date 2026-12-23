// The Graphite look's shared pieces: agent hues and letter tiles, and formats.
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import type { Member } from "./state";
import { colours } from "./theme";

const roleColour: Record<number, string> = {
  [Role.DIRECTOR]: "violet", [Role.TECH_LEAD]: "orange", [Role.ENGINEER]: "green", [Role.REVIEWER]: "pink", [Role.SUBAGENT]: "mint", [Role.OPERATOR]: "blue", [Role.PERSON]: "fg",
};
/** An agent's colour in the theme on screen, by role. */
export const hue = (role: Role) => colours()[roleColour[role]] ?? colours()["fg-3"];
export const hueOf = (m?: Member) => (m ? hue(m.role) : colours().muted);
export const roleName: Record<number, string> = {
  [Role.DIRECTOR]: "Director", [Role.TECH_LEAD]: "Tech Lead", [Role.ENGINEER]: "Engineer",
  [Role.REVIEWER]: "Reviewer", [Role.SUBAGENT]: "Subagent", [Role.OPERATOR]: "Operator", [Role.PERSON]: "You",
};
// What each role answers for and what it never does, from its charter in roles/.
export const duty: Record<number, { does: string; never: string }> = {
  [Role.DIRECTOR]: {
    does: "Turns what you ask for into tasks, keeps the work moving, and brings you only the decisions that are yours. Answers you by default.",
    never: "writes code, or approves anything on your behalf",
  },
  [Role.TECH_LEAD]: {
    does: "Says what “done” means for each task and estimates it, unblocks the crew on technical problems, and re-scopes work that outgrows its budget.",
    never: "writes the implementation, or drops part of a goal",
  },
  [Role.ENGINEER]: {
    does: "Writes the code for one task at a time in the room's VM, and proves that it works before handing it in.",
    never: "pushes or merges, or weakens a test to make it pass",
  },
  [Role.REVIEWER]: {
    does: "Checks finished work against its task, runs the tests itself, and passes it or sends it back with evidence. Gives the others a second opinion.",
    never: "fixes the code itself, or passes work it hasn't checked",
  },
  [Role.OPERATOR]: {
    does: "Uses the websites you allow, in a browser of the room's own: looks things up, fills in forms, fills a cart. You can watch it and take over.",
    never: "orders, pays, sends or signs in; it brings you a card for each",
  },
};
export const stateName: Record<number, string> = {
  [MemberState.IDLE]: "idle", [MemberState.THINKING]: "thinking", [MemberState.WORKING]: "working",
  [MemberState.WAITING_ON_YOU]: "waiting on you", [MemberState.PAUSED]: "paused", [MemberState.UNSPECIFIED]: "idle",
};

/** How hard a model is asked to think, by Effort. */
export const effortName = ["", "low", "medium", "high", "xhigh", "max"];

const pad = (n: number) => String(n).padStart(2, "0");
export const clock = (ms: number, secs = false) => {
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}${secs ? `:${pad(d.getSeconds())}` : ""}`;
};
export const dur = (ms: number) => {
  const s = Math.max(0, Math.round(ms / 1000));
  return s >= 3600 ? `${Math.floor(s / 3600)}h ${pad(Math.floor(s / 60) % 60)}m` : `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
};
/** How long ago, in the words a person would use. */
export const ago = (ms: number) => {
  const m = Math.floor(ms / 60_000), h = Math.floor(m / 60), d = Math.floor(h / 24);
  return m < 1 ? "just now" : h < 1 ? `${m} min ago` : d < 1 ? `${h} h ago` : d === 1 ? "1 day ago" : `${d} days ago`;
};
/** How long one step took, where a second is long: 631ms, 4s, 3m 44s. */
export const took = (ms: number) => (ms >= 60_000 ? dur(ms) : ms >= 1000 ? `${Math.round(ms / 1000)}s` : `${ms}ms`);
/** The day of a time, for between two days' entries. */
export const dayOf = (ms: number) => { const d = new Date(ms); return d.toDateString() === new Date().toDateString() ? "Today" : d.toLocaleDateString([], { weekday: "short", month: "short", day: "numeric" }); };
export const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
export const money = (usd: number) => `$${usd.toFixed(2)}`;
/** Tokens to the nearest thousand. */
export const kilo = (n: number) => (n >= 1e3 ? `${Math.round(n / 1e3)}k` : String(n));
export const tokens = (n: number) => (n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1e3 ? `${(n / 1e3).toFixed(1)}k` : String(n));
/** A model's name from its id, as its maker writes it: claude-opus-5-6 is Opus 5.6, gpt-6.3-astra is GPT-6.3 Astra. */
export const modelName = (id: string) => {
  const [first, ...rest] = id.replace(/^claude-/, "").replace(/-\d{8}$/, "").split("-"), cap = (w: string) => w[0].toUpperCase() + w.slice(1);
  if (first === "gpt") return `GPT-${rest.map((w, i) => (i ? cap(w) : w)).join(" ")}`;
  return first ? `${cap(first)} ${rest.join(".")}`.trim() : id;
};
