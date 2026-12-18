// Spike 2, run 2 (throwaway): steer a running session with a streamed user
// message (priority "next"), then stop it with interrupt().
import { query } from "@anthropic-ai/claude-agent-sdk";

const WORKTREE = "/mnt/shared/work";
const t0 = Date.now();
const stamp = () => ((Date.now() - t0) / 1000).toFixed(1).padStart(6) + "s";
const say = (...a) => console.log(stamp(), ...a);

// A push-driven stream of user messages, kept open so we can steer later.
const pending = [];
let wake = null;
let closed = false;
const push = (m) => { pending.push(m); if (wake) { wake(); wake = null; } };
const close = () => { closed = true; if (wake) { wake(); wake = null; } };
async function* input() {
  while (true) {
    while (pending.length) yield pending.shift();
    if (closed) return;
    await new Promise((r) => (wake = r));
  }
}
const user = (text, priority) => ({
  type: "user",
  message: { role: "user", content: text },
  parent_tool_use_id: null,
  ...(priority ? { priority } : {}),
});

push(user(`In ${WORKTREE}, add three functions to calc.py: multiply, divide and power. Do them one at a time; after each, add a test to test_calc.py and run \`python3 -m pytest -q\`.`));

const q = query({
  prompt: input(),
  options: {
    model: "claude-opus-5-5",
    cwd: WORKTREE,
    permissionMode: "default",
    canUseTool: async () => ({ behavior: "allow" }),
    settingSources: [],
    maxTurns: 40,
    env: { ...process.env, ANTHROPIC_BASE_URL: process.env.ORCHY_PROXY, ANTHROPIC_API_KEY: "placeholder-orchyd-holds-the-real-key" },
  },
});

let toolUses = 0;
let steeredAt = -1;
let interrupted = false;
for await (const m of q) {
  if (m.type === "assistant") {
    for (const b of m.message.content) {
      if (b.type === "text" && b.text.trim()) say("ASSISTANT", b.text.trim().replace(/\s+/g, " ").slice(0, 170));
      if (b.type === "tool_use") {
        toolUses++;
        say("TOOL_USE", toolUses, b.name, b.input?.command ? `\`${String(b.input.command).slice(0, 50)}\`` : (b.input?.file_path ?? ""));
        if (toolUses === 2 && steeredAt < 0) {
          steeredAt = toolUses;
          say(">>> STEER sent: skip power; only multiply and divide; put new tests in test_more.py");
          push(user("Steer from the person: skip power. Only add multiply and divide, and put their tests in a new file test_more.py instead of test_calc.py.", "next"));
        }
        if (steeredAt > 0 && toolUses === steeredAt + 4 && !interrupted) {
          interrupted = true;
          say(">>> INTERRUPT sent");
          const receipt = await q.interrupt();
          say("interrupt receipt", JSON.stringify(receipt ?? null));
          close();
        }
      }
    }
  } else if (m.type === "result") {
    say("RESULT", m.subtype, "| turns", m.num_turns, "| cost $" + (m.total_cost_usd ?? 0).toFixed(4));
    if (!interrupted) close();
  }
}
say("stream ended");
