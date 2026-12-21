//! What the person is looking at and doing, and what each key does.
use std::path::PathBuf;
use std::time::{Duration, Instant};

use chrono::Local;
use crossterm::event::{KeyCode, KeyEvent, KeyModifiers};
use tokio::sync::mpsc::UnboundedSender;

use crate::net::Net;
use crate::pb::{self, client_frame::Frame, command::Action, server_frame::Frame as Got};
use crate::state::{Kind, Room};
use crate::theme;
use crate::touchid;

/// Which rows the room pane shows; the web UI has the same filters.
pub const FILTERS: [(&str, &[Kind]); 6] = [
    ("all", &[]),
    ("chat", &[Kind::Chat, Kind::Ask, Kind::Queue, Kind::Steer, Kind::Digest]),
    ("status", &[Kind::Status, Kind::Behind]),
    ("consults", &[Kind::Consult]),
    ("fixes", &[Kind::Fixed]),
    ("decisions", &[Kind::Decided, Kind::NeedsYou]),
];

/// A card must be on screen this long before its keys work, so a key meant for
/// the card before it can't answer one you haven't read.
const CARD_GUARD: Duration = Duration::from_millis(500);

#[derive(Default)]
pub struct Input {
    pub text: String,
    pub at: usize, // byte offset of the cursor
}

impl Input {
    fn set(&mut self, s: &str) {
        (self.text, self.at) = (s.into(), s.len());
    }
    /// Editing keys; false if the key isn't one.
    fn key(&mut self, k: &KeyEvent) -> bool {
        let before = self.text[..self.at].char_indices().next_back().map(|(i, _)| i);
        let after = self.text[self.at..].chars().next().map(|c| self.at + c.len_utf8());
        match k.code {
            KeyCode::Char('u') if k.modifiers.contains(KeyModifiers::CONTROL) => {
                self.text.drain(..self.at);
                self.at = 0;
            }
            KeyCode::Char('a') if k.modifiers.contains(KeyModifiers::CONTROL) => self.at = 0,
            KeyCode::Char('e') if k.modifiers.contains(KeyModifiers::CONTROL) => self.at = self.text.len(),
            KeyCode::Char('w') if k.modifiers.contains(KeyModifiers::CONTROL) => {
                let start = self.text[..self.at].trim_end().rfind(' ').map_or(0, |i| i + 1);
                self.text.drain(start..self.at);
                self.at = start;
            }
            KeyCode::Char(c) if !k.modifiers.intersects(KeyModifiers::CONTROL | KeyModifiers::ALT) => {
                self.text.insert(self.at, c);
                self.at += c.len_utf8();
            }
            KeyCode::Backspace => {
                if let Some(i) = before {
                    self.text.remove(i);
                    self.at = i;
                }
            }
            KeyCode::Delete if after.is_some() => {
                self.text.remove(self.at);
            }
            KeyCode::Left => self.at = before.unwrap_or(self.at),
            KeyCode::Right => self.at = after.unwrap_or(self.at),
            KeyCode::Home => self.at = 0,
            KeyCode::End => self.at = self.text.len(),
            _ => return false,
        }
        true
    }
}

fn no_low(model: &str) -> bool {
    model.starts_with("claude-opus-")
}

pub struct Jump {
    pub query: Input,
    pub sel: usize,
}

pub struct App {
    out: UnboundedSender<pb::ClientFrame>,
    pub online: bool,
    pub ever_online: bool,
    pub addr: String,
    pub rooms: Vec<Room>,
    pub cur: Option<usize>, // None is the fleet
    wanted: Option<String>, // --room, until that room is listed
    pub focus: u8,          // 1 crew graph, 2 crew progress, 3 recorder, 4 room, 5 live run
    pub filter: usize,
    pub scroll: usize, // lines up from the room's newest
    pub out_scroll: usize,
    pub scrub: Option<String>, // the run marked in the recorder
    pub composing: bool,
    pub input: Input,
    back: usize,   // how many sent messages back the composer shows; 0 is the draft
    draft: String, // what was half written, meanwhile
    pub jump: Option<Jump>,
    pub help: bool,
    pub reading: Option<usize>,    // the pull request on the card, from this line
    pub inspecting: Option<usize>, // the followed or marked run, from this line
    pub crew: Option<usize>,       // the crew editor, on this member
    pub fork: Option<usize>,       // the followed run on another model: which
    pub find: Option<Jump>,        // what was said, in any room
    pub removing: bool,            // them, awaiting y
    pub usage: Vec<crate::net::KeyUsage>,
    pub models: Vec<crate::net::Model>,
    pub stopping: Option<(String, String)>,                // room and run, awaiting y
    pub sel: usize,                                        // fleet: selected room
    pub inbox: usize,                                      // fleet: selected decision
    pub other: usize,                                      // options stepped past the recommended one on the card
    pub touch_id: Option<(PathBuf, UnboundedSender<Net>)>, // the app that asks for it, on a Mac that follows another
    asking: bool,                                          // it is on screen now
    card: Option<(String, Instant)>,                       // the decision the answer keys act on
    pub toast: Option<(String, bool, Instant)>,
    pub tick: usize,
    pub motion: bool,
    pub quit: bool,
    last_event: Instant,
    next_id: u64,
}

impl App {
    pub fn new(out: UnboundedSender<pb::ClientFrame>, addr: String, wanted: Option<String>, motion: bool) -> Self {
        App {
            out,
            online: false,
            ever_online: false,
            addr,
            rooms: vec![],
            cur: None,
            wanted,
            focus: 4,
            filter: 0,
            scroll: 0,
            out_scroll: 0,
            scrub: None,
            composing: false,
            input: Input::default(),
            back: 0,
            draft: String::new(),
            jump: None,
            help: false,
            reading: None,
            inspecting: None,
            crew: None,
            fork: None,
            find: None,
            removing: false,
            usage: vec![],
            models: vec![],
            stopping: None,
            sel: 0,
            inbox: 0,
            other: 0,
            touch_id: None,
            asking: false,
            card: None,
            toast: None,
            tick: 0,
            motion,
            quit: false,
            last_event: Instant::now(),
            next_id: 1,
        }
    }

