//! The connection to orchyd: one WebSocket that reconnects by itself, and the
//! list of rooms, polled. The app decides what to subscribe to and from where.
use std::time::Duration;

use anyhow::{Context, Result, bail};
use base64::prelude::*;
use futures_util::{SinkExt, StreamExt};
use prost::Message as _;
use serde::Deserialize;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpStream;
use tokio::sync::mpsc::{UnboundedReceiver, UnboundedSender};
use tokio_tungstenite::{connect_async, tungstenite::Message};

use crate::pb;

pub enum Net {
    Online,
    Offline,
    Rooms(Vec<RoomInfo>),
    Usage(Vec<KeyUsage>),
    Models(Vec<Model>),
    Frame(Box<pb::ServerFrame>),
    /// What a run that is over had printed: its room, and the end of it.
    Printed(String, Vec<pb::OutputChunk>),
    /// What became of asking for Touch ID: what to say, and whether it went well.
    TouchId(String, bool),
    /// This Mac has no key for it yet.
    Link,
}

/// A room as /api/rooms lists it; everything else comes from its events.
#[derive(Deserialize)]
pub struct RoomInfo {
    pub id: String,
    pub name: String,
    pub colour: String,
    #[serde(default)]
    pub archived: bool,
}

/// What a provider's key has cost this month.
#[derive(Deserialize, Clone)]
pub struct KeyUsage {
    pub provider: String,
    pub installed: bool,
    pub spent: f64,
    pub limit: f64,
    pub resets: String,
    #[serde(default)]
    pub elsewhere: f64,
    #[serde(default)]
    pub checked: Option<String>,
    pub report: Option<Report>,
}

/// What the whole account has cost, by the provider's count, and orchy's since.
#[derive(Deserialize, Clone)]
pub struct Report {
    pub total: f64,
    pub live: f64,
}

/// A model an agent can be given.
#[derive(Deserialize, Clone)]
pub struct Model {
    pub id: String,
    pub provider: String,
}

/// Keeps a WebSocket to orchyd open, passing frames both ways.
pub async fn socket(addr: String, tx: UnboundedSender<Net>, mut rx: UnboundedReceiver<pb::ClientFrame>) {
    let mut wait = Duration::from_millis(500);
    loop {
        if let Ok((ws, _)) = connect_async(format!("ws://{addr}/ws")).await {
            wait = Duration::from_millis(500);
            while rx.try_recv().is_ok() {} // written for the connection that dropped
            if tx.send(Net::Online).is_err() {
                return;
            }
            let (mut out, mut inc) = ws.split();
            loop {
                tokio::select! {
                    f = rx.recv() => {
                        let Some(f) = f else { return };
                        if out.send(Message::binary(f.encode_to_vec())).await.is_err() { break }
                    }
                    m = inc.next() => match m {
                        Some(Ok(Message::Binary(b))) => {
                            if let Ok(f) = pb::ServerFrame::decode(b) {
                                let _ = tx.send(Net::Frame(Box::new(f)));
                            }
                        }
                        Some(Ok(_)) => {}
                        _ => break,
                    }
                }
            }
            let _ = tx.send(Net::Offline);
        }
        tokio::time::sleep(wait).await;
        wait = (wait * 2).min(Duration::from_secs(8));
    }
}

/// Polls the room list, so a room created elsewhere shows up by itself.
pub async fn rooms(addr: String, tx: UnboundedSender<Net>) {
    for n in 0u32.. {
        if let Ok(list) = get(&addr, "rooms").await
            && tx.send(Net::Rooms(list)).is_err()
        {
            return;
        }
        if n.is_multiple_of(10) {
            if let Ok(list) = get(&addr, "usage").await {
                let _ = tx.send(Net::Usage(list));
            }
            if let Ok(list) = get(&addr, "models").await {
                let _ = tx.send(Net::Models(list));
            }
        }
        tokio::time::sleep(Duration::from_secs(3)).await;
    }
}

/// Fetches the end of what a run printed: orchyd sends it by itself only for
/// runs under way.
pub async fn printed(addr: String, room: String, run: String, tx: UnboundedSender<Net>) {
    #[derive(Deserialize)]
    struct Chunk {
        seq: i64,
        stream: i32,
        data: String,
    }
    if let Ok(list) = get::<Vec<Chunk>>(&addr, &format!("output?room={room}&run={run}")).await {
        let chunk = |c: Chunk| pb::OutputChunk {
            room_id: room.clone(),
            run_id: run.clone(),
            seq: c.seq,
            stream: c.stream,
            data: BASE64_STANDARD.decode(c.data).unwrap_or_default(),
        };
        let list = list.into_iter().map(chunk).collect();
        let _ = tx.send(Net::Printed(room, list));
    }
}

// One plain GET to this machine, so HTTP/1.0 by hand instead of an HTTP client.
async fn get<T: serde::de::DeserializeOwned>(addr: &str, what: &str) -> Result<T> {
    let mut s = TcpStream::connect(addr).await?;
    s.write_all(format!("GET /api/{what} HTTP/1.0\r\nHost: {addr}\r\n\r\n").as_bytes()).await?;
    let mut buf = String::new();
    s.read_to_string(&mut buf).await?;
    let (head, body) = buf.split_once("\r\n\r\n").context("no HTTP body")?;
    if head.split(' ').nth(1) != Some("200") {
        bail!("orchyd answered {}", head.lines().next().unwrap_or(""));
    }
    Ok(serde_json::from_str(body)?)
}
