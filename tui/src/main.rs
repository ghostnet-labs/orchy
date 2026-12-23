//! orchy's terminal UI: the fleet and each room's mission control, live from
//! orchyd over the same WebSocket the web UI uses.
mod app;
mod net;
mod state;
mod theme;
mod touchid;
mod ui;

#[allow(clippy::large_enum_variant)] // generated from ../proto
pub mod pb {
    include!(concat!(env!("OUT_DIR"), "/orchy.v1.rs"));
}

use std::time::Duration;

use anyhow::{Result, bail};
use crossterm::event::{Event, EventStream, KeyEventKind};
use futures_util::StreamExt;
use tokio::sync::mpsc::unbounded_channel;

const HELP: &str = "\
Usage:
  orchy-tui [options]

Description:
  Watch and steer orchy's rooms from the terminal. Needs orchyd running on this
  machine, or following it on another (orchy join). Over SSH, run it on the
  machine orchyd runs on.

Options:
  --addr HOST:PORT  where orchyd listens (default 127.0.0.1:7477)
  --room NAME       open this room instead of the fleet
  --no-motion       no spinners or other animation (NO_COLOR does this too)
  -h, --help        show this help
";

#[tokio::main(flavor = "current_thread")]
async fn main() -> Result<()> {
    let no_colour = std::env::var_os("NO_COLOR").is_some_and(|v| !v.is_empty());
    let (mut addr, mut room, mut motion) = ("127.0.0.1:7477".to_string(), None, !no_colour);
    let mut args = std::env::args().skip(1);
    while let Some(a) = args.next() {
        match (a.as_str(), args.len()) {
            ("-h" | "--help", _) => {
                print!("{HELP}");
                return Ok(());
            }
            ("--no-motion", _) => motion = false,
            ("--addr", 1..) => addr = args.next().unwrap_or_default(),
            ("--room", 1..) => room = args.next(),
            ("--addr" | "--room", _) => bail!("{a} needs a value"),
            _ => bail!("unknown option {a}; see orchy-tui --help"),
        }
    }

    let (net_tx, mut net_rx) = unbounded_channel();
    let (out_tx, out_rx) = unbounded_channel();
    tokio::spawn(net::socket(addr.clone(), net_tx.clone(), out_rx));
    tokio::spawn(net::rooms(addr.clone(), net_tx.clone()));

    theme::load();
    // Only for the orchyd this Mac follows, not another one given with --addr.
    let touch_id = if addr == "127.0.0.1:7477" { touchid::app().map(|a| (a, net_tx.clone())) } else { None };
    let mut app = app::App::new(out_tx, addr, room, motion);
    app.touch_id = touch_id;
    app.net_tx = Some(net_tx);
    let mut term = ratatui::try_init()?; // restores the terminal on panic too
    let mut keys = EventStream::new();
    // Animation needs 8 frames a second; without it, once a second moves the clocks.
    let mut frame = tokio::time::interval(Duration::from_millis(125));
    let (mut dirty, mut n) = (true, 0u32);
    let done = loop {
        tokio::select! {
            k = keys.next() => match k {
                Some(Ok(Event::Key(k))) if k.kind != KeyEventKind::Release => {
                    app.key(k);
                    if app.quit { break Ok(()) }
                }
                Some(Ok(Event::Resize(..))) => {}
                Some(Ok(_)) => continue,
                Some(Err(e)) => break Err(e.into()),
                None => break Ok(()),
            },
            Some(m) = net_rx.recv() => {
                app.net(m);
                while let Ok(m) = net_rx.try_recv() { app.net(m); }
                dirty = true;
                continue; // drawn on the next frame, however fast events arrive
            }
            _ = frame.tick() => {
                app.on_tick();
                n += 1;
                if !dirty && !app.motion && !n.is_multiple_of(8) { continue }
            }
        }
        if let Err(e) = term.draw(|f| ui::draw(f, &mut app)) {
            break Err(e.into());
        }
        dirty = false;
    };
    ratatui::restore();
    done
}
