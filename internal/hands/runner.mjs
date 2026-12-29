// orchy's runner, inside a room's VM. orchyd serves this file at each boot
// (images/boot.sh), so it always matches the orchyd it talks to. It does two
// things orchyd asks for: run a command, and run the coding harness (the
// Claude Agent SDK) on a task. Everything it sends is a claim from inside the
// VM; orchyd decides what to believe. Frames are orchy.v1 RunnerFrame and
// OrchydFrame as JSON (proto/orchy/v1/runner.proto).
import { execFileSync, spawn } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { isAbsolute, join, relative, resolve } from "node:path";

// What the harness keeps free of its window: it sums up this far before the end
// (measured on 2026-12-21: at 67,000 of 100,000). internal/model/plan.go has it too.
const KEPT = 33_000;

const ORCHYD = process.env.ORCHYD ?? "http://10.77.0.1";
if (ORCHYD === "http://10.77.0.1") { useOrchydsDNS(); outliveCommands(); }
const { query } = await import(process.env.ORCHY_SDK ?? "@anthropic-ai/claude-agent-sdk");

const ws = new WebSocket(`${ORCHYD.replace(/^http/, "ws")}/runner`);
const send = (frame) => ws.readyState === 1 && ws.send(JSON.stringify(frame));
ws.onopen = () => send({ hello: { runnerVersion: "1" } });
ws.onclose = ws.onerror = () => process.exit(1); // the boot service starts a fresh one

const execs = new Map();
const runs = new Map();

ws.onmessage = ({ data }) => {
  const f = JSON.parse(data);
  if (f.exec) exec(f.exec);
  else if (f.killExec) kill(execs.get(f.killExec.execId));
  else if (f.startHarness) harness(f.startHarness);
  else if (f.steerHarness) runs.get(f.steerHarness.runId)?.steer(f.steerHarness.text);
  else if (f.interruptHarness) runs.get(f.interruptHarness.runId)?.stop();
};

// orchyd answers every lookup with "no such name"; the DNS server the network
// hands out is blocked, and waiting for it would hang every tool that asks.
function useOrchydsDNS() {
  const sh = process.platform === "darwin"
    ? 'networksetup -listallnetworkservices | tail -n +2 | while read -r s; do sudo -n networksetup -setdnsservers "$s" 10.77.0.1; done'
    // systemd-resolved would go on asking the blocked server on the side.
    : 'sudo -n systemctl mask --now --runtime --quiet systemd-resolved.service systemd-resolved-varlink.socket systemd-resolved-monitor.socket 2>/dev/null; sudo -n rm -f /etc/resolv.conf; echo nameserver 10.77.0.1 | sudo -n tee /etc/resolv.conf >/dev/null';
  try { execFileSync("sh", ["-c", sh], { stdio: "inherit" }); } catch (e) { console.error(`DNS: ${e.message}`); }
}

// A command that needs more memory than there is fails by itself. systemd would
// stop this runner with it, and the run would lose its VM.
function outliveCommands() {
  if (process.platform !== "linux") return;
  const sh = 'd=/run/systemd/system/orchy-runner.service.d; sudo -n mkdir -p $d; printf "[Service]\\nOOMPolicy=continue\\n" | sudo -n tee $d/memory.conf >/dev/null; sudo -n systemctl daemon-reload';
  try { execFileSync("sh", ["-c", sh], { stdio: "inherit" }); } catch (e) { console.error(`memory: ${e.message}`); }
}

// ---- Commands ----

// Where Go, Rust and Python put the programs they install.
const PATH = [...["go/bin", ".cargo/bin", ".local/bin"].map((d) => join(homedir(), d)), process.env.PATH].join(":");
const env = { ...process.env, PATH, ORCHYD, NO_COLOR: "1", GIT_TERMINAL_PROMPT: "0" };
// The way to the package registries the person allowed, if any: through orchyd.
async function proxied() {
  const list = await fetch(`${ORCHYD}/registries`).then((r) => r.json()).catch(() => []);
  if (!list.length) return {};
  const via = /:\d+$/.test(ORCHYD) ? ORCHYD : `${ORCHYD}:80`; // curl and cargo take a proxy without a port to mean 1080
  const direct = "10.77.0.1,localhost,127.0.0.1";
  const go = list.includes("proxy.golang.org") ? { GOPROXY: `${ORCHYD}/go` } : {}; // it sends large modules on to a host that isn't allowed; orchyd follows that
  return { HTTPS_PROXY: via, https_proxy: via, NO_PROXY: direct, no_proxy: direct, ...go };
}
const kill = (child) => { try { child && process.kill(-child.pid, "SIGKILL"); } catch {} };