    pub fn room(&self) -> Option<&Room> {
        self.rooms.get(self.cur?)
    }

    pub fn now(&self) -> i64 {
        Local::now().timestamp_millis()
    }

    pub fn midnight(&self) -> i64 {
        let now = Local::now();
        let day = now.date_naive().and_hms_opt(0, 0, 0).and_then(|t| t.and_local_timezone(Local).earliest());
        day.unwrap_or(now).timestamp_millis()
    }

    /// Every decision waiting, oldest first, with the index of its room.
    pub fn decisions(&self) -> Vec<(usize, &crate::state::Approval)> {
        let mut all: Vec<_> = self.rooms.iter().enumerate().flat_map(|(i, r)| r.waiting().map(move |a| (i, a))).collect();
        all.sort_by_key(|(_, a)| a.at);
        all
    }

    /// The decision the answer keys act on: this room's oldest, or the one
    /// selected in the fleet's inbox.
    pub fn card(&self) -> Option<(usize, &crate::state::Approval)> {
        match self.cur {
            Some(i) => self.rooms[i].waiting().next().map(|a| (i, a)),
            None => {
                let all = self.decisions();
                all.get(self.inbox.min(all.len().saturating_sub(1))).copied()
            }
        }
    }

    // ---- From orchyd ----

    pub fn net(&mut self, n: Net) {
        match n {
            Net::Online => {
                (self.online, self.ever_online) = (true, true);
                self.subscribe_all();
            }
            Net::Offline => self.online = false,
            Net::TouchId(text, ok) => {
                self.asking = false;
                self.say(text, ok);
            }
            Net::Link => {
                self.asking = false;
                if self.cur.is_none() && !self.rooms.is_empty() {
                    self.open(0); // the box to type in is in a room
                }
                self.input.set("/link ");
                self.composing = true;
                self.say(
                    "Link this Mac once: in Settings on the Mac orchy runs on, choose Let a device approve, and type its code here".into(),
                    false,
                );
            }
            Net::Usage(list) => self.usage = list,
            Net::Models(list) => self.models = list,
            Net::Rooms(list) => {
                // Rooms archived or deleted since leave the fleet.
                let here = self.cur.map(|i| self.rooms[i].id.clone());
                self.rooms.retain(|r| list.iter().any(|x| x.id == r.id && !x.archived));
                self.cur = here.and_then(|id| self.rooms.iter().position(|r| r.id == id));
                self.sort_rooms();
                for info in list.into_iter().filter(|x| !x.archived) {
                    if self.rooms.iter().any(|r| r.id == info.id) {
                        continue;
                    }
                    self.rooms.push(Room::new(&info.id, &info.name, theme::hex(&info.colour)));
                    if self.online {
                        self.subscribe(self.rooms.len() - 1);
                    }
                }
                if let Some(w) = self.wanted.take() {
                    match self.rooms.iter().position(|r| r.id == w || r.name == w) {
                        Some(i) => self.open(i),
                        None => self.say(format!("there's no room {w:?}; showing the fleet"), false),
                    }
                }
            }
            Net::Frame(f) => match f.frame {
                Some(Got::Event(ev)) => {
                    self.last_event = Instant::now();
                    if let Some(r) = self.rooms.iter_mut().find(|r| r.id == ev.room_id) {
                        r.apply(ev);
                    }
                }
                Some(Got::Output(c)) => {
                    if let Some(r) = self.rooms.iter_mut().find(|r| r.id == c.room_id) {
                        r.output(c);
                    }
                }
                Some(Got::Result(r)) if !r.ok => self.say(r.message, false),
                // Dropped for reading too slowly: pick up where each room left off.
                Some(Got::Error(e)) if e.code == "behind" => self.subscribe_all(),
                Some(Got::Error(e)) => self.say(e.message, false),
                _ => {}
            },
        }
    }

    /// Rooms the person put in order come first; what is selected stays so.
    fn sort_rooms(&mut self) {
        let id = |r: Option<&Room>| r.map(|r| r.id.clone());
        let (cur, sel) = (id(self.cur.and_then(|i| self.rooms.get(i))), id(self.rooms.get(self.sel)));
        self.rooms.sort_by_key(|r| if r.priority == 0 { i32::MAX } else { r.priority });
        let find = |id: Option<String>| id.and_then(|id| self.rooms.iter().position(|r| r.id == id));
        (self.cur, self.sel) = (find(cur), find(sel).unwrap_or(0));
    }

    /// Moves the selected room up or down among the others.
    fn move_room(&mut self, step: isize) {
        let to = self.sel.saturating_add_signed(step).min(self.rooms.len().saturating_sub(1));
        if to == self.sel || !self.online {
            return;
        }
        self.rooms.swap(self.sel, to);
        self.sel = to;
        for i in 0..self.rooms.len() {
            let priority = i as i32 + 1;
            if self.rooms[i].priority != priority {
                self.rooms[i].priority = priority;
                self.command(i, Action::SetRoomPriority(pb::SetRoomPriority { priority }));
            }
        }
    }

    // ---- The crew editor ----

