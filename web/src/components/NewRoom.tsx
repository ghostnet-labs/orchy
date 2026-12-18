import { Show, createResource, createSignal } from "solid-js";
import { createRoom, keys, online } from "../lib/conn";
import { focusComposer } from "./Stream";
import { setView } from "./Tabs";

// Making a room: a name, and the repository its crew works on. It starts with
// you and Morgan, the Director; the rest of the crew is added in Crew.
export default function NewRoom() {
  const [error, setError] = createSignal("");
  const [busy, setBusy] = createSignal(false);
  const [present] = createResource(keys);
  let name!: HTMLInputElement, repo!: HTMLInputElement, branch!: HTMLInputElement;

  async function submit(e: Event) {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    const failed = await createRoom(name.value.trim(), repo.value.trim(), branch.value.trim());
    setBusy(false);
    setError(failed);
    if (!failed) { setView("mission"); queueMicrotask(() => focusComposer()); }
  }

  return (
    <div class="page">
      <section class="pnl" style={{ "max-width": "620px", padding: "20px 22px" }} aria-labelledby="new-room">
        <h1 id="new-room" style={{ margin: "0 0 4px", "font-size": "18px" }}>New room</h1>
        <p style={{ margin: "0 0 16px", color: "var(--fg-3)" }}>
          Starts with you and Morgan, the Director, on Claude Opus 5.5. Morgan can answer, plan and queue work; the Engineer who writes the code comes next.
        </p>
        <form onSubmit={submit} class="newroom">
          <label><span>Name</span><input ref={name} required maxlength="63" autocomplete="off" placeholder="supernova" autofocus /></label>
          <label><span>Repository</span><input ref={repo} autocomplete="off" placeholder="~/dev/supernova (optional)" class="m" /></label>
          <label><span>Base branch</span><input ref={branch} autocomplete="off" placeholder="main" class="m" /></label>
          <p class="note">From a local clone, orchyd reads only the AGENTS.md or CLAUDE.md on that branch, and sends it to the model.</p>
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