async function exec({ execId, argv, worktree, timeoutSeconds }) {
  const net = await proxied();
  const t0 = Date.now();
  const output = (stream) => (data) => send({ execOutput: { execId, stream, data: data.toString("base64") } });
  let child;
  try {
    child = spawn(argv[0], argv.slice(1), { cwd: worktree || homedir(), env: { ...env, ...net }, detached: true, stdio: ["ignore", "pipe", "pipe"] });
  } catch (e) { // such as a command too long to run
    output("OUTPUT_STREAM_STDERR")(Buffer.from(`${e.message}\n`));
    return send({ execExited: { execId, exitCode: 126, durationMs: "0" } });
  }
  execs.set(execId, child);
  const timer = setTimeout(() => kill(child), (timeoutSeconds || 60) * 1000);
  child.stdout.on("data", output("OUTPUT_STREAM_STDOUT"));
  child.stderr.on("data", output("OUTPUT_STREAM_STDERR"));
  let over = false;
  const end = (code) => {
    if (over) return;
    over = true;
    clearTimeout(timer);
    execs.delete(execId);
    send({ execExited: { execId, exitCode: code ?? 137, durationMs: String(Date.now() - t0) } });
  };
  child.on("error", (e) => { output("OUTPUT_STREAM_STDERR")(Buffer.from(`${e.message}\n`)); end(127); });
  child.on("close", end);
}

// ---- The coding harness ----

// What to say about a tool call: the file or the command, not its whole input.
const about = (name, input = {}) =>
  String(input.command ?? input.file_path ?? input.pattern ?? input.title ?? input.summary ?? input.doing ?? input.question ?? input.what ?? "").split("\n")[0].slice(0, 200);
const textOf = (content) =>
  typeof content === "string" ? content : (content ?? []).map((c) => c.text ?? "").join("\n");

// A task's runs share one session, so that work picked up again remembers what
// was tried. Where each checkout's is kept survives a restart of the VM.
const SESSIONS = join(homedir(), ".orchy-sessions.json");
const sessions = () => { try { return JSON.parse(readFileSync(SESSIONS, "utf8")); } catch { return {}; } };
const remember = (worktree, id) => { try { writeFileSync(SESSIONS, JSON.stringify({ ...sessions(), [worktree]: id })); } catch {} };

// Just after each step, the files as they are then and the place in the
// conversation, so that a run can be gone back to (StartHarness.back_to_step).
// The files are a commit outside every branch, made with an index of its own.
// plan.go keeps them the same way.
const STEPS = join(homedir(), ".orchy-steps");
const stepsOf = (run) => { try { return JSON.parse(readFileSync(join(STEPS, `${run}.json`), "utf8")); } catch { return { points: {} }; } };
const SNAP = `export GIT_INDEX_FILE="$(mktemp -u)"; git read-tree HEAD && git add -A && git update-ref "$1" "$(git commit-tree "$(git write-tree)" -p HEAD -m "$1" </dev/null)"; rm -f "$GIT_INDEX_FILE"; sync`;
const BACK = `git rev-parse -q --verify "$1" >/dev/null && git reset -q --hard && git clean -fdq && git reset -q --hard "$1^" && git read-tree -m -u HEAD "$1" && git reset -q`;
const git = (worktree, script, ref) => execFileSync("bash", ["-c", script, "orchy", ref], { cwd: worktree, stdio: "ignore" });