    fn crew_key(&mut self, k: KeyEvent, at: usize) {
        let Some(i) = self.cur else {
            self.crew = None;
            return;
        };
        let all: Vec<(String, pb::MemberConfig, pb::MemberState)> =
            self.rooms[i].agents().map(|(id, m)| (id.clone(), m.config.clone(), m.state)).collect();
        let at = at.min(all.len().saturating_sub(1));
        self.crew = Some(at);
        if std::mem::take(&mut self.removing) {
            if k.code == KeyCode::Char('y')
                && let Some((id, ..)) = all.get(at)
            {
                self.command(i, Action::RemoveMember(pb::RemoveMember { member_id: id.clone() }));
            }
            return;
        }
        match (k.code, all.get(at)) {
            (KeyCode::Down | KeyCode::Char('j'), _) => self.crew = Some((at + 1).min(all.len().saturating_sub(1))),
            (KeyCode::Up | KeyCode::Char('k'), _) => self.crew = Some(at.saturating_sub(1)),
            (KeyCode::Char('m'), Some((id, c, _))) => {
                // An Engineer's coding tool is Anthropic's, so it stays on Claude.
                let may = |m: &&crate::net::Model| c.role() != pb::Role::Engineer || m.provider == "anthropic";
                let models: Vec<_> = self.models.iter().filter(may).collect();
                let now = models.iter().position(|m| m.id == c.model).map_or(0, |n| n + 1);
                let Some(to) = models.get(now % models.len().max(1)) else { return };
                let provider = if to.provider == "openai" { pb::Provider::Openai } else { pb::Provider::Anthropic };
                let mut c = pb::MemberConfig { model: to.id.clone(), provider: provider as i32, ..c.clone() };
                if no_low(&c.model) && c.effort() == pb::Effort::Low {
                    c.set_effort(pb::Effort::Medium);
                }
                self.command(i, Action::UpsertMember(pb::UpsertMember { member_id: id.clone(), config: Some(c) }));
            }
            (KeyCode::Char('e'), Some((id, c, _))) => {
                use pb::Effort::*;
                let levels: &[pb::Effort] = if no_low(&c.model) { &[Medium, High, Xhigh, Max] } else { &[Low, Medium, High, Xhigh, Max] };
                let now = levels.iter().position(|e| *e == c.effort()).map_or(0, |n| n + 1);
                let mut c = c.clone();
                c.set_effort(levels[now % levels.len()]);
                self.command(i, Action::UpsertMember(pb::UpsertMember { member_id: id.clone(), config: Some(c) }));
            }
            (KeyCode::Char('z'), Some((id, _, state))) => {
                let member_id = id.clone();
                let action = if *state == pb::MemberState::Paused {
                    Action::ResumeMember(pb::ResumeMember { member_id })
                } else {
                    Action::PauseMember(pb::PauseMember { member_id, ..Default::default() })
                };
                self.command(i, action);
            }
            (KeyCode::Char('+'), _) => {
                // The first role nobody has, as PLAN's defaults have it.
                use pb::{Effort, Role};
                let usual = [
                    ("morgan", "Morgan", Role::Director, Effort::Medium, 3, 40_000),
                    ("quinn", "Quinn", Role::TechLead, Effort::High, 5, 120_000),
                    ("kai", "Kai", Role::Engineer, Effort::High, 12, 0),
                    ("rowan", "Rowan", Role::Reviewer, Effort::High, 5, 200_000),
                ];
                let Some((id, name, role, effort, usd, cap)) = usual.into_iter().find(|u| all.iter().all(|a| a.1.role() != u.2)) else {
                    self.say("every role has someone; add more on the Crew page".into(), false);
                    return;
                };
                let config = pb::MemberConfig {
                    name: name.into(),
                    role: role as i32,
                    provider: pb::Provider::Anthropic as i32,
                    model: "claude-opus-5-5".into(),
                    effort: effort as i32,
                    budget: Some(pb::Money { micros: usd * 1_000_000 }),
                    context_cap_tokens: cap,
                    ..Default::default()
                };
                self.command(i, Action::UpsertMember(pb::UpsertMember { member_id: id.into(), config: Some(config) }));
            }
            (KeyCode::Char('D'), Some(_)) => self.removing = true,
            _ => self.crew = None,
        }
    }

    fn subscribe_all(&mut self) {
        for i in 0..self.rooms.len() {
            self.subscribe(i);
        }
    }

    fn subscribe(&mut self, i: usize) {
        let r = &self.rooms[i];
        let sub = pb::Subscribe { room_id: r.id.clone(), after_seq: r.last_seq, include_live_output: true };
        self.send(Frame::Subscribe(sub));
    }

    fn send(&mut self, frame: Frame) {
        let request_id = self.next_id.to_string();
        self.next_id += 1;
        let _ = self.out.send(pb::ClientFrame { request_id, frame: Some(frame) });
    }

    /// Sends one of the person's commands; false if orchyd is offline.
    fn command(&mut self, room: usize, action: Action) -> bool {
        if !self.online {
            self.say("orchyd is offline; nothing was sent".into(), false);
            return false;
        }
        let room_id = self.rooms[room].id.clone();
        self.send(Frame::Command(pb::Command { room_id, action: Some(action) }));
        true
    }

    pub fn say(&mut self, text: String, ok: bool) {
        self.toast = Some((text, ok, Instant::now()));
    }

    /// Called on every frame: animation, expiring messages, and what depends on time.
    pub fn on_tick(&mut self) {
        if self.motion {
            self.tick = self.tick.wrapping_add(1);
        }
        if self.toast.as_ref().is_some_and(|t| t.2.elapsed() > Duration::from_secs(if t.0.len() > 80 { 20 } else { 5 })) {
            self.toast = None;
        }
        // The replay is over when events stop arriving for a moment.
        if self.last_event.elapsed() > Duration::from_millis(250) {
            for r in self.rooms.iter_mut().filter(|r| r.last_seq > 0) {
                if !r.loaded {
                    r.seen = r.last_seq;
                }
                r.loaded = true;
            }
        }
        let id = self.card().map(|(i, a)| format!("{i}/{}", a.id));
        if self.card.as_ref().map(|c| &c.0) != id.as_ref() {
            self.card = id.map(|id| (id, Instant::now()));
            self.other = 0;
            self.reading = None;
        }
    }

