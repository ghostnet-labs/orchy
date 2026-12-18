// The Graphite look's shared pieces: agent hues and letter tiles, and formats.
import { MemberState, Role } from "../gen/orchy/v1/common_pb";
import type { Member } from "./state";

export const hue: Record<number, string> = {
  [Role.DIRECTOR]: "#B79CFF",
  [Role.TECH_LEAD]: "#FF8A4C",
  [Role.ENGINEER]: "#4CE0B3",
  [Role.REVIEWER]: "#FF5C8A",
  [Role.SUBAGENT]: "#8FE9CB",
  [Role.PERSON]: "#E6E8EB",
};
export const hueOf = (m?: Member) => (m ? hue[m.role] ?? "#9BA1AB" : "#838A95");
export const roleName: Record<number, string> = {
  [Role.DIRECTOR]: "Director", [Role.TECH_LEAD]: "Tech Lead", [Role.ENGINEER]: "Engineer",
  [Role.REVIEWER]: "Reviewer", [Role.SUBAGENT]: "Subagent", [Role.PERSON]: "You",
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
