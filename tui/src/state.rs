//! A room as the screen sees it, built only by folding the room's events and
//! live output in order, the same way orchyd and the web UI build theirs.
use std::collections::HashMap;

use chrono::{Local, TimeZone};

use crate::pb::{self, MemberState, OutputStream, Provider, Role, RunKind, RunResult, TaskState, event::Body};

pub struct Member {
    pub name: String,
    pub role: Role,
    pub model: String,
    pub provider: Provider,
    pub state: MemberState,
    pub left: bool,
    pub parent: String,
    pub config: pb::MemberConfig,
}

pub struct Task {
    pub title: String,
    pub owner: String,
    pub goal: String,
    pub state: TaskState,
    pub est_min: i32,
    pub behind_min: i32,
}

pub struct Step {
    pub tool: String,
    pub summary: String,
    pub at: i64,
    pub ms: i64,
    pub failed: bool,
}

pub struct Run {
    pub id: String,
    pub member: String,
    pub task: String,
    goal: String, // what its cost counts toward
    pub kind: RunKind,
    pub model: String,
    pub effort: &'static str,
    pub start: i64,
    pub end: i64, // 0 while running
    pub result: RunResult,
    pub steps: Vec<Step>,
    pub tokens: i64,
    pub cost: f64,
    pub context: (i64, i64), // tokens in its context, and where that is summed up
    pub latency: i64,
    pub summary: String, // how it ended, or what a fork answered
    pub out: Vec<(OutputStream, String)>,
    last_out: i64,
    fetched: bool, // its output was asked for
    partial: bool, // the last line isn't finished
}

#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Kind {
    Chat,
    Ask,
    Queue,
    Steer,
    Digest,
    Status,
    Heartbeat,
    Event,
    Consult,
    Fixed,
    Behind,
    NeedsYou,
    Decided,
}

pub struct Row {
    pub at: i64,
    pub kind: Kind,
    pub actor: String,
    pub to: String,
    pub text: String,
    id: String,                            // of the event it came from
    pub answers: Option<(String, String)>, // who said what it answers, and that
    thread: String,
    pub replies: Vec<(String, String)>, // who, what
    pub repeats: usize,
    pub since: i64,
    pub files: Vec<pb::FileChange>, // of what was handed in
}

pub struct Approval {
    pub id: String,
    pub summary: String,
    pub evidence: Vec<String>,
    pub options: Vec<String>,
    pub recommended: i32,
    pub at: i64,
    pub actor: String,
    pub answered: bool,
    pub pr: Option<pb::PullRequest>,
}

impl Approval {
    /// The option `steps` past the recommended one, wrapping around.
    pub fn option(&self, steps: usize) -> i32 {
        (self.recommended + (steps % self.options.len().max(1)) as i32) % self.options.len().max(1) as i32
    }
}

pub struct Consult {
    id: String,
    pub from: String,
    pub to: String,
    pub open: bool,
}

#[derive(Clone)]
pub struct Goal {
    pub id: String,
    pub title: String,
    pub budget: f64,
    active: bool,
    over: bool,
}

pub struct Queued {
    id: String,
    pub text: String,
    pub urgent: bool,
}

#[derive(Default)]
pub struct Room {
    pub id: String,
    pub name: String,
    pub colour: u32,
    pub repo: String,
    pub branch: String,
    pub cap: f64,
    lifted: (i64, f64), // when the cap was raised for a day, and to what
    pub paused: bool,
    pub priority: i32, // 1 goes first, 0 is unset
    pub goal: Option<Goal>,
    pub members: HashMap<String, Member>,
    pub order: Vec<String>,
    pub tasks: HashMap<String, Task>,
    pub task_order: Vec<String>,
    pub runs: Vec<Run>,
    pub rows: Vec<Row>,
    pub approvals: Vec<Approval>,
    pub consults: Vec<Consult>,
    pub eta: HashMap<String, i64>, // member → ETA from their last status
    pub queue: Vec<Queued>,
    goals: HashMap<String, Goal>, // every one, so that one set aside can come back
    pub last_seq: i64,
    event: String,      // the one being taken in
    pub seen: i64,      // the newest event when the person last left the room
    pub loaded: bool,   // the replay is over; later events are news
    pub picked: String, // the run picked to follow, if any
}

fn usd(m: &Option<pb::Money>) -> f64 {
    m.as_ref().map_or(0.0, |m| m.micros as f64 / 1e6)
}

fn millis(t: &prost_types::Timestamp) -> i64 {
    t.seconds * 1000 + t.nanos as i64 / 1_000_000
}