    // ---- Keys ----

    pub fn key(&mut self, k: KeyEvent) {
        if k.code == KeyCode::Char('c') && k.modifiers.contains(KeyModifiers::CONTROL) {
            self.quit = true;
        } else if self.help {
            self.help = false;
        } else if let Some(at) = self.reading {
            match k.code {
                KeyCode::Down | KeyCode::Char('j') => self.reading = Some(at + 1),
                KeyCode::Up | KeyCode::Char('k') => self.reading = Some(at.saturating_sub(1)),
                KeyCode::PageDown | KeyCode::Char(' ') => self.reading = Some(at + 10),
                KeyCode::PageUp => self.reading = Some(at.saturating_sub(10)),
                _ => self.reading = None,
            }
        } else if let Some(at) = self.inspecting {
            match k.code {
                KeyCode::Down | KeyCode::Char('j') => self.inspecting = Some(at + 1),
                KeyCode::Up | KeyCode::Char('k') => self.inspecting = Some(at.saturating_sub(1)),
                KeyCode::PageDown | KeyCode::Char(' ') => self.inspecting = Some(at + 10),
                KeyCode::PageUp => self.inspecting = Some(at.saturating_sub(10)),
                _ => self.inspecting = None,
            }
        } else if let Some(at) = self.crew {
            self.crew_key(k, at);
        } else if let Some(at) = self.fork {
            let last = self.models.len().saturating_sub(1);
            match k.code {
                KeyCode::Down | KeyCode::Char('j') => self.fork = Some((at + 1).min(last)),
                KeyCode::Up | KeyCode::Char('k') => self.fork = Some(at.saturating_sub(1)),
                KeyCode::Enter => {
                    self.fork = None;
                    let Some((i, run)) = self.cur.and_then(|i| self.rooms[i].followed().map(|r| (i, r.id.clone()))) else { return };
                    let Some(model) = self.models.get(at).map(|m| m.id.clone()) else { return };
                    if self.command(i, Action::ForkRun(pb::ForkRun { run_id: run, model, ..Default::default() })) {
                        self.say("a coding run carries on that way; a turn is asked again, to read with i".into(), true);
                    }
                }
                _ => self.fork = None,
            }
        } else if self.find.is_some() {
            self.find_key(k);
        } else if let Some((room, run)) = self.stopping.take() {
            if k.code == KeyCode::Char('y')
                && let Some(i) = self.rooms.iter().position(|r| r.id == room)
            {
                self.command(i, Action::StopRun(pb::StopRun { run_id: run }));
            }
        } else if self.jump.is_some() {
            self.jump_key(k);
        } else if self.composing {
            self.compose_key(k);
        } else {
            match (k.code, self.cur) {
                (KeyCode::Char('q'), _) => self.quit = true,
                (KeyCode::Char('?'), _) => self.help = true,
                (KeyCode::Char('c'), _) => {
                    let name = theme::next();
                    self.say(format!("theme: {name}"), true);
                }
                (KeyCode::Char('/'), _) => self.find = Some(Jump { query: Input::default(), sel: 0 }),
                (KeyCode::Char('g'), _) => self.jump = Some(Jump { query: Input::default(), sel: 0 }),
                (KeyCode::Char('a'), _) => self.answer(pb::ApprovalAnswer::Approve),
                (KeyCode::Char('h'), _) => self.answer(pb::ApprovalAnswer::Hold),
                (KeyCode::Char('w'), _) => self.answer(pb::ApprovalAnswer::AskWhy),
                (KeyCode::Char('v'), _) => self.reading = self.card().and_then(|(_, a)| a.pr.as_ref()).map(|_| 0),
                (KeyCode::Char(']'), _) => self.other += 1,
                (KeyCode::Char('['), _) => self.other = self.other.saturating_sub(1),
                (_, Some(i)) => self.room_key(k, i),
                (_, None) => self.fleet_key(k),
            }
        }
    }

    fn answer(&mut self, answer: pb::ApprovalAnswer) {
        let Some((i, a)) = self.card() else { return };
        let (id, chosen) = (a.id.clone(), a.option(self.other));
        // `a` takes the option shown, which `]` can move off the recommended one.
        let answer = if answer == pb::ApprovalAnswer::Approve && chosen != a.recommended { pb::ApprovalAnswer::ChooseOption } else { answer };
        if self.card.as_ref().is_none_or(|c| c.0 != format!("{i}/{id}") || c.1.elapsed() < CARD_GUARD) {
            return;
        }
        // On a Mac that follows another, approving takes Touch ID.
        if let Some((app, tx)) = self.touch_id.clone()
            && matches!(answer, pb::ApprovalAnswer::Approve | pb::ApprovalAnswer::ChooseOption)
        {
            if std::mem::replace(&mut self.asking, true) {
                return;
            }
            let mut args = vec!["--approve".into(), self.rooms[i].id.clone(), id];
            if answer == pb::ApprovalAnswer::ChooseOption {
                args.push(chosen.to_string());
            }
            touchid::run(app, args, "approved", tx);
            self.say("waiting for Touch ID…".into(), true);
            self.card = None;
            return;
        }
        let x = pb::AnswerApproval { approval_id: id, answer: answer as i32, chosen_option: chosen, note: String::new() };
        if self.command(i, Action::AnswerApproval(x)) {
            self.card = None; // until the next frame sees which card is up
        }
    }

