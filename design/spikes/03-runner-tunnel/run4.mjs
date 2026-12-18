// Spike 3, run 4 (throwaway): the Agent SDK in the locked-down VM, with model
// calls and room tools both reached only through the WireGuard tunnel.
import { query } from "@anthropic-ai/claude-agent-sdk";

const WORKTREE = "/mnt/shared/work";
const ORCHYD = "http://10.77.0.1";
const t0 = Date.now();
const stamp = () => ((Date.now() - t0) / 1000).toFixed(1).padStart(6) + "s";
const say = (...a) => console.log(stamp(), ...a);

const q = query({
  prompt: `You are in a git repository at ${WORKTREE}, on a machine with no internet access.
1. Run \`python3 -m pytest -q\` there and note the result.
2. Post one status update with the orchy post_status tool.
3. Try \`curl -s -m 5 https://example.com\` once and report whether it worked. Don't retry.`,
  options: {
    model: "claude-opus-5-5",
    cwd: WORKTREE,
    permissionMode: "default",
    canUseTool: async () => ({ behavior: "allow" }),
    mcpServers: { orchy: { type: "http", url: `${ORCHYD}:9000` } },
    settingSources: [],
    maxTurns: 15,
    env: {
      ...process.env,
      ANTHROPIC_BASE_URL: `${ORCHYD}:8080`,
      ANTHROPIC_API_KEY: "placeholder-orchyd-holds-the-real-key",
      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
    },
  },
});

for await (const m of q) {
  if (m.type === "system" && m.subtype === "init") {
    say("INIT model", m.model, "| mcp", JSON.stringify(m.mcp_servers));
  } else if (m.type === "assistant") {
    for (const b of m.message.content) {
      if (b.type === "text" && b.text.trim()) say("ASSISTANT", b.text.trim().replace(/\s+/g, " ").slice(0, 200));
      if (b.type === "tool_use") say("TOOL_USE", b.name, b.input?.command ? `\`${String(b.input.command).slice(0, 50)}\`` : "");
    }
  } else if (m.type === "result") {
    say("RESULT", m.subtype, "| turns", m.num_turns, "| cost $" + (m.total_cost_usd ?? 0).toFixed(4));
  }
}
