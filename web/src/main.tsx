import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import "./styles.css";
import "./screens.css";
import "./mobile.css";
import { Match, Show, Switch, createEffect } from "solid-js";
import { render } from "solid-js/web";

// As an app on an iPhone. Not every way of adding it says so, but Safari's own bars
// would leave the page much shorter than the screen.
if (isIPhone && (onHomeScreen() || screen.height - innerHeight < 70)) {
  document.documentElement.classList.add("homeapp");
  fullHeight(); // before Face ID's sheet is up
  visualViewport!.addEventListener("resize", fullHeight);
}

// Shortcut hints show only while ⌘ (or Ctrl) is held, so they don't crowd the page.
const keys = (on: boolean) => document.documentElement.classList.toggle("keys", on);
addEventListener("keydown", (e) => { if (e.key === "Meta" || e.key === "Control") keys(true); });
addEventListener("keyup", (e) => { if (e.key === "Meta" || e.key === "Control") keys(false); });
addEventListener("blur", () => keys(false));
import { Detail } from "./components/Detail";
import Fleet from "./components/Fleet";
import { PhoneSetup } from "./components/Phone";
import BrowserView, { hasBrowser } from "./components/Browser";
import Brief, { keepSeen } from "./components/Brief";
import Columns from "./components/Columns";
import Customize from "./components/Customize";
import Costs from "./components/Costs";
import Constellation from "./components/Constellation";
import Desks from "./components/Desks";
import { Viewer } from "./components/Attached";
import Work from "./components/Work";
import RoomBar from "./components/RoomBar";
import Lock from "./components/Lock";
import Mobile from "./components/Mobile";
import NewRoom from "./components/NewRoom";
import OrchySettings from "./components/OrchySettings";
import RoomSettings from "./components/RoomSettings";
import SetupWizard, { MovedAway } from "./components/Setup";
import Tabs from "./components/Tabs";
import { connect, online, reconnect, rooms, switchRoom } from "./lib/conn";
import { hold, keepFresh, outdated, reload } from "./lib/fresh";
import { whenOpen } from "./lib/lock";
import { fullHeight, isIPhone, onHomeScreen } from "./lib/phone";
import { looking, room } from "./lib/state";
import { applyLook } from "./lib/theme";
import { ask, brief, settingUp } from "./lib/setup";
import { away, flipSettings, home, setView, small, view } from "./lib/view";

// The pages that every size has; the rest of a phone's are in Mobile.tsx.
function Page() {
  return (
    <Switch>
      <Match when={view() === "new" || (online() && !rooms().length)}><NewRoom /></Match>
      <Match when={view() === "fleet"}><Fleet /></Match>
      <Match when={view() === "web" && hasBrowser()}><BrowserView /></Match>
      <Match when={view() === "work"}><Work /></Match>
      <Match when={view() === "costs"}><Costs /></Match>
      <Match when={view() === "constellation"}><Constellation /></Match>
      <Match when={view() === "desks"}><Desks /></Match>
      <Match when={view() === "settings"}><RoomSettings /></Match>
      <Match when={view() === "app" || view() === "devices"}><OrchySettings /></Match>
      <Match when={view() === "mission" || view() === "web"}>
        <Columns />
      </Match>
    </Switch>
  );
}

function App() {
  // On its icon, where it was put on a phone's Home Screen or a Dock.
  createEffect(() => { const n = rooms().reduce((n, r) => n + r.needs, 0); if (online()) navigator.setAppBadge?.(n).catch(() => {}); });
  keepSeen();
  keepFresh();
  return (
    <Show when={!brief()?.moved} fallback={<MovedAway />}>
    <Show when={!settingUp()} fallback={<SetupWizard />}>
    <div class="app" classList={{ looking: looking() > 0, mob: small() }}>
      <Show when={small()} fallback={<><Tabs /><Show when={!away() && rooms().length}><RoomBar /></Show></>}><Mobile><Page /></Mobile></Show>
      <Show when={!online()}><div class="banner" role="alert">orchyd isn't answering; reconnecting. The crew keeps working without this page.</div></Show>
      <Show when={online() && outdated()}><div class="banner new" role="status">orchy was updated. It reloads by itself once you pause. <button class="linkbtn" onClick={reload}>Reload now</button></div></Show>
      <Show when={!small()}><PhoneSetup /><Page /></Show>
      <Detail />
      <Brief />
      <Customize />
      <Viewer />
      <Show when={room.paused}><div class="sr" role="status">The room is paused.</div></Show>
    </div>
    </Show>
    </Show>
  );
}

// A notification clicked while orchy's own window shows this page (mac/window.swift).
addEventListener("orchy-room", (e) => { switchRoom((e as CustomEvent<string>).detail); setView(home()); });
addEventListener("orchy-settings", flipSettings); // its menu's Settings…, ⌘,

hold(settingUp); // the wizard is somewhere in its steps

// Known before anything is drawn, so that a new Mac opens on its setup.
// A phone is asked for Face ID before that, and has nothing to draw until then.
const lock = document.body.appendChild(document.createElement("div"));
render(() => { applyLook(); return <Lock />; }, lock);
whenOpen(() => ask().then(() => { render(() => <App />, document.getElementById("root")!); connect(); }), reconnect);
