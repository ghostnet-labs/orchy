import "@fontsource-variable/geist";
import "@fontsource-variable/geist-mono";
import "./styles.css";
import { Show } from "solid-js";
import { render } from "solid-js/web";
import { Board, CrewProgress, Queue, Spend } from "./components/Crew";
import Header from "./components/Header";
import Recorder from "./components/Recorder";
import { LiveRun, NeedsYou } from "./components/Right";
import { Stream } from "./components/Stream";
import { connect, online } from "./lib/conn";
import { room } from "./lib/state";

function App() {
  return (
    <div class="app">
      <Header />
      <Show when={!online()}><div class="banner" role="alert">orchyd isn't answering; reconnecting. The crew keeps working without this page.</div></Show>
      <main class="cols">
        <div class="col"><CrewProgress /><Board /><Queue /><Spend /></div>
        <div class="col"><Recorder /><Stream /></div>
        <div class="col right"><NeedsYou /><LiveRun /></div>
      </main>
      <Show when={room.paused}><div class="sr" role="status">The room is paused.</div></Show>
    </div>
  );
}

render(() => <App />, document.getElementById("root")!);
connect();
