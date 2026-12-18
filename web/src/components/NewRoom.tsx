import { Show, createResource, createSignal } from "solid-js";
import { Isolation } from "../gen/orchy/v1/common_pb";
import { createRoom, keys, online } from "../lib/conn";
import { focusComposer } from "./Stream";
import { setView } from "./Tabs";

// Making a room: a name, the repository its crew works on, and the kind of VM
// the work happens in. With a repository it starts with Morgan, Kai and Rowan.
export default function NewRoom() {
  const [error, setError] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [present] = createResource(keys);
  const [mac, setMac] = createSignal(false);
  let name!: HTMLInputElement, repo!: HTMLInputElement, branch!: HTMLInputElement;

  async function submit(e: Event) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    const failed = await createRoom(name.value.trim(), repo.value.trim(), branch.value.trim(), mac() ? Isolation.MACOS_VM : Isolation.LINUX_VM);
    setBusy(false);
    setError(failed);
    if (!failed) { setView("mission"); queueMicrotask(() => focusComposer()); }
  }

  return (
    <div class="page">
      <section class="pnl" style={{ "max-width": "620px", padding: "20px 22px" }} aria-labelledby="new-room">
        <h1 id="new-room" style={{ margin: "0 0 4px", "font-size": "18px" }}>New room</h1>
        <p style={{ margin: "0 0 16px", color: "var(--fg-3)" }}>
          Morgan plans, Kai writes the code in a VM, Rowan checks it, all on Claude Opus 5.5. Without a repository it's just you and Morgan.
        </p>
        <form onSubmit={submit} class="newroom">
          <label><span>Name</span><input ref={name} required maxlength="63" autocomplete="off" placeholder="supernova" autofocus /></label>
          <label><span>Repository</span><input ref={repo} autocomplete="off" placeholder="~/dev/supernova (optional)" class="m" /></label>
          <label><span>Base branch</span><input ref={branch} autocomplete="off" placeholder="main" class="m" /></label>
          <div>
            <span class="lbl2" id="vm-kind">Work happens in</span>
            <div class="effort" role="radiogroup" aria-labelledby="vm-kind">
              <button type="button" role="radio" aria-checked={!mac()} onClick={() => setMac(false)}>Linux VM</button>
              <button type="button" role="radio" aria-checked={mac()} onClick={() => setMac(true)}>macOS VM</button>
            </div>
          </div>
          <p class="note">The VM can reach nothing but orchyd: no internet, no files on your Mac. Your clone is only read. Finished work waits on branches in orchyd's own copy for you to fetch.</p>
          <Show when={present() && !present()!.anthropic}>
            <p class="err" role="alert">orchy has no Anthropic key yet. Settings shows the command that adds it.</p>
          </Show>
          <Show when={error()}><p class="err" role="alert">{error()}</p></Show>
          <button type="submit" class="approve" disabled={busy() || !online()}>{busy() ? "Making it…" : "Make the room"}</button>
        </form>
      </section>
    </div>
  );
}
