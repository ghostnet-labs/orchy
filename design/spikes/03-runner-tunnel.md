# Spike 3: the connection between a VM and orchyd

Status: done 2026-12-17. Model spend: about $0.11.

**Question:** can a VM be locked down so it reaches nothing at all except `orchyd`, not even the Mac's other services, while the Engineer's harness inside still gets the model proxy and orchy's room tools?

**Setup:** a throwaway Go program (`03-runner-tunnel/main.go`, Go 1.27.5) standing in for `orchyd`. It starts Softnet itself with a control socket, initialises the VM with every destination blocked, brings up WireGuard (`golang.zx2c4.com/wireguard` with its user-space gVisor network stack) at `10.77.0.1` inside its own process, asks Softnet to route the VM's `10.77.0.0/24` traffic through that tunnel, then starts Tart with the VM's network on the socket Softnet controls (`tart run --net-fd=3`). Over the tunnel it serves a test page (port 80), the model proxy holding the key (port 8080), and orchy's room tools over MCP via the official MCP Go SDK v1.9.1 (streamable HTTP, port 9000). The VM is the spike 2 Debian VM with Node and the Agent SDK.

## Results

| From inside the VM | Result |
|---|---|
| `orchyd` at `10.77.0.1` over the tunnel | reachable (HTTP and ping) |
| Model proxy at `10.77.0.1:8080` with a placeholder key | works; `orchyd` adds the real key (HTTP 200) |
| A service on the Mac listening on all interfaces | blocked |
| The Mac's AirPlay receiver (port 7000) | blocked |
| Internet by IP | blocked |
| DNS | fails (nothing to resolve with) |
| The Agent SDK, model calls through the tunnel, room tools over HTTP MCP through the tunnel | **works**: tests run, a status update reached `orchyd`'s MCP server, 13.3 s, $0.11 |

## How it fits together

1. `orchyd` makes two socket pairs: a datagram pair for the VM's Ethernet frames and a stream pair for Softnet's JSON-RPC control.
2. It starts `softnet --control-fd 3` and sends `softnet.initialize` with the VM's MAC address and `block: ["0.0.0.0/0"]`, attaching its end of the VM socket with `SCM_RIGHTS`. Softnet (SUID root) sets up the network and drops root.
3. It sends `softnet.wireguard.set` with no peers to get Softnet's public key and UDP port, configures its own in-process WireGuard device with that peer, then sends `softnet.wireguard.set` again with its own key, `routes: ["10.77.0.0/24"]` and the VM's tunnel address `10.77.1.2`.
4. It listens for the model proxy and MCP **only on the tunnel address, inside its own network stack**, so nothing else on the Mac is reachable from the VM, and nothing else on the Mac can reach those listeners.
5. It starts `tart run --net-fd=3` with the other end of the VM socket.

## Findings for orchy

1. **The isolation design is proved:** block everything, `@host` included, and reach `orchyd` only through Softnet's WireGuard tunnel, ending in `orchyd`'s own network stack.
2. **The runner needs no port tunnels of its own.** Inside the VM, `orchyd` is simply `10.77.0.1`, so the harness talks to the model proxy and MCP server directly. `orchy-runner` keeps only its real job (starting and steering the harness, running commands, streaming output), connecting to `orchyd` at `10.77.0.1` like anything else. The `OpenTunnel`, `TunnelData` and `TunnelClosed` frames in `proto/orchy/v1/runner.proto` can go.
3. **Room tools over MCP via streamable HTTP work with the Agent SDK** (`mcpServers: { orchy: { type: "http", url } }`), reported with `source: "dynamic"`.
4. **`orchyd` must close its copies of the sockets after handing them to Softnet and Tart.** The spike kept its copy of the VM socket, so Softnet never saw the VM disconnect and didn't exit when the VM stopped.
5. **The worktree must be mounted at boot.** After a reboot the share wasn't mounted and the SDK failed to start in a missing directory. The golden image should mount it automatically (fstab or a boot unit).
6. **Bind the WireGuard UDP port to loopback in the real build.** The spike used WireGuard's default bind, which listens on all interfaces. It only accepts the configured peer, but there's no reason to expose it.
7. **Set `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`** for the harness, since the VM has no internet anyway (not tested without it).
8. **`tart exec` keeps working under the lockdown,** since it doesn't use the VM's network.

## Next

Spike 4: a macOS golden image for supernova, with Node, the Agent SDK and the auto-mounted worktree baked in, and the timings for boot and reset.