/// A model's name from its id, as its maker writes it: claude-opus-5-6 is
/// Opus 5.6, gpt-6.3-astra is GPT-6.3 Astra.
pub fn model_name(id: &str) -> String {
    let cap = |w: &str| w.get(..1).map_or(String::new(), |c| c.to_uppercase() + &w[1..]);
    let mut words: Vec<&str> = id.strip_prefix("claude-").unwrap_or(id).split('-').collect();
    if words.len() > 1 && words.last().is_some_and(|w| w.len() == 8 && w.bytes().all(|b| b.is_ascii_digit())) {
        words.pop(); // the day it was made
    }
    match words[..] {
        ["gpt", version, ref rest @ ..] => std::iter::once(format!("GPT-{version}")).chain(rest.iter().map(|w| cap(w))).collect::<Vec<_>>().join(" "),
        [name, ref version @ ..] if !version.is_empty() => format!("{} {}", cap(name), version.join(".")),
        _ => cap(id),
    }
}

pub fn effort(e: pb::Effort) -> &'static str {
    match e {
        pb::Effort::Low => "low",
        pb::Effort::Medium => "medium",
        pb::Effort::High => "high",
        pb::Effort::Xhigh => "xhigh",
        pb::Effort::Max => "max",
        pb::Effort::Unspecified => "default",
    }
}

pub fn hhmm(ms: i64) -> String {
    Local.timestamp_millis_opt(ms).single().map_or(String::new(), |t| t.format("%H:%M").to_string())
}

fn member(c: &pb::MemberConfig) -> Member {
    Member {
        name: c.name.clone(),
        role: c.role(),
        model: c.model.clone(),
        provider: c.provider(),
        state: MemberState::Idle,
        left: false,
        parent: c.parent_id.clone(),
        config: c.clone(),
    }
}

impl Room {
    pub fn new(id: &str, name: &str, colour: u32) -> Self {
        Room { id: id.into(), name: name.into(), colour, ..Default::default() }
    }

