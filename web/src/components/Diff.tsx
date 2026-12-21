import { For, Show, createMemo, createSignal } from "solid-js";
import { MessageKind, TaskState } from "../gen/orchy/v1/common_pb";
import { command } from "../lib/conn";
import { nameOf, room, type Task } from "../lib/state";
import { tell } from "../lib/toast";

type Line = { text: string; kind: "" | "add" | "del" | "at" | "file"; path: string; no: number }; // where it is now, or was if it's gone

function read(text: string): Line[] {
  let path = "", was = 0, now = 0;
  return text.replace(/\n$/, "").split("\n").map((l) => {
    if (l.startsWith("diff ")) { path = ""; was = now = 0; return { text: l, kind: "file", path, no: 0 }; }
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(l);
    if (hunk) { was = +hunk[1]; now = +hunk[2]; return { text: l, kind: "at", path, no: 0 }; }
    if (!now && !was) { // still above the first change: the names of the file
      const name = /^(?:---|\+\+\+) (?:[ab]\/)?(.+?)\t?$/.exec(l)?.[1];
      if (name && name !== "/dev/null") path = name;
      return { text: l, kind: "", path, no: 0 };
    }
    if (l[0] === "+") return { text: l, kind: "add", path, no: now++ };
    if (l[0] === "-") return { text: l, kind: "del", path, no: was++ };
    if (l[0] === "\\") return { text: l, kind: "", path, no: 0 };
    was++;
    return { text: l, kind: "", path, no: now++ };
  });
}

// A task's change. Any line of it can be written about: the words go to the room
// with the place and the line, to the one at work on it, or else to the Director,
// who asks its owner or has it changed.
export function Diff(p: { text: string; task: Task }) {
  const lines = createMemo(() => read(p.text));
  const [at, setAt] = createSignal(-1);
  const [said, setSaid] = createSignal<Record<number, string>>({});
  const [bad, setBad] = createSignal("");
  let box!: HTMLTextAreaElement;
  const to = () => (p.task.state === TaskState.DOING ? room.members[p.task.owner] : undefined);
  const send = async (i: number) => {
    const l = lines()[i], words = box.value.trim();
    if (!words) return;
    const code = l.text.slice(1).trim().replaceAll("`", "'").slice(0, 200);
    const where = `${p.task.id}, \`${l.path}\` line ${l.no}${l.kind === "del" ? ", which it removes" : ""}:`;
    const r = await command({ case: "sendMessage", value: { kind: MessageKind.CHAT, text: `${to() ? `@${to()!.name.toLowerCase()} ` : ""}${where}\n${code ? `\`${code}\`\n` : ""}${words}` } });
    if (!r.ok) { setBad(r.message); return; }
    setSaid({ ...said(), [i]: [said()[i], words].filter(Boolean).join("\n") });
    setAt(-1); setBad("");
    tell(`Sent. ${to()?.name ?? nameOf(room, "morgan")} answers in the room`);
  };
  return (
    <>
      <p class="hintline" style={{ margin: "0 0 6px" }}>Click a line to write about it.</p>
      <div class="diff" tabindex="0"><For each={lines()}>{(l, i) => (
        <>
          <span class={l.kind} classList={{ line: l.no > 0, on: at() === i() }} onClick={() => { if (!l.no || getSelection()?.toString()) return; setBad(""); setAt(at() === i() ? -1 : i()); }}>{l.text || " "}</span>
          <Show when={said()[i()]}><p class="said"><b>You</b> {said()[i()]}</p></Show>
          <Show when={at() === i()}>
            <form class="online" onSubmit={(e) => { e.preventDefault(); send(i()); }}>
              <textarea ref={(el) => { box = el; queueMicrotask(() => el.focus()); }} rows="2" aria-label={`About ${l.path} line ${l.no}`} placeholder={`About line ${l.no}: a question, or what to change`}
                onKeyDown={(e) => { if (e.key === "Escape") { e.stopPropagation(); setAt(-1); } if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(i()); } }} />
              <button class="approve small">Send</button>
              <Show when={bad()}><span class="fielderr" role="alert">{bad()}</span></Show>
            </form>
          </Show>
        </>
      )}</For></div>
    </>
  );
}
