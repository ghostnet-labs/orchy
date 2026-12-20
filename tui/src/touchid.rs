//! Approving on a Mac that follows another: the Orchy app there asks for Touch
//! ID over the terminal, and signs the answer. See mac/touchid.swift.
use std::path::PathBuf;
use std::process::Command;

use tokio::sync::mpsc::UnboundedSender;

use crate::net::Net;

/// The app's program, if this Mac follows another and has it.
pub fn app() -> Option<PathBuf> {
    let home = PathBuf::from(std::env::var_os("HOME")?);
    std::fs::metadata(home.join("Library/Application Support/orchy/home")).ok()?;
    let app = home.join("Applications/Orchy.app/Contents/MacOS/orchy-notify");
    app.exists().then_some(app)
}

/// Runs the app without holding up the screen, and says how it went.
pub fn run(app: PathBuf, args: Vec<String>, done: &'static str, tx: UnboundedSender<Net>) {
    std::thread::spawn(move || {
        let _ = tx.send(match Command::new(app).args(args).output() {
            Ok(o) if o.status.success() => Net::TouchId(done.into(), true),
            Ok(o) if o.status.code() == Some(3) => Net::Link,
            Ok(o) => Net::TouchId(String::from_utf8_lossy(&o.stderr).trim().into(), false),
            Err(e) => Net::TouchId(format!("the Orchy app didn't start: {e}"), false),
        });
    });
}