    pub fn apply(&mut self, ev: pb::Event) {
        if ev.seq <= self.last_seq {
            return; // replays after a reconnect may overlap
        }
        self.last_seq = ev.seq;
        self.event = ev.id.clone();
        let at = ev.at.as_ref().map_or_else(|| Local::now().timestamp_millis(), millis);
        let actor = ev.actor_id.clone();
        let Some(body) = ev.body else { return };
        match body {
            Body::RoomCreated(b) => {
                if !b.colour.is_empty() {
                    self.colour = crate::theme::hex(&b.colour);
                }
                self.name = b.name;
                if let Some(r) = b.repo {
                    (self.repo, self.branch) = (r.url, r.base_branch);
                }
                if let Some(s) = b.settings {
                    self.cap = usd(&s.daily_cap);
                }
            }
            Body::RoomSettingsChanged(b) => {
                if let Some(s) = b.settings {
                    self.cap = usd(&s.daily_cap);
                }
                self.news(at, actor, "changed the room's settings.".into());
            }
            Body::RoomPrioritySet(b) => self.priority = b.priority,
            Body::RoomPaused(b) => {
                self.paused = true;
                let why = if b.reason.is_empty() { String::new() } else { format!(": {}", b.reason) };
                self.row(at, Kind::Event, actor, format!("paused the room{why}."));
            }
            Body::RoomResumed(_) => {
                self.paused = false;
                self.row(at, Kind::Event, actor, "resumed the room.".into());
            }
            Body::MemberJoined(b) => {
                let Some(c) = b.config else { return };
                if c.role() != Role::Person {
                    self.news(at, actor, format!("added {} ({}).", c.name, model_name(&c.model)));
                }
                self.members.insert(b.member_id.clone(), member(&c));
                if !self.order.contains(&b.member_id) {
                    self.order.push(b.member_id);
                }
            }
            Body::MemberUpdated(b) => {
                let (Some(c), Some(m)) = (b.config, self.members.get_mut(&b.member_id)) else { return };
                let state = m.state;
                *m = Member { state, ..member(&c) };
                self.news(at, actor, format!("changed {}: {}, effort {}.", c.name, model_name(&c.model), effort(c.effort())));
            }
            Body::SubagentStarted(b) => {
                let Some(c) = b.config else { return };
                let at = self.order.iter().position(|id| *id == b.parent_id).map_or(self.order.len(), |i| i + 1);
                if !self.order.contains(&b.subagent_id) {
                    self.order.insert(at, b.subagent_id.clone());
                }
                self.members.insert(b.subagent_id, Member { state: MemberState::Working, parent: b.parent_id, ..member(&c) });
            }
            Body::SubagentFinished(b) => {
                if let Some(m) = self.members.get_mut(&b.subagent_id) {
                    m.left = true;
                }
            }
            Body::RunForked(b) => {
                if let Some(r) = self.runs.iter().find(|r| r.id == ev.run_id && r.kind == RunKind::Coding) {
                    let text = format!("had {} carry on with {}.", r.task, model_name(&b.model));
                    self.row(at, Kind::Event, actor, text);
                }
            }
            Body::MemberLeft(b) => {
                let Some(m) = self.members.get_mut(&b.member_id) else { return };
                m.left = true;
                let text = format!("removed {}; their messages stay.", m.name);
                self.row(at, Kind::Event, actor, text);
            }
            Body::MemberStateChanged(b) => {
                let s = b.state();
                if let Some(m) = self.members.get_mut(&b.member_id) {
                    m.state = s;
                }
            }
            Body::QueueItemAdded(b) => {
                let i = usize::try_from(b.position - 1).map_or(self.queue.len(), |i| i.min(self.queue.len()));
                self.row(at, Kind::Event, actor, format!("added to the Queue: {}", b.text));
                self.queue.insert(i, Queued { id: b.item_id, text: b.text, urgent: false });
            }
            Body::QueueReordered(b) => {
                self.queue.sort_by_key(|q| b.item_ids.iter().position(|id| *id == q.id).unwrap_or(usize::MAX));
            }
            Body::QueueItemEdited(b) => {
                if let Some(q) = self.queue.iter_mut().find(|q| q.id == b.item_id) {
                    q.text = b.text;
                }
            }
            Body::QueueItemHeld(b) => {
                if let Some(q) = self.queue.iter().find(|q| q.id == b.item_id) {
                    let text = format!("had “{}” wait for “{}” in {}.", q.text, b.goal_title, b.room_name);
                    self.row(at, Kind::Event, actor, text);
                }
            }
            Body::QueueItemReleased(b) => {
                if let Some(q) = self.queue.iter().find(|q| q.id == b.item_id) {
                    let text = format!("let “{}” go ahead: {}.", q.text, b.reason);
                    self.row(at, Kind::Event, actor, text);
                }
            }
            Body::QueueItemCancelled(b) => {
                if let Some(i) = self.queue.iter().position(|q| q.id == b.item_id) {
                    let q = self.queue.remove(i);
                    self.row(at, Kind::Event, actor, format!("took off the Queue: {}", q.text));
                }
            }
            Body::QueueItemMarkedUrgent(b) => {
                if let Some(i) = self.queue.iter().position(|q| q.id == b.item_id) {
                    let q = Queued { urgent: true, ..self.queue.remove(i) };
                    self.row(at, Kind::Event, actor, format!("marked as urgent: {}", q.text));
                    self.queue.insert(0, q);
                }
            }
            Body::EscalationRaised(b) => {
                let x = b.brief.unwrap_or_default();
                self.row(at, Kind::Consult, actor, format!("{} Cause: {} Recommends: {}", x.failed, x.root_cause, x.recommendation));
            }
            Body::RoomRestored(_) => self.row(at, Kind::Event, actor, "restored the room.".into()),
            Body::GoalStarted(b) => {
                self.queue.retain(|q| q.id != b.queue_item_id);
                self.row(at, Kind::Event, actor, format!("started the goal “{}”.", b.title));
                let goal = Goal { id: b.goal_id, title: b.title, budget: usd(&b.budget), active: true, over: false };
                self.goals.insert(goal.id.clone(), goal.clone());
                self.goal = Some(goal);
            }
            Body::GoalStateChanged(b) => {
                let s = b.state();
                let Some(g) = self.goals.get_mut(&b.goal_id) else { return };
                g.active = s == pb::GoalState::Active;
                g.over = matches!(s, pb::GoalState::Finished | pb::GoalState::Dropped);
                let g = g.clone();
                if let Some(now) = self.goal.as_mut().filter(|now| now.id == g.id) {
                    (now.active, now.over) = (g.active, g.over);
                }
                match s {
                    pb::GoalState::Paused => self.row(at, Kind::Event, actor, format!("set the goal “{}” aside.", g.title)),
                    pb::GoalState::Active if self.goal.as_ref().is_none_or(|now| now.id != g.id) => {
                        self.row(at, Kind::Event, actor, format!("took the goal “{}” up again.", g.title));
                        self.goal = Some(g);
                    }
                    _ => {}
                }
            }
            Body::TaskContractSet(b) => {
                let est = b.contract.and_then(|c| c.estimate).map_or(0, |e| e.minutes);
                if let Some(t) = self.tasks.get_mut(&b.task_id) {
                    t.est_min = est;
                }
            }
            Body::TaskEstimateChanged(b) => {
                let est = b.estimate.map_or(0, |e| e.minutes);
                if let Some(t) = self.tasks.get_mut(&b.task_id) {
                    (t.est_min, t.behind_min) = (est, 0);
                    self.row(at, Kind::Event, actor, format!("gave {} {est} minutes in all.", b.task_id));
                }
            }
            Body::GoalBudgetChanged(b) => {
                let to = usd(&b.budget);
                for g in self.goal.iter_mut().chain(self.goals.get_mut(&b.goal_id)).filter(|g| g.id == b.goal_id) {
                    g.budget = to;
                }
                self.row(at, Kind::Event, actor, format!("raised the goal's budget to ${to:.2}."));
            }
            Body::TaskCreated(b) => {
                let est = b.contract.and_then(|c| c.estimate).map_or(0, |e| e.minutes);
                self.task_order.push(b.task_id.clone());
                self.tasks.insert(
                    b.task_id,
                    Task { title: b.title, owner: b.owner_id, goal: b.goal_id, state: TaskState::Todo, est_min: est, behind_min: 0 },
                );
            }
            Body::TaskAssigned(b) => {
                if let Some(t) = self.tasks.get_mut(&b.task_id) {
                    t.owner = b.owner_id;
                }
            }
            Body::TaskStateChanged(b) => {
                let s = b.state();
                let Some(t) = self.tasks.get_mut(&b.task_id) else { return };
                t.state = s;
                let verb = match s {
                    TaskState::Done if t.owner == actor => "finished",
                    TaskState::Done => "passed",
                    TaskState::Review => "handed in",
                    TaskState::Blocked => "stopped",
                    TaskState::Todo => "sent back",
                    _ => return,
                };
                // With a reason it is worth keeping in the room; without one, only as news.
                if !b.reason.is_empty() {
                    let text = format!("{verb} {} {}: {}", b.task_id, t.title, b.reason);
                    self.row(at, Kind::Event, actor, text);
                    self.rows.last_mut().unwrap().files = b.files;
                } else if s == TaskState::Done {
                    let text = format!("{verb} {} {}", b.task_id, t.title);
                    self.news(at, actor, text);
                }
            }
            Body::TaskBehind(b) => {
                let est = b.estimate.map_or(0, |e| e.minutes);
                let over = b.actual.map_or(0, |e| e.minutes) - est;
                let mut who = actor;
                if let Some(t) = self.tasks.get_mut(&b.task_id) {
                    t.behind_min = over;
                    who = t.owner.clone();
                }
                self.row(at, Kind::Behind, who, format!("{} is {over} min over its {est} min estimate.", b.task_id));
            }
            Body::RepoMoved(b) => {
                self.repo = b.url;
                if !b.base_branch.is_empty() {
                    self.branch = b.base_branch;
                }
            }
            Body::MessagePosted(b) => {
                let kind = match b.kind() {
                    pb::MessageKind::Ask => Kind::Ask,
                    pb::MessageKind::Queue => Kind::Queue,
                    pb::MessageKind::Steer => Kind::Steer,
                    pb::MessageKind::Digest => Kind::Digest,
                    _ => Kind::Chat,
                };
                let mut text = b.text;
                if !b.attachments.is_empty() {
                    let names: Vec<_> = b.attachments.iter().map(|f| f.name.as_str()).collect();
                    text = format!("{text} [attached: {}]", names.join(", ")).trim_start().to_string();
                }
                let to = self.rows.iter().rfind(|r| !b.reply_to.is_empty() && r.id == b.reply_to).map(|r| (r.actor.clone(), r.text.clone()));
                self.row(at, kind, actor, text);
                self.rows.last_mut().unwrap().answers = to;
            }
            Body::StatusPosted(s) => {
                let eta = s.eta.as_ref().map_or(0, millis);
                self.eta.insert(actor.clone(), eta);
                let parts = [("Done", &s.done), ("Now", &s.doing), ("Next", &s.next)]
                    .iter()
                    .filter(|(_, v)| !v.is_empty())
                    .map(|(k, v)| format!("{k}: {v}"))
                    .collect::<Vec<_>>()
                    .join(" · ");
                let track = if s.on_track { "On track".into() } else { format!("Behind: {}", s.behind_why) };
                let by = if eta > 0 { format!(", ETA {}", hhmm(eta)) } else { String::new() };
                self.row(at, Kind::Status, actor, format!("{parts}. {track}{by}."));
            }
            Body::HeartbeatPosted(b) => {
                // orchyd writes heartbeats for the agent on the task; show them as
                // that agent's, and fold an unchanged one into the row before it.
                let who = self.tasks.get(&ev.task_id).map_or(actor, |t| t.owner.clone());
                match self.rows.last_mut() {
                    Some(l) if l.kind == Kind::Heartbeat && l.actor == who && l.text == b.text => {
                        if l.repeats == 1 {
                            l.since = l.at;
                        }
                        l.repeats += 1;
                        l.at = at;
                    }
                    _ => self.row(at, Kind::Heartbeat, who, b.text),
                }
            }
            Body::ConsultOpened(b) => {
                self.consults.push(Consult { id: b.consult_id.clone(), from: actor.clone(), to: b.peer_id.clone(), open: true });
                self.row(at, Kind::Consult, actor, b.question);
                let r = self.rows.last_mut().expect("just pushed");
                (r.to, r.thread) = (b.peer_id, b.consult_id);
            }
            Body::ConsultReplied(b) => match self.rows.iter_mut().find(|r| r.kind == Kind::Consult && r.thread == b.consult_id) {
                Some(r) => r.replies.push((actor, b.diagnosis)),
                None => self.row(at, Kind::Consult, actor, b.diagnosis),
            },
            Body::ConsultClosed(b) => {
                if let Some(c) = self.consults.iter_mut().find(|c| c.id == b.consult_id) {
                    c.open = false;
                }
            }
            Body::FixRecorded(b) => self.row(at, Kind::Fixed, actor, format!("{}\n- Fixed: {}", b.cause, b.fix)),
            Body::DecisionMade(b) => self.row(at, Kind::Decided, actor, format!("{} ({}).", b.what, b.why)),
            Body::ApprovalRequested(b) => {
                self.row(at, Kind::NeedsYou, actor.clone(), b.summary.clone());
                self.approvals.push(Approval {
                    id: b.approval_id,
                    summary: b.summary,
                    evidence: b.evidence,
                    options: b.options,
                    recommended: b.recommended_option,
                    at,
                    actor,
                    answered: false,
                    pr: b.pull_request,
                });
            }
            Body::PullRequestsApproved(b) => {
                let title = self.goals.get(&b.goal_id).map_or(b.goal_id.clone(), |g| g.title.clone());
                self.row(
                    at,
                    Kind::Event,
                    actor,
                    if b.off {
                        format!("will be asked before the pull request for “{title}” opens.")
                    } else {
                        format!("approved the pull request for “{title}” in advance, if review and its checks pass.")
                    },
                );
            }
            Body::ApprovalAnswered(b) => {
                let verb = match b.answer() {
                    _ if b.in_advance => "needs no card, as you approved it in advance",
                    _ if actor == "orchyd" => "closed a card that isn't needed any more",
                    pb::ApprovalAnswer::Approve => "approved",
                    pb::ApprovalAnswer::Hold => "held",
                    pb::ApprovalAnswer::AskWhy => "asked why about",
                    pb::ApprovalAnswer::ChooseOption => "chose",
                    pb::ApprovalAnswer::Unspecified => "answered",
                };
                let mut what = b.approval_id.clone();
                if let Some(a) = self.approvals.iter_mut().find(|a| a.id == b.approval_id) {
                    // Asking why gets a reply; the decision still waits on you.
                    a.answered |= b.answer() != pb::ApprovalAnswer::AskWhy;
                    let pick = match b.answer() {
                        _ if b.in_advance => None,
                        pb::ApprovalAnswer::Approve => a.options.get(a.recommended as usize),
                        pb::ApprovalAnswer::ChooseOption => a.options.get(b.chosen_option as usize),
                        _ => None,
                    };
                    what = pick.map_or(a.summary.clone(), |o| format!("“{o}” for: {}", a.summary));
                }
                let gap = if what.starts_with('“') { " " } else { ": " };
                self.row(at, Kind::Event, actor, format!("{verb}{gap}{what}"));
            }
            Body::PullRequestCommented(b) => {
                self.row(
                    at,
                    Kind::Event,
                    actor,
                    format!("passed on what {} wrote on the pull request for {}: {}", b.author, ev.task_id, plain(&b.text)),
                );
            }
            Body::PullRequestChanged(b) => self.row(at, Kind::Event, actor, format!("{} {}", b.text, b.url)),
            Body::CapNear(b) => self.row(at, Kind::Event, actor, b.text),
            Body::DailyCapLifted(b) if b.scope == "room" => self.lifted = (at, usd(&b.limit)),
            Body::GateExecuted(b) => self.row(at, Kind::Event, actor, format!("{} {}", b.result, b.url).trim_end().to_string()),
            Body::RunStarted(b) => self.runs.push(Run {
                goal: match self.tasks.get(&ev.task_id) {
                    Some(t) => t.goal.clone(),
                    None if b.goal_id.is_empty() => self.goal_now(),
                    None => b.goal_id.clone(),
                },
                id: ev.run_id,
                kind: b.kind(),
                effort: effort(b.effort()),
                member: if b.member_id.is_empty() { actor } else { b.member_id },
                task: ev.task_id,
                model: b.model,
                start: at,
                end: 0,
                result: RunResult::Unspecified,
                steps: vec![],
                tokens: 0,
                cost: 0.0,
                context: (0, b.context_limit),
                latency: 0,
                out: vec![],
                last_out: 0,
                fetched: false,
                summary: String::new(),
                partial: false,
            }),
            Body::RunStep(b) => {
                if let Some(r) = self.run_mut(&ev.run_id) {
                    let at = b.started.as_ref().map_or(at, millis);
                    if b.context_tokens > 0 {
                        r.context.0 = b.context_tokens;
                    }
                    r.steps.push(Step { tool: b.tool, summary: b.summary, at, ms: b.duration_ms, failed: b.failed });
                }
            }
            Body::RunSteered(b) => self.row(at, Kind::Steer, actor, b.text),
            Body::RunInterrupted(b) => {
                let mut what = ev.run_id.clone();
                if let Some(r) = self.run_mut(&ev.run_id) {
                    (r.end, r.result) = (at, RunResult::Interrupted);
                    if !r.task.is_empty() {
                        what = r.task.clone();
                    }
                }
                let why = if b.reason.is_empty() { String::new() } else { format!(": {}", b.reason) };
                self.row(at, Kind::Event, actor, format!("stopped {what}{why}."));
            }
            Body::RunFinished(b) => {
                let result = b.result();
                let goal = self.goal_now();
                if let Some(r) = self.run_mut(&ev.run_id) {
                    if r.goal.is_empty() {
                        r.goal = goal; // the run that started it
                    }
                    (r.end, r.result, r.cost, r.latency) = (at, result, usd(&b.cost), b.latency_ms);
                    r.tokens = b.tokens.map_or(0, |t| t.input + t.output);
                    r.summary = b.summary;
                    r.context.0 = b.context_tokens.max(r.context.0);
                }
            }
            _ => {}
        }
    }

