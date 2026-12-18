# Spike 2: the Agent SDK inside a VM

Status: done 2026-12-17. Total model spend: about $0.29 (all Claude Opus 5.5).

**Question:** can the Engineer's harness, the Claude Agent SDK, run inside a VM with every model call going through a proxy on the host that holds the key, with orchy's room tools over MCP, a permission check on every risky call, steering mid-run, Stop, and resume?

**Setup:** the Tart Debian VM from spike 1 (4 GB RAM), a small git repo shared in as the worktree, Node 20.19.2 and `@anthropic-ai/claude-agent-sdk` 0.3.352 installed in the VM (719 MB of `node_modules`, mostly the bundled Claude Code binary). A throwaway proxy on the Mac (`02-agent-sdk/proxy.py`) bound to the VM network's host address read the dedicated `orchy-anthropic` key from the Keychain, replaced the placeholder key the VM sent, forwarded to the API, and logged each request's shape without the key or contents. Normal NAT networking; the lockdown is spike 3's job. Harness scripts: `02-agent-sdk/run1.mjs` to `run3.mjs`.

## Results

| Test | Result |
|---|---|
| Model calls through the host proxy | All 20 requests succeeded. The VM only ever had a placeholder key (`ANTHROPIC_BASE_URL` plus a dummy `ANTHROPIC_API_KEY` in the SDK's `env` option) |
| Room tool over MCP | An in-process orchy server (`createSdkMcpServer` with a `post_status` tool) connected; the agent called it with a well-formed status |
| Permission check | `canUseTool` allowed edits inside the worktree and denied a `Write` to `/tmp/outside.txt`; the file was never created and the agent reported the refusal plainly |
| Real work | Run 1 found and fixed a planted bug and proved it with pytest: 11.8 s, $0.13 |
| Steer mid-run | A streamed user message with `priority: "next"` sent at 4.3 s was acted on at the next step (5.8 s): the agent undid an edit, skipped the dropped item and followed the new instruction; 11.7 s, $0.06 |
| Stop | `interrupt()` at 4.3 s stopped the run between steps (receipt `{"still_queued":[]}`), result `error_during_execution` |
| Resume | `query()` with `resume: <session id>` continued the same session (same id), and the agent knew exactly where it had stopped; 8.1 s total, $0.04 |
| SDK's own sandbox | Off by default (the `sandbox` option is unset); nothing in the runs needed or tripped it inside the VM |

## What the proxy saw

- Every call: `POST /v1/messages?beta=true`, streamed (SSE), `anthropic-version: 2023-06-01`, a long `anthropic-beta` list (`claude-code-20250219`, `interleaved-thinking-2025-05-14`, `context-management-2025-06-27`, `per-turn-control-2026-07-01`, `mid-conversation-tool-changes-2026-07-01`, `inline-tools-2026-09-15`, `advisor-tool-2026-03-01`, `thinking-token-count-2026-05-13`, `advanced-tool-use-2025-11-20`, `effort-2025-11-24`, `thinking-display-updates-2026-08-18`).
- The credential arrives in `x-api-key`; the proxy must drop it and add the real one.
- Body keys: `context_management`, `max_tokens`, `messages`, `metadata`, `model`, `output_config`, `stream`, `system`, `thinking`, `tools`.
- Each request carries `X-Claude-Code-Session-Id`, so the proxy can attribute spend to a run and task.
- Token usage is in the stream, so the proxy can meter every call against budgets.
- 4 of the 20 calls were side calls with no tools (short housekeeping calls the CLI makes); they are billed and must be counted.
- Longest single request: 3.2 s.

## Findings for orchy

1. **The design holds.** The SDK runs in the VM with no key and no host access beyond the proxy; the permission check, Steer, Stop and resume map directly onto the live run panel's buttons.
2. **Steer maps to `priority: "next"`.** A streamed user message with that priority is read at the next safe point, which is exactly orchy's rule. `now` and `later` also exist.
3. **After Stop, iterating the stream throws** (`Claude Code returned an error result: … stop_reason=tool_use`) after the `error_during_execution` result. `orchy-runner` must treat that as the normal end of a stopped run, not a crash.
4. **A stop can land mid-task** (here, after one file was written and before its test): the worktree is left as it was at that step. orchy's rule that the Engineer commits after each coherent step is what makes a stop safe; a resumed session sees the state correctly.
5. **`canUseTool` fires only where a call would otherwise need approval.** Read-only shell commands ran without reaching it. Inside a VM that is acceptable, but `orchyd` should also log every tool call (the SDK's `PreToolUse` hook) so the Inspector sees all of them, not only the gated ones.
6. **Cost per small task is low but not zero:** $0.02 to $0.13 per run here, with good cache reuse (69k of 87k input tokens read from cache in run 1).
7. **The VM image needs Node and the SDK preinstalled.** Installing them took about 6 minutes in the VM (apt) plus the npm install; a golden image removes that from every task.

## Next

Spike 3 replaces the throwaway proxy and the in-process MCP server with the real shape: `orchy-runner` in the VM reaching `orchyd` only through Softnet's WireGuard tunnel, with the model proxy and room tools over it, and the network otherwise blocked.
