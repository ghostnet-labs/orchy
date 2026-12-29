// Which message the one being written answers, in each room, and what is in a thread.
import { createSignal } from "solid-js";
import { room, type Row } from "./state";

const [all, setAll] = createSignal<Record<string, Row | undefined>>({});
export const replying = () => all()[room.id];
export const replyTo = (r?: Row) => setAll({ ...all(), [room.id]: r });

/** The thread a row is in, or would start. */
export const threadOf = (r: Row) => r.thread ?? r.id ?? "";
export const inThread = (thread: string) => room.rows.filter((r) => r.id === thread || r.thread === thread);
export const replies = (n: number) => (n === 1 ? "1 reply" : `${n} replies`);