    /// The followed run, if it is over and what it printed isn't here; once each.
    pub fn unfetched(&mut self) -> Option<String> {
        let id = self.followed().filter(|r| r.end != 0 && r.out.is_empty() && !r.fetched)?.id.clone();
        self.run_mut(&id)?.fetched = true;
        Some(id)
    }

    pub fn output(&mut self, c: pb::OutputChunk) {
        let stream = c.stream();
        let Some(r) = self.run_mut(&c.run_id) else { return };
        if c.seq <= r.last_out {
            return; // the tail sent on subscribe can overlap live output
        }
        r.last_out = c.seq;
        let text = String::from_utf8_lossy(&c.data);
        let mut lines = text.trim_end_matches('\n').split('\n').map(|l| (stream, plain(l)));
        // An agent's words come a few at a time, and go on where the last ones stopped.
        if let Some(last) = r.out.last_mut().filter(|l| r.partial && l.0 == stream) {
            last.1 += &lines.next().unwrap_or_default().1;
        }
        r.out.extend(lines);
        r.partial = !text.ends_with('\n');
        let extra = r.out.len().saturating_sub(400);
        r.out.drain(..extra);
    }

    fn row(&mut self, at: i64, kind: Kind, actor: String, text: String) {
        self.rows.push(Row {
            at,
            kind,
            actor,
            text,
            id: self.event.clone(),
            answers: None,
            to: String::new(),
            thread: String::new(),
            replies: vec![],
            repeats: 1,
            since: 0,
            files: vec![],
        });
    }

