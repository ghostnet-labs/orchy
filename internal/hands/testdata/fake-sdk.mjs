// Stands in for the Claude Agent SDK in tests. The task prompt is the script,
// one step per line:
//   RUN <shell>          a Bash call
//   TOOL <name> <json>   a room tool, over MCP as the SDK does it
//   MODEL <json>         a model call through orchyd's proxy; prints the status
//   STEER                waits for a steering message and says it
//   SESSION              says which session this is, and whether it was taken up again
//   COMPACT              says where its context would be summed up, and that it was
//   HANG                 waits until it is interrupted
import { execSync } from "node:child_process";

export function query({ prompt, options }) {
  let interrupted, n = 0;
  const stop = new Promise((r) => (interrupted = r));
  const input = prompt[Symbol.asyncIterator]();
  const rpc = async (session, method, params, id) => {
    const r = await fetch(options.mcpServers.orchy.url, {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json, text/event-stream", ...(session && { "mcp-session-id": session }) },
      body: JSON.stringify({ jsonrpc: "2.0", method, params, ...(id && { id }) }),
    });
    const text = await r.text();
    const data = text.split("\n").find((l) => l.startsWith("data:"))?.slice(5) ?? text;
    return { session: r.headers.get("mcp-session-id"), result: data.trim() ? JSON.parse(data).result ?? JSON.parse(data).error : null };
  };
  async function* run() {
    const { session } = await rpc(null, "initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "fake", version: "1" } }, 1);
    await rpc(session, "notifications/initialized", {});
    if (options.resume === "s-gone") throw new Error("No conversation found");
    yield { type: "system", subtype: "init", session_id: options.resume ?? `s-${Math.random().toString(36).slice(2)}`, mcp_servers: [{ name: "orchy", status: "connected" }] };
    const script = (await input.next()).value.message.content;
    for (const line of script.split("\n")) {
      const [, verb, rest] = /^(RUN|TOOL|MODEL|STEER|HANG|SESSION|COMPACT)\b ?(.*)$/.exec(line.trim()) ?? [];
      if (!verb) continue;
      const id = `t${++n}`;
      let name = "Bash", args = { command: rest }, out = "", failed = false;
      if (verb === "SESSION") { yield { type: "assistant", message: { content: [{ type: "text", text: options.resume ? `resumed${options.resumeSessionAt ? ` at ${options.resumeSessionAt}${options.forkSession ? ", apart" : ""}` : ""}` : "new" }] } }; continue; }
      if (verb === "COMPACT") {
        yield { type: "assistant", message: { content: [{ type: "text", text: `at ${options.settings?.autoCompactWindow}` }] } };
        yield { type: "system", subtype: "compact_boundary", compact_metadata: { trigger: "auto", pre_tokens: 198000, post_tokens: 24000 } };
        continue;
      }
      if (verb === "HANG") { await stop; throw new Error("interrupted"); }
      if (verb === "STEER") { yield { type: "assistant", message: { content: [{ type: "text", text: `steered: ${(await input.next()).value.message.content}` }] } }; continue; }
      if (verb === "TOOL") [, name, args] = /^(\S+) (.*)$/.exec(rest).map((x, i) => (i === 2 ? JSON.parse(x) : x));
      if (verb === "MODEL") args = { command: "model call" };
      yield { type: "assistant", message: { content: [{ type: "tool_use", id, name: verb === "TOOL" ? `mcp__orchy__${name}` : name, input: args }] } };
      if (verb === "RUN") {
        try { out = execSync(rest, { cwd: options.cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }); } catch (e) { failed = true; out = `${e.stdout}${e.stderr}`; }
      } else if (verb === "TOOL") {
        const { result } = await rpc(session, "tools/call", { name, arguments: args }, n + 1);
        out = result.content?.[0]?.text ?? result.message; failed = !!result.isError || !result.content;
      } else {
        const r = await fetch(`${options.env.ANTHROPIC_BASE_URL}/v1/messages`, { method: "POST", headers: { "content-type": "application/json", "x-api-key": options.env.ANTHROPIC_API_KEY }, body: rest });
        out = `${r.status} ${await r.text()}`; failed = !r.ok;
      }
      yield { type: "user", uuid: `u${n}`, message: { content: [{ type: "tool_result", tool_use_id: id, content: out, is_error: failed }] } };
    }
    yield { type: "result", subtype: "success", result: "script done" };
    while (!(await input.next()).done);
  }
  const it = run();
  it.interrupt = async () => interrupted();
  return it;
}
