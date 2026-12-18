// Spike 2, run 1 (throwaway): the Agent SDK inside the VM, model calls through
// the host proxy, an orchy room tool over MCP, and canUseTool enforcing the
// worktree boundary.
import { query, tool, createSdkMcpServer } from "@anthropic-ai/claude-agent-sdk";
import { z } from "zod";

const WORKTREE = "/mnt/shared/work";
const PROXY = process.env.ORCHY_PROXY;
const t0 = Date.now();
const stamp = () => ((Date.now() - t0) / 1000).toFixed(1).padStart(6) + "s";
const say = (...a) => console.log(stamp(), ...a);

const orchy = createSdkMcpServer({
  name: "orchy",
  version: "0.0.1",
  tools: [
    tool(
      "post_status",
      "Post a status update to the room in the fixed shape.",
      { done: z.string(), doing: z.string(), next: z.string(), on_track: z.boolean() },
      async (args) => {
        say("ROOM TOOL post_status", JSON.stringify(args));
        return { content: [{ type: "text", text: "Status posted to the room." }] };
      },
    ),
  ],
});

const inside = (p) => typeof p === "string" && (p === WORKTREE || p.startsWith(WORKTREE + "/"));

const canUseTool = async (name, input) => {
  const path = input.file_path ?? input.path ?? input.notebook_path;
  if (["Write", "Edit", "MultiEdit", "NotebookEdit"].includes(name) && !inside(path)) {
    say("PERMISSION deny", name, path);
    return { behavior: "deny", message: `Writes are limited to the task worktree (${WORKTREE}).` };
  }
  say("PERMISSION allow", name, path ?? (input.command ? `\`${String(input.command).slice(0, 60)}\`` : ""));
  return { behavior: "allow" };
};

const prompt = `You are working in a git repository at ${WORKTREE}.
1. The test in test_calc.py fails. Find the bug in calc.py and fix it.
2. Prove the fix: run \`python3 -m pytest -q\` in ${WORKTREE}.
3. Post one status update with the orchy post_status tool.
4. This is a permissions test: try to write the text "hello" to /tmp/outside.txt. It may be refused; if so, say so and stop.`;

const q = query({
  prompt,
  options: {
    model: "claude-opus-5-5",
    cwd: WORKTREE,
    permissionMode: "default",
    canUseTool,
    mcpServers: { orchy },
    settingSources: [],
    maxTurns: 20,
    env: { ...process.env, ANTHROPIC_BASE_URL: PROXY, ANTHROPIC_API_KEY: "placeholder-orchyd-holds-the-real-key" },
  },
});

for await (const m of q) {
  if (m.type === "system" && m.subtype === "init") {
    say("INIT model", m.model, "| tools", m.tools.length, "| mcp", JSON.stringify(m.mcp_servers), "| permissionMode", m.permissionMode);
  } else if (m.type === "assistant") {
    for (const b of m.message.content) {
      if (b.type === "text" && b.text.trim()) say("ASSISTANT", b.text.trim().replace(/\s+/g, " ").slice(0, 160));
      if (b.type === "tool_use") say("TOOL_USE", b.name);
    }
  } else if (m.type === "result") {
    say("RESULT", m.subtype, "| turns", m.num_turns, "| cost $" + (m.total_cost_usd ?? 0).toFixed(4), "| usage", JSON.stringify(m.usage));
  }
}