    /// What the person has sent here, the newest first and each once, as they
    /// would type it again.
    pub fn sent(&self) -> Vec<String> {
        let mut out: Vec<String> = vec![];
        for r in self.rows.iter().rev().filter(|r| r.actor == "you") {
            let text = match r.kind {
                Kind::Chat | Kind::Ask => r.text.clone(),
                Kind::Queue => format!("/queue {}", r.text),
                Kind::Steer => format!("/steer {}", r.text),
                _ => continue,
            };
            if !out.contains(&text) {
                out.push(text);
            }
        }
        out
    }

    /// A row worth showing only when it happens live, not for the room's past.
    fn news(&mut self, at: i64, actor: String, text: String) {
        if self.loaded {
            self.row(at, Kind::Event, actor, text);
        }
    }

    fn run_mut(&mut self, id: &str) -> Option<&mut Run> {
        self.runs.iter_mut().rev().find(|r| r.id == id)
    }

    // ---- Figures the panes share ----

    pub fn name_of(&self, id: &str) -> String {
        self.members.get(id).map_or_else(|| id.to_string(), |m| m.name.to_lowercase())
    }

    pub fn hue_of(&self, id: &str) -> u32 {
        self.members.get(id).map_or(crate::theme::DIM, |m| crate::theme::hue(m.role))
    }

