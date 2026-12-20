import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import "./styles.css";
import "./screens.css";
import { Match, Show, Switch } from "solid-js";
import { render } from "solid-js/web";
import { Detail } from "./components/Detail";
import Fleet from "./components/Fleet";
import Palette from "./components/Palette";
import { PhoneSetup } from "./components/Phone";
import BrowserView, { hasBrowser } from "./components/Browser";
import Brief, { keepSeen } from "./components/Brief";
import Columns from "./components/Columns";
import Customize from "./components/Customize";
import Costs from "./components/Costs";
import Briefing from "./components/Briefing";
import Constellation from "./components/Constellation";
import Desks from "./components/Desks";
import Score from "./components/Score";
import { Cockpit, Focus } from "./components/Modes";
import Work from "./components/Work";
import CrewEditor from "./components/CrewEditor";
import Header from "./components/Header";
import NewRoom from "./components/NewRoom";
import SettingsPage from "./components/Settings";
import SetupWizard, { MovedAway } from "./components/Setup";
import Tabs from "./components/Tabs";
import { connect, online, rooms } from "./lib/conn";
import { looking, room } from "./lib/state";
import { applyLook } from "./lib/theme";
import { ask, brief, settingUp } from "./lib/setup";
import { view } from "./lib/view";

function App() {
  keepSeen();
  applyLook();
  return (
    <Show when={!brief()?.moved} fallback={<MovedAway />}>
    <Show when={!settingUp()} fallback={<SetupWizard />}>
    <div class="app" classList={{ looking: looking() > 0 }}>
      <Header />
      <Show when={!online()}><div class="banner" role="alert">orchyd isn't answering; reconnecting. The crew keeps working without this page.</div></Show>
      <PhoneSetup />
      <Tabs />
      <Switch>
        <Match when={view() === "new" || (online() && !rooms().length)}><NewRoom /></Match>
        <Match when={view() === "fleet"}><Fleet /></Match>
        <Match when={view() === "web" && hasBrowser()}><BrowserView /></Match>
        <Match when={view() === "work"}><Work /></Match>
        <Match when={view() === "costs"}><Costs /></Match>
        <Match when={view() === "focus"}><Focus /></Match>
        <Match when={view() === "cockpit"}><Cockpit /></Match>
        <Match when={view() === "constellation"}><Constellation /></Match>
        <Match when={view() === "score"}><Score /></Match>
        <Match when={view() === "briefing"}><Briefing /></Match>
        <Match when={view() === "desks"}><Desks /></Match>
        <Match when={view() === "crew"}><CrewEditor /></Match>
        <Match when={view() === "settings"}><SettingsPage /></Match>
        <Match when={view() === "mission" || view() === "web"}>
          <Columns />
        </Match>
      </Switch>
      <Detail />
      <Brief />
      <Customize />
      <Palette />
      <Show when={room.paused}><div class="sr" role="status">The room is paused.</div></Show>
    </div>
    </Show>
    </Show>
  );
}

// Known before anything is drawn, so that a new Mac opens on its setup.
ask().then(() => { render(() => <App />, document.getElementById("root")!); connect(); });