    pub fn open(&mut self, i: usize) {
        self.leave();
        self.cur = Some(i);
        (self.scroll, self.out_scroll, self.scrub) = (0, 0, None);
        self.input.set("");
        self.back = 0;
    }

    /// Remembers how far the person has read the room on screen.
    fn leave(&mut self) {
        if let Some(r) = self.cur.and_then(|i| self.rooms.get_mut(i)) {
            r.seen = r.last_seq;
        }
    }

    /// Rows with every word typed, newest first: room, row.
    pub fn found(&self) -> Vec<(usize, &crate::state::Row)> {
        let Some(f) = &self.find else { return vec![] };
        let words: Vec<String> = f.query.text.to_lowercase().split_whitespace().map(String::from).collect();
        if words.is_empty() {
            return vec![];
        }
        let has = |r: &crate::state::Row| {
            let text = r.text.to_lowercase();
            words.iter().all(|w| text.contains(w))
        };
        let mut all: Vec<_> = self.rooms.iter().enumerate().flat_map(|(i, r)| r.rows.iter().filter(|x| has(x)).map(move |x| (i, x))).collect();
        all.sort_by_key(|(_, x)| std::cmp::Reverse(x.at));
        all.truncate(40);
        all
    }

    fn find_key(&mut self, k: KeyEvent) {
        let hits: Vec<usize> = self.found().iter().map(|f| f.0).collect();
        let Some(f) = &mut self.find else { return };
        match k.code {
            KeyCode::Esc => self.find = None,
            KeyCode::Down => f.sel = (f.sel + 1).min(hits.len().saturating_sub(1)),
            KeyCode::Up => f.sel = f.sel.saturating_sub(1),
            KeyCode::Enter => {
                if let Some(i) = hits.get(f.sel) {
                    self.find = None;
                    self.open(*i);
                }
            }
            _ => {
                f.query.key(&k);
                f.sel = 0;
            }
        }
    }

    fn toggle_pause(&mut self, i: usize) {
        let action = if self.rooms[i].paused { Action::ResumeRoom(pb::ResumeRoom {}) } else { Action::PauseRoom(pb::PauseRoom::default()) };
        self.command(i, action);
    }

    fn fleet_key(&mut self, k: KeyEvent) {
        let last = self.rooms.len().saturating_sub(1);
        match k.code {
            KeyCode::Down | KeyCode::Char('j') => self.sel = (self.sel + 1).min(last),
            KeyCode::Up | KeyCode::Char('k') => self.sel = self.sel.saturating_sub(1),
            KeyCode::Char('J') => self.move_room(1),
            KeyCode::Char('K') => self.move_room(-1),
            KeyCode::Enter if !self.rooms.is_empty() => self.open(self.sel),
            KeyCode::Tab => self.inbox = (self.inbox + 1) % self.decisions().len().max(1),
            KeyCode::Char('o') => {
                if let Some((i, _)) = self.card() {
                    self.open(i);
                }
            }
            KeyCode::Char('P') if !self.rooms.is_empty() => self.toggle_pause(self.sel),
            _ => {}
        }
    }

    fn room_key(&mut self, k: KeyEvent, i: usize) {
        let followed = self.rooms[i].followed().map(|r| (r.id.clone(), r.end == 0));
        match k.code {
            KeyCode::Char(c @ '1'..='5') => self.focus = c as u8 - b'0',
            KeyCode::Esc => {
                self.leave();
                (self.cur, self.sel) = (None, i);
            }
            KeyCode::Char('P') => self.toggle_pause(i),
            KeyCode::Char('i') if followed.is_some() => self.inspecting = Some(0),
            KeyCode::Char('C') => self.crew = Some(0),
            KeyCode::Char('f') if followed.is_some() && !self.models.is_empty() => self.fork = Some(0),
            KeyCode::Char('b') => {
                let since_seq = self.rooms[i].seen;
                if self.command(i, Action::BriefMe(pb::BriefMe { since_seq })) {
                    self.say("you'll be caught up here in the room".into(), true);
                }
            }
            KeyCode::Char('s') => {
                // Whoever is on the followed run, or whoever leads that helper.
                let r = &self.rooms[i];
                let who = r.followed().and_then(|f| r.members.get(&f.member));
                let who = who.and_then(|m| r.members.get(&m.parent)).or(who).map(|m| m.name.to_lowercase());
                self.compose(&who.map_or(String::new(), |n| format!("@{n} ")));
            }
            KeyCode::Char('p') => self.compose("@"),
            KeyCode::Char('x') => match followed {
                Some((run, true)) => self.stopping = Some((self.rooms[i].id.clone(), run)),
                _ => self.say("that run has already finished".into(), false),
            },
            KeyCode::Tab => {
                // The next run still going, so you can check on each agent in turn.
                let live: Vec<&String> = self.rooms[i].runs.iter().filter(|r| r.end == 0).map(|r| &r.id).collect();
                let at = live.iter().position(|id| followed.as_ref().is_some_and(|f| f.0 == **id));
                if let Some(id) = live.get(at.map_or(0, |a| a + 1) % live.len().max(1)) {
                    let id = id.to_string();
                    self.follow(i, id);
                }
            }
            KeyCode::Enter if self.focus == 3 && self.scrub.is_some() => {
                let id = self.scrub.take().unwrap_or_default();
                self.follow(i, id);
            }
            KeyCode::Enter => self.compose(""),
            KeyCode::Left | KeyCode::Right => {
                let step = if k.code == KeyCode::Right { 1 } else { -1 };
                if self.focus == 3 {
                    self.move_scrub(i, step);
                } else {
                    self.filter = (self.filter as isize + step).rem_euclid(FILTERS.len() as isize) as usize;
                    self.scroll = 0;
                }
            }
            KeyCode::Up | KeyCode::Char('k') => self.scroll_by(1),
            KeyCode::Down | KeyCode::Char('j') => self.scroll_by(-1),
            KeyCode::PageUp => self.scroll_by(10),
            KeyCode::PageDown => self.scroll_by(-10),
            KeyCode::End | KeyCode::Char('G') => (self.scroll, self.out_scroll) = (0, 0),
            _ => {}
        }
    }

