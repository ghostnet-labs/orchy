import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import "./styles.css";
import { Match, Show, Switch } from "solid-js";
import { render } from "solid-js/web";
import { Board, CrewProgress, Spend } from "./components/Crew";
import { Noticed, Queue } from "./components/Queue";
import { Detail } from "./components/Detail";
import Fleet from "./components/Fleet";
import Palette from "./components/Palette";
import Brief, { keepSeen } from "./components/Brief";
import Costs from "./components/Costs";
import { Cockpit, Focus } from "./components/Modes";
import Work from "./components/Work";
import KeyUsage from "./components/KeyUsage";
import CrewEditor from "./components/CrewEditor";
import Header from "./components/Header";
import Recorder from "./components/Recorder";
import NewRoom from "./components/NewRoom";
import { LiveRun, NeedsYou } from "./components/Right";
import SettingsPage from "./components/Settings";
import { Stream } from "./components/Stream";
import Tabs, { view } from "./components/Tabs";
import { connect, online, rooms } from "./lib/conn";
import { looking, room } from "./lib/state";

function App() {
  keepSeen();
  return (
    <div class="app" classList={{ looking: looking() > 0 }}>
      <Header />
      <Show when={!online()}><div class="banner" role="alert">orchyd isn't answering; reconnecting. The crew keeps working without this page.</div></Show>
      <Tabs />
      <Switch>
        <Match when={view() === "new" || (online() && !rooms().length)}><NewRoom /></Match>
        <Match when={view() === "fleet"}><Fleet /></Match>
        <Match when={view() === "work"}><Work /></Match>
        <Match when={view() === "costs"}><Costs /></Match>
        <Match when={view() === "focus"}><Focus /></Match>
        <Match when={view() === "cockpit"}><Cockpit /></Match>
        <Match when={view() === "crew"}><CrewEditor /></Match>
        <Match when={view() === "settings"}><SettingsPage /></Match>
        <Match when={view() === "mission"}>
          <main class="cols">
            <div class="col"><CrewProgress /><Board /><Queue /><Noticed /><Spend /><KeyUsage /></div>
            <div class="col"><Recorder /><Stream /></div>
            <div class="col right"><NeedsYou /><LiveRun /></div>
          </main>
        </Match>
      </Switch>
      <Detail />
      <Brief />
      <Palette />
      <Show when={room.paused}><div class="sr" role="status">The room is paused.</div></Show>
    </div>
  );
}

render(() => <App />, document.getElementById("root")!);
connect();