    pub fn agents(&self) -> impl Iterator<Item = (&String, &Member)> {
        self.order.iter().filter_map(|id| self.members.get(id).map(|m| (id, m))).filter(|(_, m)| !m.left && m.role != Role::Person)
    }

    pub fn working(&self) -> usize {
        self.agents().filter(|(_, m)| matches!(m.state, MemberState::Working | MemberState::Thinking)).count()
    }

    pub fn waiting(&self) -> impl Iterator<Item = &Approval> {
        self.approvals.iter().filter(|a| !a.answered)
    }

    /// The run on the live pane: the one picked, else the newest coding run
    /// still going, else the newest run still going, else the newest run.
    pub fn followed(&self) -> Option<&Run> {
        let live = || self.runs.iter().rev().filter(|r| r.end == 0);
        self.runs
            .iter()
            .find(|r| !self.picked.is_empty() && r.id == self.picked)
            .or_else(|| live().find(|r| r.kind == RunKind::Coding))
            .or_else(|| live().next())
            .or(self.runs.last())
    }

    pub fn run_of(&self, member: &str) -> Option<&Run> {
        self.runs.iter().rev().find(|r| r.end == 0 && r.member == member)
    }

    /// The goal, until it is over.
    pub fn open_goal(&self) -> Option<&Goal> {
        self.goal.as_ref().filter(|g| !g.over)
    }

