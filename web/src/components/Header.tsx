import { For, Show, createMemo } from "solid-js";
import { TaskState } from "../gen/orchy/v1/common_pb";
import { command, online } from "../lib/conn";
import { capToday, goalTasks, now, spentToday, tokensPerMin } from "../lib/derive";
import { clock, money, tokens } from "../lib/look";
import { looking, room } from "../lib/state";
import { missed, openBrief } from "./Brief";
import { openPalette } from "./Palette";

const segColour: Record<number, string> = {
  [TaskState.DONE]: "var(--green)", [TaskState.REVIEW]: "var(--violet)", [TaskState.DOING]: "var(--amber)",
  [TaskState.BLOCKED]: "var(--red)", [TaskState.TODO]: "transparent",
};

export default function Header() {
  const done = createMemo(() => goalTasks().filter((t) => t.state === TaskState.DONE).length);
  const pct = () => (goalTasks().length ? Math.round((100 * done()) / goalTasks().length) : 0);
  const eta = createMemo(() => Math.max(0, ...Object.values(room.status).map((s) => s.eta)));
  const cap = () => capToday() / 1e6;
  const capPct = () => (cap() ? Math.min(100, (100 * spentToday()) / cap()) : 0);

  return (
    <header class="top">
      <div class="brand">
        <svg width="20" height="20" viewBox="0 0 20 20" fill="none" aria-hidden="true">
          <circle cx="10" cy="10" r="2.5" fill="var(--lime)" /><circle cx="10" cy="10" r="8" stroke="var(--fg)" stroke-width="1.2" /><circle cx="18" cy="10" r="1.6" fill="var(--fg)" />
        </svg>
        orchy
      </div>
      <Show when={room.id}><div class="roomchip chip" title={room.repo}>
        <span class="swatch" style={{ background: room.colour }} />
        <b style={{ "font-weight": 600 }}>{room.name}</b>
        <Show when={room.branch}><span class="m" style={{ color: "var(--muted)", "font-size": "11.5px" }}>{room.branch}</span></Show>
      </div></Show>
      <div class={`live m ${online() ? "" : "off"}`} role="status">
        <span class={`dot ${online() && !room.paused ? "pulse" : ""}`} />
        {looking() ? "THEN" : !online() ? "OFFLINE" : room.paused ? "PAUSED" : "LIVE"} {clock(now(), true)}
      </div>
      <Show when={room.goal}>
        <div class="goal" title={room.goal!.title} aria-label={`Goal ${room.goal!.title}, ${pct()}% done`}>
          <span style={{ "font-weight": 600 }}>{room.goal!.title}</span>
          <div class="segs">
            <For each={goalTasks()}>{(t) => (
              <span class="seg" title={`${t.id} ${t.title}`} style={{ background: t.state === TaskState.DOING && t.behindMin > 0 ? "color-mix(in srgb, var(--amber) 20%, transparent)" : undefined }}>
                <span class={t.state === TaskState.DOING ? "run" : "grow"} style={{
                  width: t.state === TaskState.TODO ? "0%" : t.state === TaskState.DOING ? "60%" : "100%",
                  "background-color": segColour[t.state] ?? "transparent",
                }} />
              </span>
            )}</For>
          </div>
          <span class="m" style={{ "font-size": "11.5px", color: "var(--fg-3)" }}>{pct()}%{eta() ? ` · ETA ${clock(eta())}` : ""}</span>
        </div>
      </Show>
      <div class="meters m">
        <span>TOK/MIN <b>{tokens(Math.round(tokensPerMin()))}</b></span>
        <span style={{ display: "flex", "align-items": "center", gap: "8px" }}>
          CAP <span class="bar" style={{ width: "90px" }}><span class="grow" style={{ width: `${capPct()}%`, background: capPct() > 85 ? "var(--amber)" : "var(--lime)" }} /></span>
          <b>{money(spentToday())}/{money(cap())}</b>
        </span>
      </div>
      <Show when={room.id}><button class="chip" onClick={openBrief} title="What happened since you last looked">Brief me<Show when={missed()}><span class="m count">{missed()}</span></Show></button></Show>
      <button class="chip find" onClick={openPalette}>Find<kbd>⌘K</kbd></button>
      <Show when={room.id}><button class={`chip ${room.paused ? "" : "danger"}`} onClick={() =>
        command(room.paused ? { case: "resumeRoom", value: {} } : { case: "pauseRoom", value: { reason: "" } })}>
        {room.paused ? "Resume room" : "Pause room"}
      </button></Show>
    </header>
  );
}
