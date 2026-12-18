// Spike 2, run 3 (throwaway): stop a long run with interrupt(), then resume
// the same session by id with a new instruction.
import { query } from "@anthropic-ai/claude-agent-sdk";

const WORKTREE = "/mnt/shared/work";
const t0 = Date.now();
const stamp = () => ((Date.now() - t0) / 1000).toFixed(1).padStart(6) + "s";
const say = (...a) => console.log(stamp(), ...a);
const options = {
  model: "claude-opus-5-5",
  cwd: WORKTREE,
  permissionMode: "default",
  canUseTool: async () => ({ behavior: "allow" }),
  settingSources: [],
  maxTurns: 60,
  env: { ...process.env, ANTHROPIC_BASE_URL: process.env.ORCHY_PROXY, ANTHROPIC_API_KEY: "placeholder-orchyd-holds-the-real-key" },
};

async function drain(q, label, stopAfter) {
  let tools = 0, sessionId = null, result = null;
  try {
  for await (const m of q) {
    if (m.session_id) sessionId = m.session_id;
    if (m.type === "assistant") {
      for (const b of m.message.content) {
        if (b.type === "text" && b.text.trim()) say(label, "ASSISTANT", b.text.trim().replace(/\s+/g, " ").slice(0, 150));
        if (b.type === "tool_use") {
          tools++;
          say(label, "TOOL_USE", tools, b.name, b.input?.file_path ?? (b.input?.command ? `\`${String(b.input.command).slice(0, 40)}\`` : ""));
          if (stopAfter && tools === stopAfter) {
            say(label, ">>> INTERRUPT sent");
            const receipt = await q.interrupt();
            say(label, "interrupt receipt", JSON.stringify(receipt ?? null));
          }
        }
      }
    } else if (m.type === "result") {
      result = m;
      say(label, "RESULT", m.subtype, "| turns", m.num_turns, "| cost $" + (m.total_cost_usd ?? 0).toFixed(4));
    }
  }
  } catch (err) {
    say(label, "stream threw after the run ended:", String(err.message).split("\n")[0].slice(0, 140));
  }
  return { sessionId, tools, result };
}

const first = await drain(
  query({
    prompt: `In ${WORKTREE}, create a module shapes.py with area functions for ten shapes (square, rectangle, circle, triangle, trapezoid, ellipse, rhombus, kite, parallelogram, regular hexagon). Write them one per edit, and after each one add a test to test_shapes.py and run \`python3 -m pytest -q\`.`,
    options,
  }),
  "run",
  3,
);
say("stopped session", first.sessionId, "after", first.tools, "tool calls");

const second = await drain(
  query({
    prompt: "You were stopped by the person. Do not add more shapes. Make sure the tests that exist pass, then say in one sentence which shapes exist now.",
    options: { ...options, resume: first.sessionId },
  }),
  "resume",
  0,
);
say("resumed same session:", second.sessionId === first.sessionId ? "yes (same id)" : `new id ${second.sessionId}`);