    pub fn goal_tasks(&self) -> Vec<(&String, &Task)> {
        let goal = self.goal.as_ref().map_or("", |g| &g.id);
        self.task_order
            .iter()
            .filter_map(|id| self.tasks.get(id).map(|t| (id, t)))
            .filter(|(_, t)| t.goal == goal && t.state != TaskState::Dropped)
            .collect()
    }

    pub fn behind(&self) -> i32 {
        self.tasks.values().filter(|t| t.state != TaskState::Done && t.state != TaskState::Dropped).map(|t| t.behind_min).max().unwrap_or(0)
    }

    /// When the goal should be ready, or 0 once its tasks are done.
    pub fn goal_eta(&self) -> i64 {
        if self.goal_tasks().iter().all(|(_, t)| t.state == TaskState::Done) {
            return 0;
        }
        self.eta.values().copied().max().unwrap_or(0)
    }

    /// The daily cap as it is on the day that began at `midnight`, raised or not.
    pub fn cap_today(&self, midnight: i64) -> f64 {
        if self.lifted.0 >= midnight { self.cap.max(self.lifted.1) } else { self.cap }
    }

    pub fn spent_since(&self, since: i64) -> f64 {
        self.runs.iter().filter(|r| r.end >= since && r.end > 0).map(|r| r.cost).sum()
    }

    fn goal_now(&self) -> String {
        self.goal.as_ref().filter(|g| g.active).map_or(String::new(), |g| g.id.clone())
    }

    /// The work on the goal's tasks, and the planning and reviews done for it.
    pub fn goal_spent(&self) -> f64 {
        let Some(g) = &self.goal else { return 0.0 };
        self.runs.iter().filter(|r| r.goal == g.id).map(|r| r.cost).sum()
    }

    /// Tokens a minute over the last 15 minutes of finished runs.
    pub fn tokens_per_min(&self, now: i64) -> f64 {
        self.runs.iter().filter(|r| r.end > now - 900_000).map(|r| r.tokens).sum::<i64>() as f64 / 15.0
    }

    /// How far a member is through their task's estimate (0–1), and if they're over it.
    pub fn progress(&self, id: &str, now: i64) -> (f64, bool) {
        if self.members.get(id).is_some_and(|m| m.state == MemberState::WaitingOnYou) {
            return (1.0, false);
        }
        let Some(run) = self.run_of(id) else { return (0.0, false) };
        let Some(t) = self.tasks.get(&run.task).filter(|t| t.est_min > 0) else { return (0.0, false) };
        let p = (now - run.start) as f64 / 60_000.0 / t.est_min as f64;
        if t.behind_min > 0 || p > 1.0 { (1.0, true) } else { (p, false) }
    }
}

/// Terminal output without its escape sequences, so it can't draw on our screen.
fn plain(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let mut it = s.chars().peekable();
    while let Some(ch) = it.next() {
        match ch {
            '\x1b' => match it.next() {
                Some('[') => while it.next().is_some_and(|c| !('@'..='~').contains(&c)) {},
                Some(']') => while it.next().is_some_and(|c| c != '\x07' && c != '\x1b') {},
                _ => {}
            },
            '\t' => out.push_str("    "),
            c if c.is_control() => {}
            c => out.push(c),
        }
    }
    out
}

#[cfg(test)]
pub mod tests {
    use super::*;

    pub fn ev(seq: i64, actor: &str, body: Body) -> pb::Event {
        pb::Event { seq, actor_id: actor.into(), room_id: "r".into(), body: Some(body), ..Default::default() }
    }

    fn ask(id: &str) -> Body {
        Body::ApprovalRequested(pb::ApprovalRequested { approval_id: id.into(), summary: "Open the PR?".into(), ..Default::default() })
    }

    fn answer(id: &str, a: pb::ApprovalAnswer) -> Body {
        Body::ApprovalAnswered(pb::ApprovalAnswered { approval_id: id.into(), answer: a as i32, ..Default::default() })
    }

    #[test]
    fn models_have_their_makers_names() {
        for (id, name) in [
            ("claude-opus-5-6", "Opus 5.6"),
            ("claude-opus-5", "Opus 5"),
            ("claude-haiku-4-5-20251001", "Haiku 4.5"),
            ("gpt-6.3-astra", "GPT-6.3 Astra"),
            ("", ""),
        ] {
            assert_eq!(model_name(id), name);
        }
    }

    #[test]
    fn asking_why_keeps_the_decision_waiting() {
        let mut r = Room::new("r", "r", 0);
        r.apply(ev(1, "morgan", ask("a1")));
        r.apply(ev(2, "you", answer("a1", pb::ApprovalAnswer::AskWhy)));
        assert_eq!(r.waiting().count(), 1);
        r.apply(ev(3, "you", answer("a1", pb::ApprovalAnswer::Approve)));
        assert_eq!(r.waiting().count(), 0);
    }

