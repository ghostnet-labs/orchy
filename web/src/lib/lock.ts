// A phone is locked until Face ID, and again once orchy has been off its screen
// for a while. orchyd holds the lock: locked, it answers nothing about the
// rooms. This has the page go by it, and covers what is on screen in time.
import { createEffect, createMemo, createRoot, createSignal } from "solid-js";
import { phone, refetchPhone } from "./phone";

const RELOCK = 15 * 60_000, SAY = 60_000; // relockAfter in internal/server/lock.go

let seen = Date.now(); // when orchyd last heard that the page is on screen
const [away, setAway] = createSignal(false); // too long, whatever orchyd will say
/** Whether the lock is what there is to see. A memo, as Face ID is asked for each time this turns true. */
export const covered = createRoot(() => createMemo(() => phone.latest?.lock === "locked" || (away() && phone.latest?.lock === "open")));

/** Takes the cover off, once Face ID said yes. */
export const uncover = () => { seen = Date.now(); setAway(false); };

/** Tells orchyd that this page is on the screen, and finds out if that is too late. */
export async function stay() {
  if (phone.latest?.lock !== "open" || document.hidden) return;
  const r = await fetch("/api/phone/here", { method: "POST" }).catch(() => null);
  if (r?.ok) uncover(); else if (r?.status === 401) await refetchPhone();
}

/** Runs f once the phone is open, which any other device is already, and each time it is opened again. */
export function whenOpen(first: () => void, again: () => void) {
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) return;
    if (Date.now() - seen > RELOCK) setAway(true);
    if (phone.latest?.lock === "locked") refetchPhone(); else stay();
  });
  setInterval(stay, SAY);
  createRoot(() => {
    let begun = false, was = true;
    createEffect(() => {
      if (phone.loading && !phone.latest) return;
      const is = covered();
      if (!is && was) {
        seen = Date.now();
        if (begun) again(); else { begun = true; first(); }
      }
      // What lies under the lock is out of reach, and stays as it was.
      const root = document.getElementById("root")!;
      root.inert = is;
      root.style.visibility = is ? "hidden" : "";
      was = is;
    });
  });
}
