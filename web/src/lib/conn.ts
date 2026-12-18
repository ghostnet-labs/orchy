// One WebSocket to orchyd: subscribe from the last seen seq, fold what arrives
// into the store, reconnect from where it left off, and send commands.
import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { createSignal } from "solid-js";
import {
  ClientFrameSchema, ServerFrameSchema, type CommandResult, type CommandSchema,
} from "../gen/orchy/v1/client_pb";

type Frame = MessageInitShape<typeof ClientFrameSchema>["frame"];
export type Action = MessageInitShape<typeof CommandSchema>["action"];
import { applyEvent, applyOutput, markLoaded, resetRoom, room } from "./state";

export const [online, setOnline] = createSignal(false);
let ws: WebSocket | undefined;
let roomId = "";
let nextId = 1;
let quiet: number | undefined;
const pending = new Map<string, (r: CommandResult) => void>();

export async function connect() {
  const ids: string[] = await fetch("/api/rooms").then((r) => r.json()).catch(() => []);
  const wanted = new URLSearchParams(location.search).get("room");
  roomId = wanted ?? ids[0] ?? "demo";
  resetRoom(roomId);
  open(0);
}

function open(attempt: number) {
  ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`);
  ws.binaryType = "arraybuffer";
  ws.onopen = () => {
    setOnline(true);
    attempt = 0;
    send({ case: "subscribe", value: { roomId, afterSeq: room.lastSeq, includeLiveOutput: true } });
  };
  ws.onmessage = (m) => {
    const f = fromBinary(ServerFrameSchema, new Uint8Array(m.data as ArrayBuffer));
    switch (f.frame.case) {
      case "event":
        applyEvent(f.frame.value);
        // The replay ends when frames stop arriving for a moment; from then on
        // new events are news (the stream marks them, notifications fire).
        clearTimeout(quiet);
        if (!room.loaded) quiet = window.setTimeout(markLoaded, 250);
        break;
      case "output": applyOutput(f.frame.value); break;
      case "result": pending.get(f.frame.value.requestId)?.(f.frame.value); pending.delete(f.frame.value.requestId); break;
      case "error":
        if (f.frame.value.code === "behind") ws?.close(); // resubscribe from lastSeq
        else console.warn("orchyd:", f.frame.value.message);
    }
  };
  ws.onclose = () => {
    setOnline(false);
    setTimeout(() => open(attempt + 1), Math.min(500 * 2 ** attempt, 8000));
  };
}

function send(frame: Frame, requestId = "") {
  if (ws?.readyState !== WebSocket.OPEN) return false;
  ws.send(toBinary(ClientFrameSchema, create(ClientFrameSchema, { requestId, frame })));
  return true;
}

/** Sends one of the person's commands to the current room. */
export function command(action: Action): Promise<CommandResult> {
  const requestId = String(nextId++);
  return new Promise((resolve) => {
    pending.set(requestId, resolve);
    const sent = send({ case: "command", value: { roomId, action } }, requestId);
    if (!sent) { pending.delete(requestId); resolve({ ok: false, message: "orchyd is offline" } as CommandResult); }
  });
}
