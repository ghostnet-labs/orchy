// The Graphite look's shared pieces: agent hues and letter tiles, and formats.
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import type { Member } from "./state";
import theme from "../../../design/theme.json";

export const hue: Record<number, string> = {
  [Role.DIRECTOR]: theme.violet,
  [Role.TECH_LEAD]: theme.orange,
  [Role.ENGINEER]: theme.green,
  [Role.REVIEWER]: theme.pink,
  [Role.SUBAGENT]: theme.mint,
  [Role.PERSON]: theme.fg,
};
export const hueOf = (m?: Member) => (m ? hue[m.role] ?? "#9BA1AB" : "#838A95");
export const roleName: Record<number, string> = {
  [Role.DIRECTOR]: "Director", [Role.TECH_LEAD]: "Tech Lead", [Role.ENGINEER]: "Engineer",
  [Role.REVIEWER]: "Reviewer", [Role.SUBAGENT]: "Subagent", [Role.PERSON]: "You",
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
};
export const stateName: Record<number, string> = {
  [MemberState.IDLE]: "idle", [MemberState.THINKING]: "thinking", [MemberState.WORKING]: "working",
  [MemberState.WAITING_ON_YOU]: "waiting on you", [MemberState.PAUSED]: "paused", [MemberState.UNSPECIFIED]: "idle",
};

const pad = (n: number) => String(n).padStart(2, "0");
export const clock = (ms: number, secs = false) => {
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}${secs ? `:${pad(d.getSeconds())}` : ""}`;
};
export const dur = (ms: number) => {
  const s = Math.max(0, Math.round(ms / 1000));
  return s >= 3600 ? `${Math.floor(s / 3600)}h ${pad(Math.floor(s / 60) % 60)}m` : `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
};
export const money = (usd: number) => `$${usd.toFixed(2)}`;
export const tokens = (n: number) => (n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1e3 ? `${(n / 1e3).toFixed(1)}k` : String(n));
export const shortModel = (m: string) => m.replace(/^claude-/, "");