    fn follow(&mut self, i: usize, run: String) {
        self.rooms[i].picked = run;
        self.out_scroll = 0;
    }

    fn scroll_by(&mut self, n: isize) {
        let at = if self.focus == 5 { &mut self.out_scroll } else { &mut self.scroll };
        *at = at.saturating_add_signed(n);
    }

    fn move_scrub(&mut self, i: usize, step: isize) {
        let r = &self.rooms[i];
        let Some(last) = r.runs.len().checked_sub(1) else { return };
        let cur = self.scrub.as_ref().or(r.followed().map(|f| &f.id)).and_then(|id| r.runs.iter().position(|x| x.id == *id));
        let at = cur.unwrap_or(last).saturating_add_signed(step).min(last);
        self.scrub = Some(r.runs[at].id.clone());
    }

    // ---- The composer ----

    fn compose(&mut self, text: &str) {
        self.composing = true;
        if !text.is_empty() {
            self.input.set(text);
        }
    }

    /// Names that finish the @mention at the cursor.
    pub fn mentions(&self) -> Vec<String> {
        let typed = &self.input.text[..self.input.at];
        let Some(at) = typed.rfind('@') else { return vec![] };
        let part = typed[at + 1..].to_lowercase();
        if part.contains(char::is_whitespace) || typed[..at].ends_with(|c: char| !c.is_whitespace()) {
            return vec![];
        }
        let Some(r) = self.room() else { return vec![] };
        r.agents().map(|(_, m)| m.name.to_lowercase()).filter(|n| n.starts_with(&part) && *n != part).take(5).collect()
    }

    fn compose_key(&mut self, k: KeyEvent) {
        match k.code {
            KeyCode::Esc => self.composing = false,
            KeyCode::Tab => {
                if let Some(name) = self.mentions().first() {
                    let at = self.input.text[..self.input.at].rfind('@').unwrap_or(0);
                    let rest = self.input.text.split_off(self.input.at);
                    self.input.text.truncate(at);
                    self.input.text.push_str(&format!("@{name} "));
                    self.input.at = self.input.text.len();
                    self.input.text.push_str(&rest);
                }
            }
            KeyCode::Enter => self.submit(),
            KeyCode::Up => self.recall(self.back + 1),
            KeyCode::Down if self.back > 0 => self.recall(self.back - 1),
            _ => {
                let was = self.input.text.len();
                if self.input.key(&k) && self.input.text.len() != was {
                    self.back = 0;
                }
            }
        }
    }

    /// Puts a message the person sent here before in the composer, or, at 0, what
    /// was half written.
    fn recall(&mut self, back: usize) {
        let Some(r) = self.room() else { return };
        let sent = r.sent();
        if back > sent.len() {
            return;
        }
        let text = if back > 0 { sent[back - 1].clone() } else { std::mem::take(&mut self.draft) };
        if self.back == 0 {
            self.draft = std::mem::take(&mut self.input.text);
        }
        self.input.set(&text);
        self.back = back;
    }

    fn submit(&mut self) {
        let Some(i) = self.cur else { return };
        let text = self.input.text.trim().to_string();
        if text.is_empty() {
            self.composing = false;
            return;
        }
        if let Some(code) = text.strip_prefix("/link").map(str::trim)
            && let Some((app, tx)) = self.touch_id.clone()
        {
            touchid::run(app, vec!["--link".into(), code.replace(' ', "")], "linked; press a on a card to approve it with Touch ID", tx);
            self.input.set("");
            self.composing = false;
            return;
        }
        // A plain message has no kind: the Director sorts it.
        let message = |kind: pb::MessageKind, text: &str| {
            Action::SendMessage(pb::SendMessage { kind: kind as i32, text: text.into(), thread_id: String::new() })
        };
        let action = match text.strip_prefix('/').map(|t| t.split_once(' ').unwrap_or((t, ""))) {
            None => message(pb::MessageKind::Chat, &text),
            Some(("pause", why)) => Action::PauseRoom(pb::PauseRoom { reason: why.trim().into() }),
            Some(("resume", _)) => Action::ResumeRoom(pb::ResumeRoom {}),
            Some(("queue", t)) => message(pb::MessageKind::Queue, t),
            Some(("steer", t)) => message(pb::MessageKind::Steer, t),
            Some((other, _)) => {
                self.say(format!("/{other} isn't a command: try /pause, /resume, /queue or /steer"), false);
                return;
            }
        };
        if self.command(i, action) {
            // One sent again leaves what was half written.
            let draft = if self.back > 0 { std::mem::take(&mut self.draft) } else { String::new() };
            self.input.set(&draft);
            self.back = 0;
            (self.composing, self.scroll) = (false, 0);
        }
    }

    // ---- The jump popup ----

    /// Rooms matching what's typed, best first; None is the fleet.
    pub fn jump_list(&self) -> Vec<Option<usize>> {
        let q = self.jump.as_ref().map_or(String::new(), |j| j.query.text.to_lowercase());
        let mut hits: Vec<(usize, Option<usize>)> = self
            .rooms
            .iter()
            .enumerate()
            .filter_map(|(i, r)| fuzzy(&q, &r.name.to_lowercase()).map(|s| (s, Some(i))))
            .chain(fuzzy(&q, "fleet").map(|s| (s, None)))
            .collect();
        hits.sort_by_key(|h| h.0);
        hits.into_iter().map(|h| h.1).collect()
    }

