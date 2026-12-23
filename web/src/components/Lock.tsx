import { Show, createEffect, createSignal, on, onMount } from "solid-js";
import { addPasskey, phone, unlock, unlockPhone } from "../lib/phone";
import { covered, uncover } from "../lib/lock";

/** What a locked phone shows: orchy's mark, and Face ID. It lies over the page, which stays as it was. */
export default function Lock() {
  const [msg, setMsg] = createSignal("");
  const [code, setCode] = createSignal("");
  const [setUp, setSetUp] = createSignal(false);
  const byCode = () => setUp() || !phone()?.passkeys;
  // The buttons work all along, as iOS may leave an earlier try unanswered; only
  // the newest one counts.
  let tries = 0;
  const run = async (f: () => Promise<string>, quiet = false) => {
    const mine = ++tries;
    setMsg("");
    const bad = await f();
    if (mine !== tries) return;
    if (!bad) uncover(); else if (!quiet) setMsg(bad);
  };
  // Asked for at once. A browser that wants a tap first says no, which isn't
  // worth a word: the button is there.
  const now = () => { if (covered() && !byCode() && !document.hidden) run(unlockPhone, true); };
  onMount(now);
  createEffect(on(covered, (is) => { if (is) { setMsg(""); setSetUp(false); setCode(""); now(); } }, { defer: true }));
  return (
    <Show when={covered()}>
      <div class="lock" role="dialog" aria-modal="true" aria-label="orchy is locked">
        <svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="10" cy="10" r="2.5" class="core" /><circle cx="10" cy="10" r="8" class="ring" /><g class="moon"><circle cx="18" cy="10" r="1.6" /></g></svg>
        <h1>orchy</h1>
        <Show when={!byCode()} fallback={
          <form onSubmit={(e) => { e.preventDefault(); run(() => addPasskey(code())); }}>
            <p>On the Mac orchy runs on, open orchy settings, then Phone and other computers, and choose “Let a device approve”. Type the code it shows.</p>
            <input inputmode="numeric" autocomplete="one-time-code" maxlength="7" placeholder="000 000" aria-label="The code from the Mac orchy runs on" onInput={(e) => setCode(e.currentTarget.value)} />
            <button class="approve" disabled={code().replace(/\D/g, "").length !== 6}>Set up {unlock}</button>
            <Show when={phone()?.passkeys}><button type="button" class="linkbtn" onClick={() => { setSetUp(false); setMsg(""); }}>Back to {unlock}</button></Show>
          </form>}>
          <button class="approve" onClick={() => run(unlockPhone)}>Unlock with {unlock}</button>
          <button class="linkbtn" onClick={() => { setSetUp(true); setMsg(""); }}>This device isn't set up yet</button>
        </Show>
        <Show when={msg()}><p class="fielderr" role="alert">{msg()}</p></Show>
      </div>
    </Show>
  );
}