    #[test]
    fn urgent_work_goes_first_and_the_goal_comes_back() {
        let mut r = Room::new("r", "r", 0);
        let goal = |id: &str, item: &str| {
            Body::GoalStarted(pb::GoalStarted { goal_id: id.into(), title: id.into(), queue_item_id: item.into(), ..Default::default() })
        };
        let moved =
            |id: &str, s: pb::GoalState| Body::GoalStateChanged(pb::GoalStateChanged { goal_id: id.into(), state: s as i32, ..Default::default() });
        r.apply(ev(1, "morgan", goal("slow", "")));
        for (seq, id) in [(2, "a"), (3, "b")] {
            r.apply(ev(seq, "you", Body::QueueItemAdded(pb::QueueItemAdded { item_id: id.into(), text: id.into(), ..Default::default() })));
        }
        r.apply(ev(4, "you", Body::QueueItemMarkedUrgent(pb::QueueItemMarkedUrgent { item_id: "b".into() })));
        assert_eq!((r.queue[0].text.as_str(), r.queue[0].urgent), ("b", true));
        r.apply(ev(5, "morgan", goal("fire", "b")));
        r.apply(ev(6, "morgan", moved("slow", pb::GoalState::Paused)));
        r.apply(ev(7, "orchyd", moved("slow", pb::GoalState::Active)));
        assert_eq!((r.goal.as_ref().unwrap().title.as_str(), r.queue.len()), ("slow", 1));
    }

    #[test]
    fn a_goal_costs_what_the_whole_crew_spent_on_it() {
        let mut r = Room::new("r", "r", 0);
        let mut seq = 0;
        let mut run = |r: &mut Room, id: &str, task: &str, during: Option<Body>, usd: i64| {
            let cost = Some(pb::Money { micros: usd * 1_000_000 });
            let begun = Body::RunStarted(pb::RunStarted::default());
            let ended = Body::RunFinished(pb::RunFinished { cost, ..Default::default() });
            for body in [Some(begun), during, Some(ended)].into_iter().flatten() {
                seq += 1;
                r.apply(pb::Event { run_id: id.into(), task_id: task.into(), ..ev(seq, "morgan", body) });
            }
        };
        let done = pb::GoalStateChanged { goal_id: "g".into(), state: pb::GoalState::Finished as i32, ..Default::default() };
        run(&mut r, "before", "", None, 10);
        run(&mut r, "plan", "", Some(Body::GoalStarted(pb::GoalStarted { goal_id: "g".into(), ..Default::default() })), 1);
        run(&mut r, "review", "", None, 2);
        run(&mut r, "close", "", Some(Body::GoalStateChanged(done)), 4);
        run(&mut r, "after", "", None, 10);
        assert_eq!(r.goal_spent(), 7.0);
    }

    #[test]
    fn replayed_events_count_once() {
        let mut r = Room::new("r", "r", 0);
        r.apply(ev(1, "morgan", ask("a1")));
        r.apply(ev(1, "morgan", ask("a1")));
        assert_eq!((r.approvals.len(), r.rows.len()), (1, 1));
    }

    #[test]
    fn unchanged_heartbeats_fold_into_one_row() {
        let mut r = Room::new("r", "r", 0);
        for seq in 1..=3 {
            r.apply(ev(seq, "orchyd", Body::HeartbeatPosted(pb::HeartbeatPosted { text: "no change".into(), ..Default::default() })));
        }
        assert_eq!((r.rows.len(), r.rows[0].repeats), (1, 3));
    }

    #[test]
    fn output_of_a_run_that_is_over_is_asked_for_once() {
        let mut r = Room::new("r", "r", 0);
        r.apply(pb::Event { run_id: "x".into(), ..ev(1, "kai", Body::RunStarted(pb::RunStarted::default())) });
        assert_eq!(r.unfetched(), None); // orchyd sends it as it comes
        r.apply(pb::Event { run_id: "x".into(), ..ev(2, "kai", Body::RunFinished(pb::RunFinished::default())) });
        assert_eq!((r.unfetched(), r.unfetched()), (Some("x".into()), None));
    }

    #[test]
    fn words_written_a_few_at_a_time_join_up() {
        let mut r = Room::new("r", "r", 0);
        r.apply(pb::Event { run_id: "x".into(), ..ev(1, "kai", Body::RunStarted(pb::RunStarted::default())) });
        for (seq, text) in [(1, "One li"), (2, "ne.\nAnd ano"), (3, "ther\n"), (4, "third\n")] {
            r.output(pb::OutputChunk { run_id: "x".into(), seq, data: text.as_bytes().to_vec(), ..Default::default() });
        }
        assert_eq!(r.runs[0].out.iter().map(|l| l.1.as_str()).collect::<Vec<_>>(), ["One line.", "And another", "third"]);
    }

    #[test]
    fn output_loses_escape_sequences() {
        assert_eq!(plain("\x1b[31mred\x1b[0m\tx\x1b]0;title\x07y\x1b[2Jz\r"), "red    xyz");
    }
}