    fn jump_key(&mut self, k: KeyEvent) {
        let list = self.jump_list();
        let Some(j) = &mut self.jump else { return };
        let go = match k.code {
            KeyCode::Esc => {
                self.jump = None;
                return;
            }
            // g0 and g1 to g9 go straight there.
            KeyCode::Char('0') if j.query.text.is_empty() => Some(None),
            KeyCode::Char(c @ '1'..='9') if j.query.text.is_empty() => {
                let i = c as usize - '1' as usize;
                (i < self.rooms.len()).then_some(Some(i))
            }
            KeyCode::Enter => list.get(j.sel).copied(),
            KeyCode::Down => {
                j.sel = (j.sel + 1).min(list.len().saturating_sub(1));
                None
            }
            KeyCode::Up => {
                j.sel = j.sel.saturating_sub(1);
                None
            }
            _ => {
                j.query.key(&k);
                j.sel = 0;
                None
            }
        };
        if let Some(to) = go {
            self.jump = None;
            match to {
                Some(i) => self.open(i),
                None => self.cur = None,
            }
        }
    }
}

/// Matches q's letters in order; lower is better (tight and early matches).
fn fuzzy(q: &str, name: &str) -> Option<usize> {
    let (mut from, mut score) = (0, 0);
    for c in q.chars() {
        let i = name[from..].find(c)?;
        score += i;
        from += i + c.len_utf8();
    }
    Some(score)
}

#[cfg(test)]
pub mod tests {
    use super::*;
    use crate::pb::event::Body;
    use crate::state::tests::ev;
    use tokio::sync::mpsc::{UnboundedReceiver, unbounded_channel};

    pub fn press(app: &mut App, keys: &str) {
        for c in keys.chars() {
            let code = match c {
                '\n' => KeyCode::Enter,
                '\t' => KeyCode::Tab,
                '\x1b' => KeyCode::Esc,
                c => KeyCode::Char(c),
            };
            app.key(KeyEvent::new(code, KeyModifiers::NONE));
        }
    }

    fn sent(rx: &mut UnboundedReceiver<pb::ClientFrame>) -> Vec<Action> {
        std::iter::from_fn(|| rx.try_recv().ok())
            .filter_map(|f| match f.frame {
                Some(Frame::Command(c)) => c.action,
                _ => None,
            })
            .collect()
    }

    fn app() -> (App, UnboundedReceiver<pb::ClientFrame>) {
        let (tx, rx) = unbounded_channel();
        let mut a = App::new(tx, "test".into(), None, false);
        a.online = true;
        a.rooms = vec![Room::new("r", "supernova", 0), Room::new("s", "swarm-finder", 0)];
        let rowan = pb::MemberConfig { name: "Rowan".into(), role: pb::Role::Reviewer as i32, ..Default::default() };
        a.rooms[0].apply(ev(1, "you", Body::MemberJoined(pb::MemberJoined { member_id: "rowan".into(), config: Some(rowan) })));
        (a, rx)
    }

    fn ask(app: &mut App, seq: i64, id: &str) {
        let b = pb::ApprovalRequested { approval_id: id.into(), ..Default::default() };
        app.rooms[0].apply(ev(seq, "morgan", Body::ApprovalRequested(b)));
    }

    #[test]
    fn a_decision_you_have_not_seen_yet_cannot_be_answered() {
        let (mut a, mut rx) = app();
        ask(&mut a, 2, "a1");
        a.on_tick();
        press(&mut a, "a"); // the card only just appeared
        assert!(sent(&mut rx).is_empty());
        a.card.as_mut().unwrap().1 -= CARD_GUARD;
        press(&mut a, "aa"); // the second press finds no card it has shown
        let got = sent(&mut rx);
        assert!(matches!(&got[..], [Action::AnswerApproval(x)] if x.approval_id == "a1"), "{got:?}");
    }

    #[test]
    fn on_a_mac_that_follows_approving_goes_through_touch_id() {
        let (mut a, mut rx) = app();
        let (tx, mut said) = unbounded_channel();
        a.touch_id = Some(("/usr/bin/false".into(), tx));
        ask(&mut a, 2, "a1");
        a.on_tick();
        a.card.as_mut().unwrap().1 -= CARD_GUARD;
        press(&mut a, "a");
        assert!(a.asking && sent(&mut rx).is_empty(), "it must not go to orchyd without it");
        let Some(Net::TouchId(_, false)) = said.blocking_recv() else { panic!("it went well") };
        a.net(Net::Link);
        press(&mut a, "123 456\n"); // only the code is left to type
        assert!(!a.composing && sent(&mut rx).is_empty(), "a code must not go to the room");
        a.net(Net::TouchId("cancelled".into(), false));
        a.on_tick();
        a.card.as_mut().unwrap().1 -= CARD_GUARD;
        press(&mut a, "h"); // holding takes no more than it did
        assert!(matches!(&sent(&mut rx)[..], [Action::AnswerApproval(x)] if x.answer() == pb::ApprovalAnswer::Hold));
    }

