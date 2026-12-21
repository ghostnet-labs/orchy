// A line that says what a tap just did, on a phone, where what it changed may be out of sight.
import { createSignal } from "solid-js";
const [toast, setToast] = createSignal("");
export { toast };
let timer: number | undefined;
export function tell(text: string) { clearTimeout(timer); setToast(text); timer = window.setTimeout(() => setToast(""), 3500); }