async function harness(job, fresh = false) {
  const { runId, worktree } = job;
  const emit = (type, body = {}) => send({ harnessEvent: { runId, type, json: Buffer.from(JSON.stringify(body)).toString("base64") } });
  let before = fresh ? undefined : sessions()[worktree], at;
  if (job.backToStep && !fresh) {
    const was = stepsOf(job.backToRun), point = was.points[job.backToStep];
    try {
      if (!point) throw new Error("no such step");
      git(worktree, BACK, `refs/orchy/${job.backToRun}/${job.backToStep}`);
      before = was.session; at = point;
    } catch { emit("text", { text: `Step ${job.backToStep} isn't kept any more, so this carries on from where the task is.` }); }
  }
  const points = {};
  let step = 0, batch = [], session;
  const net = await proxied();

  // Messages go in through a queue that stays open, so the run can be steered.
  const queue = [];
  let wake, closed = false;
  const nudge = () => { wake?.(); wake = undefined; };
  const say = (text, priority) => { queue.push({ type: "user", message: { role: "user", content: text }, parent_tool_use_id: null, ...(priority && { priority }) }); nudge(); };
  async function* messages() {
    for (;;) {
      while (queue.length) yield queue.shift();
      if (closed) return;
      await new Promise((r) => (wake = r));
    }
  }
  const close = () => { closed = true; nudge(); };

  const inside = (p) => { const r = relative(worktree, resolve(worktree, p)); return r === "" || (!r.startsWith("..") && !isAbsolute(r)); };
  const model = job.model;
  let stopped = false, steered = 0;
  const open = new Map(); // tool calls under way
  let q;
  try {
    q = query({
      prompt: messages(),
      options: {
        model,
        effort: (job.effort ?? "EFFORT_MEDIUM").replace("EFFORT_", "").toLowerCase(), // unset fields are left out of the frame
        cwd: worktree,
        ...(before && { resume: before }),
        ...(at && { resumeSessionAt: at, forkSession: true }),
        systemPrompt: { type: "preset", preset: "claude_code", append: job.systemPrompt ?? "" },
        settingSources: ["project"],
        ...(job.compactAt && { settings: { autoCompactEnabled: true, autoCompactWindow: Number(job.compactAt) + KEPT } }),
        tools: ["Bash", "Read", "Edit", "Write", "Glob", "Grep"],
        mcpServers: { orchy: { type: "http", url: `${ORCHYD}/mcp` } },
        permissionMode: "default",
        canUseTool: async (name, input) => {
          const path = input.file_path ?? input.notebook_path;
          return path && ["Write", "Edit"].includes(name) && !inside(path)
            ? { behavior: "deny", message: `Write only inside the task's worktree, ${worktree}.` }
            : { behavior: "allow" };
        },
        maxTurns: 200,
        env: {
          ...env, ...net,
          ANTHROPIC_BASE_URL: ORCHYD,
          ANTHROPIC_API_KEY: "orchyd-holds-the-real-key",
          CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
          // Test suites can take longer than the harness's two-minute default.
          BASH_DEFAULT_TIMEOUT_MS: "900000", BASH_MAX_TIMEOUT_MS: "1800000", MCP_TOOL_TIMEOUT: "600000",
          // Its housekeeping calls would use smaller models; orchyd refuses those.
          ANTHROPIC_SMALL_FAST_MODEL: model, ANTHROPIC_DEFAULT_HAIKU_MODEL: model, ANTHROPIC_DEFAULT_SONNET_MODEL: model, ANTHROPIC_DEFAULT_OPUS_MODEL: model,
        },
      },
    });
  } catch (e) {
    return emit("end", { ok: false, text: String(e?.message ?? e) });
  }
  runs.set(runId, {
    steer: (text) => { steered++; say(text, "next"); },
    stop: () => { stopped = true; Promise.resolve(q.interrupt()).catch(() => {}).finally(close); },
  });
  say(job.taskPrompt);

  let result = { ok: false, text: "the harness ended without a result" };
  let began = false;
  try {
    for await (const m of q) {
      if (m.type === "system" && m.subtype === "init") {
        const orchy = m.mcp_servers?.find((s) => s.name === "orchy");
        began = true;
        session = m.session_id;
        remember(worktree, session);
        emit("ready", { session: m.session_id, tools: orchy?.status ?? "missing" });
      } else if (m.type === "system" && m.subtype === "compact_boundary") {
        emit("compacted", { before: m.compact_metadata?.pre_tokens ?? 0, after: m.compact_metadata?.post_tokens ?? 0 });
      } else if (m.type === "assistant") {
        for (const b of m.message.content) {
          if (b.type === "text" && b.text.trim()) emit("text", { text: b.text.trim() });
          if (b.type === "tool_use") {
            const name = b.name.replace(/^mcp__orchy__/, "");
            open.set(b.id, { name, at: Date.now() });
            emit("tool", { id: b.id, name, about: about(name, b.input) });
          }
        }
      } else if (m.type === "user" && Array.isArray(m.message?.content)) {
        for (const b of m.message.content) {
          const call = b.type === "tool_result" && open.get(b.tool_use_id);
          if (!call) continue;
          open.delete(b.tool_use_id);
          batch.push(++step);
          for (const n of batch) points[n] = m.uuid; // all of one turn's answers belong together
          if (!open.size) {
            for (const n of batch) try { git(worktree, SNAP, `refs/orchy/${runId}/${n}`); } catch {} // this syncs the disk too, so a stop loses no work
            batch = [];
          }
          try { mkdirSync(STEPS, { recursive: true }); writeFileSync(join(STEPS, `${runId}.json`), JSON.stringify({ session, points })); } catch {}
          emit("tool_done", { id: b.tool_use_id, name: call.name, at: call.at, ms: Date.now() - call.at, failed: !!b.is_error, output: textOf(b.content).slice(0, 8000) });
        }
      } else if (m.type === "result") {
        result = { ok: m.subtype === "success" && !m.is_error, text: String(m.result ?? m.subtype) };
        if (steered > 0 && queue.length) continue; // a steer arrived as it finished
        close();
      }
    }
  } catch (e) {
    // After a stop the SDK's stream throws; that is how a stopped run ends (spike 2).
    if (!stopped && !result.ok) result = { ok: false, text: String(e?.message ?? e).split("\n")[0] };
  }
  runs.delete(runId);
  if (before && !began && !stopped) return harness(job, true); // that session is gone
  emit("end", { ...result, stopped });
}