    #[test]
    fn rooms_are_put_in_order_and_the_crew_edited() {
        let (mut a, mut rx) = app();
        press(&mut a, "J");
        let got = sent(&mut rx);
        assert!(got.len() == 2 && a.rooms[1].id == "r" && a.sel == 1 && a.rooms[1].priority == 2, "{got:?}");
        a.open(1);
        a.models = ["claude-opus-5-5", "claude-fable-5-2"].map(|id| crate::net::Model { id: id.into(), provider: "anthropic".into() }).to_vec();
        press(&mut a, "C+meDn");
        let got = sent(&mut rx);
        let Action::UpsertMember(new) = &got[0] else { panic!("{got:?}") };
        assert_eq!(new.member_id, "morgan");
        assert!(matches!(&got[1], Action::UpsertMember(x) if x.config.as_ref().unwrap().model == "claude-opus-5-5"), "{got:?}");
        assert!(got.len() == 3, "removed without a yes: {got:?}");
        press(&mut a, "Dy");
        assert!(matches!(&sent(&mut rx)[..], [Action::RemoveMember(x)] if x.member_id == "rowan"));
    }

    #[test]
    fn what_was_said_is_found_and_runs_forked() {
        let (mut a, mut rx) = app();
        let say = |text: &str| Body::MessagePosted(pb::MessagePosted { text: text.into(), kind: pb::MessageKind::Chat as i32, ..Default::default() });
        a.rooms[0].apply(ev(2, "rowan", say("use a Blue button")));
        a.rooms[1].apply(ev(1, "rowan", say("blue is fine")));
        press(&mut a, "/blue but");
        assert_eq!(a.found().len(), 1);
        press(&mut a, "\n");
        assert_eq!((a.cur, a.find.is_none()), (Some(0), true));
        a.models = vec![crate::net::Model { id: "claude-fable-5-2".into(), provider: "anthropic".into() }];
        a.rooms[0].apply(pb::Event { run_id: "x".into(), ..ev(3, "rowan", Body::RunStarted(pb::RunStarted::default())) });
        press(&mut a, "f\n\x1b");
        assert!(matches!(&sent(&mut rx)[..], [Action::ForkRun(x)] if x.run_id == "x" && x.model == "claude-fable-5-2"));
        a.open(0);
        press(&mut a, "b");
        assert!(matches!(&sent(&mut rx)[..], [Action::BriefMe(x)] if x.since_seq == 3));
    }

    #[test]
    fn another_option_can_be_chosen() {
        let (mut a, mut rx) = app();
        let b = pb::ApprovalRequested {
            approval_id: "a1".into(),
            options: vec!["A".into(), "B".into(), "C".into()],
            recommended_option: 2,
            ..Default::default()
        };
        a.rooms[0].apply(ev(2, "morgan", Body::ApprovalRequested(b)));
        a.on_tick();
        a.card.as_mut().unwrap().1 -= CARD_GUARD;
        press(&mut a, "]]a"); // past C, round to A, then B
        assert!(matches!(&sent(&mut rx)[..], [Action::AnswerApproval(x)] if x.chosen_option == 1 && x.answer() == pb::ApprovalAnswer::ChooseOption));
    }

    #[test]
    fn the_composer_completes_names_and_sends() {
        let (mut a, mut rx) = app();
        press(&mut a, "g1");
        assert_eq!(a.cur, Some(0));
        press(&mut a, "p");
        press(&mut a, "ro\tis it ready?\n");
        let got = sent(&mut rx);
        assert!(matches!(&got[..], [Action::SendMessage(m)] if m.text == "@rowan is it ready?"), "{got:?}");
    }

    #[test]
    fn the_arrows_bring_back_what_was_sent() {
        let (mut a, mut rx) = app();
        let said =
            |kind: pb::MessageKind, text: &str| Body::MessagePosted(pb::MessagePosted { kind: kind as i32, text: text.into(), ..Default::default() });
        for (n, who, body) in [
            (2, "you", said(pb::MessageKind::Chat, "first")),
            (3, "morgan", said(pb::MessageKind::Chat, "an answer")),
            (4, "you", said(pb::MessageKind::Queue, "later")),
            (5, "you", said(pb::MessageKind::Chat, "first")),
        ] {
            a.rooms[0].apply(ev(n, who, body));
        }
        a.open(0);
        press(&mut a, "\nhalf");
        let arrow = |a: &mut App, code, want: &str| {
            a.key(KeyEvent::new(code, KeyModifiers::NONE));
            assert_eq!(a.input.text, want);
        };
        arrow(&mut a, KeyCode::Up, "first");
        arrow(&mut a, KeyCode::Up, "/queue later");
        arrow(&mut a, KeyCode::Up, "/queue later"); // nothing older
        arrow(&mut a, KeyCode::Down, "first");
        arrow(&mut a, KeyCode::Down, "half");
        arrow(&mut a, KeyCode::Up, "first");
        press(&mut a, "\n");
        assert!(matches!(&sent(&mut rx)[..], [Action::SendMessage(m)] if m.text == "first"));
        assert_eq!(a.input.text, "half");
    }

    #[test]
    fn a_message_is_kept_while_offline() {
        let (mut a, mut rx) = app();
        a.open(0);
        a.online = false;
        press(&mut a, "\nhello\n");
        assert!(sent(&mut rx).is_empty());
        assert_eq!(a.input.text, "hello");
    }

    #[test]
    fn stopping_a_run_needs_a_yes() {
        let (mut a, mut rx) = app();
        let mut e = ev(2, "rowan", Body::RunStarted(pb::RunStarted::default()));
        e.run_id = "run1".into();
        a.rooms[0].apply(e);
        a.open(0);
        press(&mut a, "xn");
        assert!(sent(&mut rx).is_empty());
        press(&mut a, "xy");
        assert!(matches!(&sent(&mut rx)[..], [Action::StopRun(s)] if s.run_id == "run1"));
    }

    #[test]
    fn jump_finds_rooms_by_scattered_letters() {
        let (mut a, _rx) = app();
        press(&mut a, "gswf");
        assert_eq!(a.jump_list(), vec![Some(1)]);
        press(&mut a, "\n");
        assert_eq!(a.cur, Some(1));
    }
}
