//! Drawing: shared pieces, the bars around every screen, and popups.
mod fleet;
mod room;

use ratatui::Frame;
use ratatui::layout::{Constraint, Layout, Margin, Rect};
use ratatui::style::{Modifier, Style, Stylize};
use ratatui::text::{Line, Span};
use ratatui::widgets::{Block, BorderType, Clear, Paragraph};
use unicode_width::{UnicodeWidthChar, UnicodeWidthStr};

use crate::app::App;
use crate::pb::TaskState;
use crate::state::{Room, hhmm};
use crate::theme::*;

type Spans = Vec<Span<'static>>;

pub fn draw(f: &mut Frame, app: &mut App) {
    f.render_widget(Block::new().style(Style::new().fg(c(FG)).bg(c(BG))), f.area());
    let [top, tabs, body, foot] =
        Layout::vertical([Constraint::Length(1), Constraint::Length(1), Constraint::Min(0), Constraint::Length(1)]).areas(f.area());
    top_bar(f, app, top);
    if app.rooms.is_empty() {
        let text = if app.ever_online {
            vec![Line::from(s("No rooms yet.", HI)), Line::from(s("orchyd --demo plays three scripted ones.", DIM))]
        } else {
            vec![
                Line::from(vec![s(format!("{} ", spin(app)), LIME), s(format!("Waiting for orchyd at {}", app.addr), HI)]),
                Line::from(s("It connects by itself once orchyd runs. q quits.", DIM)),
            ]
        };
        let [mid] = Layout::vertical([Constraint::Length(2)]).flex(ratatui::layout::Flex::Center).areas(body);
        f.render_widget(Paragraph::new(text).centered(), mid);
        return;
    }
    tab_line(f, app, tabs);
    match app.cur {
        Some(_) => room::draw(f, app, body),
        None => fleet::draw(f, app, body),
    }
    footer(f, app, foot);
    if app.jump.is_some() {
        jump(f, app);
    }
    if app.help {
        help(f);
    }
    if app.reading.is_some() {
        pull_request(f, app);
    }
    if app.inspecting.is_some() {
        inspector(f, app);
    }
    if app.crew.is_some() {
        crew(f, app);
    }
    if app.fork.is_some() {
        fork(f, app);
    }
    if app.find.is_some() {
        find(f, app);
    }
}

// ---- Shared pieces ----

fn s(text: impl Into<String>, rgb: u32) -> Span<'static> {
    Span::styled(text.into(), Style::new().fg(c(rgb)))
}

fn b(text: impl Into<String>, rgb: u32) -> Span<'static> {
    s(text, rgb).add_modifier(Modifier::BOLD)
}

/// Dark text on a bright block. Without colour it's reversed, so it still shows.
fn badge(text: impl Into<String>, rgb: u32) -> Span<'static> {
    let text = format!(" {} ", text.into());
    if std::env::var_os("NO_COLOR").is_some_and(|v| !v.is_empty()) {
        return Span::styled(text, Style::new().add_modifier(Modifier::REVERSED));
    }
    Span::styled(text, Style::new().fg(c(BG)).bg(c(rgb)).add_modifier(Modifier::BOLD))
}

/// A rounded pane with its title set into the border; returns the space inside.
fn pane(f: &mut Frame, area: Rect, title: Spans, focused: bool) -> Rect {
    let mut t = vec![Span::raw(" ")];
    t.extend(title);
    t.push(Span::raw(" "));
    let block =
        Block::bordered().border_type(BorderType::Rounded).border_style(Style::new().fg(c(if focused { LIME } else { LINE }))).title(Line::from(t));
    let inner = block.inner(area);
    f.render_widget(block, area);
    inner.inner(Margin::new(1, 0))
}

fn lines(f: &mut Frame, area: Rect, l: Vec<Line<'static>>) {
    f.render_widget(Paragraph::new(l), area);
}

fn gauge(p: f64, n: usize, rgb: u32, full: &str, empty: &str) -> Spans {
    let on = ((p.clamp(0.0, 1.0) * n as f64).round() as usize).min(n);
    vec![s(full.repeat(on), rgb), s(empty.repeat(n - on), LINE)]
}

fn spin(app: &App) -> char {
    if !app.motion {
        return '●';
    }
    ['⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'][app.tick % 10]
}

/// Cut or padded to exactly w columns.
fn fit(text: &str, w: usize) -> String {
    let width = text.width();
    if width <= w {
        return format!("{text}{}", " ".repeat(w - width));
    }
    let (mut out, mut used) = (String::new(), 0);
    for ch in text.chars() {
        let cw = ch.width().unwrap_or(0);
        if used + cw + 1 > w {
            break;
        }
        out.push(ch);
        used += cw;
    }
    if w > 0 {
        out.push('…');
        used += 1;
    }
    out + &" ".repeat(w.saturating_sub(used))
}

/// Words wrapped to `rest` columns, with `first` on the first line.
fn wrap(text: &str, first: usize, rest: usize) -> Vec<String> {
    let rest = rest.max(1);
    let (mut out, mut line, mut used) = (vec![], String::new(), 0);
    for word in text.split_whitespace() {
        let mut word = word;
        loop {
            let room = if out.is_empty() { first } else { rest };
            let gap = usize::from(!line.is_empty());
            let w = word.width();
            if used + gap + w <= room {
                if gap == 1 {
                    line.push(' ');
                }
                line.push_str(word);
                used += gap + w;
                break;
            }
            if w > rest && line.is_empty() && room > 0 {
                // A word longer than a line, such as a path or URL: cut it.
                let mut cut = 0;
                for (i, ch) in word.char_indices() {
                    used += ch.width().unwrap_or(0);
                    if used > room && i > 0 {
                        break;
                    }
                    cut = i + ch.len_utf8();
                }
                line.push_str(&word[..cut]);
                word = &word[cut..];
            }
            out.push(std::mem::take(&mut line));
            used = 0;
            if word.is_empty() {
                break;
            }
        }
    }
    if !line.is_empty() || out.is_empty() {
        out.push(line);
    }
    out
}

fn dur(ms: i64) -> String {
    let t = ms.max(0) / 1000;
    match t {
        0..60 => format!("{t}s"),
        60..3600 => format!("{}m{:02}s", t / 60, t % 60),
        _ => format!("{}h{:02}m", t / 3600, t / 60 % 60),
    }
}

// `+ 0.0` in these: an empty sum of floats is -0.0.
fn money(v: f64) -> String {
    format!("${:.2}", v + 0.0)
}

/// A budget or cap: whole dollars without the cents.
fn round_money(v: f64) -> String {
    if v.fract() == 0.0 { format!("${:.0}", v + 0.0) } else { money(v) }
}

fn count(n: f64) -> String {
    if n >= 1e6 {
        format!("{:.2}M", n / 1e6)
    } else if n >= 1e3 {
        format!("{:.1}k", n / 1e3)
    } else {
        format!("{:.0}", n + 0.0)
    }
}

fn short_model(m: &str) -> &str {
    m.strip_prefix("claude-").unwrap_or(m)
}

fn task_colour(t: TaskState) -> u32 {
    match t {
        TaskState::Done => GREEN,
        TaskState::Review => VIOLET,
        TaskState::Doing => AMBER,
        TaskState::Blocked => RED,
        _ => LINE,
    }
}

/// The goal's tasks as a bar in their states' colours, finished ones first.
fn goal_bar(r: &Room, n: usize, full: &str, empty: &str) -> Spans {
    let mut states: Vec<TaskState> = r.goal_tasks().iter().map(|(_, t)| t.state).collect();
    states.sort_by_key(|t| match t {
        TaskState::Done => 0,
        TaskState::Review => 1,
        TaskState::Doing => 2,
        TaskState::Blocked => 3,
        _ => 4,
    });
    if states.is_empty() {
        return vec![s(empty.repeat(n), LINE)];
    }
    (0..n)
        .map(|i| {
            let rgb = task_colour(states[i * states.len() / n]);
            s(if rgb == LINE { empty } else { full }, rgb)
        })
        .collect()
}

fn done_share(r: &Room) -> i32 {
    let t = r.goal_tasks();
    if t.is_empty() {
        return 0;
    }
    (100 * t.iter().filter(|(_, t)| t.state == TaskState::Done).count() / t.len()) as i32
}

/// Left and right halves of a one-row bar; the left gives way when narrow.
fn bar_row(f: &mut Frame, area: Rect, left: Spans, right: Spans, bg: u32) {
    f.render_widget(Block::new().style(Style::new().bg(c(bg))), area);
    let right = Line::from(right);
    let [l, r] = Layout::horizontal([Constraint::Min(0), Constraint::Length(right.width() as u16 + 1)]).areas(area);
    f.render_widget(Paragraph::new(Line::from(left)), l);
    f.render_widget(Paragraph::new(right), r);
}

// ---- Around every screen ----

fn top_bar(f: &mut Frame, app: &App, area: Rect) {
    let mut left = vec![Span::raw(" "), s("◉", LIME), b(" orchy   ", HI)];
    let clock = chrono::Local::now().format("%H:%M:%S").to_string();
    let live = |paused: bool| match (app.online, paused) {
        (false, _) => s("○ OFFLINE", RED),
        (_, true) => s("‖ PAUSED", AMBER),
        _ => s("● LIVE", LIME),
    };
    let (now, midnight) = (app.now(), app.midnight());
    let wide = area.width >= 130;
    let mut right = vec![];
    let mut extra: Vec<Spans> = vec![]; // shown in order, as far as they fit whole
    if let Some(r) = app.room() {
        left.extend([s("fleet › ", DIM), s("■ ", r.colour), b(r.name.clone(), HI)]);
        if wide && !r.branch.is_empty() {
            left.push(s(format!("/{}", r.branch), DIM));
        }
        left.extend([Span::raw("   "), live(r.paused)]);
        extra.push(vec![s(format!(" {clock}"), DIM)]);
        if let Some(g) = &r.goal {
            extra.push(vec![s(format!("   {}  ", g.title), HI)]);
            extra.push(goal_bar(r, 16, "█", "█"));
            let eta = r.goal_eta();
            let eta = if eta > 0 { format!(" · {} {}", if eta > now { "ready" } else { "was due" }, hhmm(eta)) } else { String::new() };
            extra.push(vec![s(format!("  {}%{eta}", done_share(r)), DIM)]);
        }
        let spent = r.spent_since(midnight);
        if wide {
            right.extend([s("tok/min ", DIM), s(count(r.tokens_per_min(now)), FG), s("   cap ", DIM)]);
            let share = if r.cap_today(midnight) > 0.0 { spent / r.cap_today(midnight) } else { 0.0 };
            right.extend(gauge(share, 14, if share > 0.85 { AMBER } else { LIME }, "█", "█"));
        }
        right.push(s(format!(" {}/{} ", money(spent), round_money(r.cap_today(midnight))), FG));
        let here = r.waiting().count();
        let all = app.decisions().len() - here;
        match (here, all) {
            (0, 0) => {}
            (0, n) => right.extend([Span::raw(" "), s(format!("▲ {n} ELSEWHERE"), LIME)]),
            (h, 0) => right.extend([Span::raw(" "), badge(format!("▲ {h} NEEDS YOU"), LIME)]),
            (h, n) => right.extend([Span::raw(" "), badge(format!("▲ {h} HERE · {n} ELSEWHERE"), LIME)]),
        }
    } else {
        left.extend([s("▸ ", LIME), b("fleet", HI), s(format!(" · {} rooms   ", app.rooms.len()), DIM), live(false)]);
        extra.push(vec![s(format!(" {clock}"), DIM)]);
        let tpm: f64 = app.rooms.iter().map(|r| r.tokens_per_min(now)).sum();
        let (spent, cap) = totals(app);
        right.extend([s("tok/min ", DIM), s(count(tpm), FG), s("   today ", DIM)]);
        if wide && cap > 0.0 {
            let mut left = 14;
            for r in &app.rooms {
                let n = ((r.spent_since(midnight) / cap * 14.0).round() as usize).min(left);
                left -= n;
                right.push(s("█".repeat(n), r.colour));
            }
            right.push(s("█".repeat(left), LINE));
        }
        right.push(s(format!(" {}/{} ", money(spent), round_money(cap)), FG));
        let n = app.decisions().len();
        if n > 0 {
            right.extend([Span::raw(" "), badge(format!("▲ {n} NEEDS YOU"), LIME)]);
        }
    }
    let width = |x: &Spans| x.iter().map(Span::width).sum::<usize>();
    for part in extra {
        if width(&left) + width(&part) + width(&right) + 2 > area.width as usize {
            break;
        }
        left.extend(part);
    }
    bar_row(f, area, left, right, BAR);
}

fn totals(app: &App) -> (f64, f64) {
    let m = app.midnight();
    (app.rooms.iter().map(|r| r.spent_since(m)).sum(), app.rooms.iter().map(|r| r.cap_today(m)).sum())
}

fn tab_line(f: &mut Frame, app: &App, area: Rect) {
    let mut left: Spans = vec![Span::raw(" ")];
    let mut tab = |on: bool, parts: Spans| {
        let bg = if on { SEL } else { TABS };
        let mut parts = parts;
        if on {
            parts = parts.into_iter().map(|p| p.add_modifier(Modifier::BOLD)).collect();
        }
        left.push(Span::styled(" ", Style::new().bg(c(bg))));
        left.extend(parts.into_iter().map(|p| p.bg(c(bg))));
        left.push(Span::styled(" ", Style::new().bg(c(bg))));
        left.push(s("│", LINE));
    };
    tab(app.cur.is_none(), vec![s("g0 ", DIM), s("fleet", if app.cur.is_none() { HI } else { DIM })]);
    for (i, r) in app.rooms.iter().enumerate() {
        let on = app.cur == Some(i);
        let key = if i < 9 { format!("g{} ", i + 1) } else { String::new() };
        let mut t = vec![s(key, DIM), s("■ ", r.colour), s(r.name.clone(), if on { HI } else { 0x9BA1AB })];
        let n = r.waiting().count();
        if n > 0 {
            t.push(b(format!(" ●{n}"), LIME));
        }
        if r.paused {
            t.push(s(" paused", DIM));
        } else if r.behind() > 0 {
            t.push(s(" behind", AMBER));
        }
        tab(on, t);
    }
    let working: usize = app.rooms.iter().map(Room::working).sum();
    let mut right = vec![];
    if area.width >= 100 && app.cur.is_some() {
        let (spent, cap) = totals(app);
        right.push(s(format!("fleet {}/{} · {working} working", money(spent), round_money(cap)), DIM));
    }
    bar_row(f, area, left, right, TABS);
}

fn footer(f: &mut Frame, app: &App, area: Rect) {
    if let Some((text, ok, _)) = &app.toast {
        return bar_row(f, area, vec![s(if *ok { " ✓ " } else { " ✗ " }, if *ok { GREEN } else { RED }), s(text.clone(), HI)], vec![], BAR);
    }
    if app.stopping.is_some() {
        let left = vec![Span::raw(" "), badge("stop this run?", AMBER), s("  y", LIME), s(" stop it   any other key keeps it running", DIM)];
        return bar_row(f, area, left, vec![], BAR);
    }
    let keys: &[(&str, &str)] = if app.composing {
        &[("↵", "send"), ("tab", "complete @name"), ("esc", "leave")]
    } else if app.cur.is_some() {
        match app.focus {
            3 => &[("←→", "pick a run"), ("↵", "follow it"), ("1-5", "pane"), ("tab", "next run"), ("g", "rooms"), ("esc", "fleet"), ("?", "keys")],
            5 => &[
                ("↑↓", "scroll"),
                ("s", "write to them"),
                ("p", "ask a peer"),
                ("x", "stop"),
                ("tab", "next run"),
                ("1-5", "pane"),
                ("esc", "fleet"),
                ("?", "keys"),
            ],
            _ => &[
                ("↵", "write"),
                ("←→", "filter"),
                ("↑↓", "scroll"),
                ("1-5", "pane"),
                ("tab", "next run"),
                ("s", "write to them"),
                ("x", "stop"),
                ("P", "pause"),
                ("g", "rooms"),
                ("esc", "fleet"),
                ("?", "keys"),
            ],
        }
    } else {
        &[
            ("↑↓", "select"),
            ("↵", "open"),
            ("g", "jump"),
            ("a/h/w", "answer"),
            ("tab", "next decision"),
            ("o", "its room"),
            ("P", "pause room"),
            ("q", "quit"),
            ("?", "keys"),
        ]
    };
    // Whole keys only; on a narrow terminal the last one, help, outlives the rest.
    let item = |(k, what): &(&str, &str)| vec![s(k.to_string(), LIME), s(format!(" {what}   "), DIM)];
    let width = |x: &Spans| x.iter().map(Span::width).sum::<usize>();
    let Some((last, rest)) = keys.split_last() else { return };
    let last = item(last);
    let mut left = vec![Span::raw(" ")];
    for part in rest.iter().map(item) {
        if width(&left) + width(&part) + width(&last) > area.width as usize {
            break;
        }
        left.extend(part);
    }
    left.extend(last);
    bar_row(f, area, left, vec![], BAR);
}

// ---- Popups ----

fn popup(f: &mut Frame, w: u16, h: u16, title: Spans) -> Rect {
    let a = f.area();
    let (w, h) = (w.min(a.width), h.min(a.height));
    let area = Rect::new((a.width - w) / 2, (a.height - h) / 3, w, h);
    f.render_widget(Clear, area);
    f.render_widget(Block::new().style(Style::new().fg(c(FG)).bg(c(0x0D0F13))), area);
    pane(f, area, title, true)
}

fn jump(f: &mut Frame, app: &App) {
    let Some(j) = &app.jump else { return };
    let list = app.jump_list();
    let inner = popup(f, 66, app.rooms.len() as u16 + 6, vec![s("jump to a room", HI)]);
    let mut l = vec![Line::from(vec![s("› ", LIME), s(j.query.text.clone(), HI)]), Line::from(s("─".repeat(inner.width as usize), LINE))];
    for (n, to) in list.iter().enumerate() {
        let on = n == j.sel;
        let mark = b(if on { "› " } else { "  " }, LIME);
        let fg = if on { HI } else { FG };
        l.push(match to {
            None => Line::from(vec![mark, s("0  ", DIM), s("▸ ", LIME), s("fleet", fg)]),
            Some(i) => {
                let r = &app.rooms[*i];
                let (state, rgb) = state_of(r);
                let goal = r.goal.as_ref().map_or("", |g| &g.title);
                Line::from(vec![
                    mark,
                    s(if *i < 9 { format!("{}  ", i + 1) } else { "   ".into() }, DIM),
                    s("■ ", r.colour),
                    s(fit(&r.name, 17), fg),
                    s(fit(goal, 24), DIM),
                    s(format!(" {}", state.to_lowercase()), rgb),
                ])
            }
        });
    }
    if list.is_empty() {
        l.push(Line::from(s("  no room matches", DIM)));
    }
    l.push(Line::from(s("number or ↵ open · ↑↓ choose · esc close", DIM)));
    lines(f, inner, l);
    f.set_cursor_position((inner.x + 2 + j.query.text[..j.query.at].width() as u16, inner.y));
}

/// A room's one-word state and its colour.
fn state_of(r: &Room) -> (&'static str, u32) {
    if r.paused {
        ("PAUSED", DIM)
    } else if r.behind() > 0 {
        ("BEHIND", AMBER)
    } else if r.waiting().next().is_some() {
        ("NEEDS YOU", LIME)
    } else if r.goal.is_none() {
        ("IDLE", DIM)
    } else {
        ("ON TRACK", GREEN)
    }
}

/// The pull request on the card, exactly as it would be published.
fn pull_request(f: &mut Frame, app: &mut App) {
    let Some(pr) = app.card().and_then(|(_, a)| a.pr.clone()) else { return };
    let (w, h) = (f.area().width.saturating_sub(4).min(100), f.area().height.saturating_sub(2));
    let wide = w.saturating_sub(4) as usize;
    let mut l: Vec<Line> = wrap(&pr.title, wide, wide).into_iter().map(|t| Line::from(b(t, HI))).collect();
    l.push(Line::from(s(fit(&format!("{}: {} → {}", pr.repo, pr.head, pr.base), wide), BLUE)));
    l.push(Line::default());
    for text in pr.body.lines() {
        let rows = wrap(text, wide, wide);
        l.extend(rows.into_iter().map(|t| Line::from(if text.starts_with('#') { b(t, HI) } else { s(t, FG) })));
    }
    let height = (l.len() as u16 + 2).min(h);
    let shown = height.saturating_sub(2) as usize;
    let at = app.reading.unwrap_or(0).min(l.len().saturating_sub(shown));
    app.reading = Some(at); // don't count keys pressed past the end
    let more = if l.len() > shown { format!(" · {}–{} of {} · ↑↓", at + 1, at + shown, l.len()) } else { String::new() };
    let inner = popup(f, w, height, vec![s("the pull request", HI), s(format!("{more} · any key closes"), DIM)]);
    lines(f, inner, l.into_iter().skip(at).collect());
}

/// What the followed run, or the one marked in the recorder, cost and did.
fn inspector(f: &mut Frame, app: &mut App) {
    let Some(room) = app.room() else { return };
    let marked = app.scrub.as_ref().and_then(|id| room.runs.iter().find(|r| r.id == *id));
    let Some(r) = marked.or(room.followed()) else { return };
    let (w, h) = (f.area().width.saturating_sub(4).min(100), f.area().height.saturating_sub(2));
    let wide = w.saturating_sub(4) as usize;
    let task = room.tasks.get(&r.task).map_or(String::new(), |t| format!(" · {} {}", r.task, t.title));
    let ended = if r.end == 0 { "running".into() } else { format!("{:?}", r.result).to_lowercase() };
    let took = dur(if r.end == 0 { app.now() } else { r.end } - r.start);
    let mut l = vec![
        Line::from(vec![b(room.name_of(&r.member), room.hue_of(&r.member)), b(fit(&task, wide.saturating_sub(12)), HI)]),
        Line::from(s(format!("{} · {} · effort {} · {ended}", hhmm(r.start), short_model(&r.model), r.effort), DIM)),
        Line::from(vec![
            s("took ", DIM),
            s(took, HI),
            s("   cost ", DIM),
            s(money(r.cost), HI),
            s("   tokens ", DIM),
            s(count(r.tokens as f64), HI),
            s("   steps ", DIM),
            s(r.steps.len().to_string(), HI),
        ]),
        Line::default(),
    ];
    for text in r.summary.lines() {
        l.extend(wrap(text, wide, wide).into_iter().map(|t| Line::from(s(t, HI))));
    }
    if !r.summary.is_empty() {
        l.push(Line::default());
    }
    for x in &r.steps {
        let ms = if x.ms >= 1000 { dur(x.ms) } else { format!("{}ms", x.ms) };
        l.push(Line::from(vec![
            s(format!("{} ", hhmm(x.at)), DIM),
            s(format!("{} ", fit(&x.tool, 14)), if x.failed { RED } else { GREEN }),
            s(format!("{} ", fit(&x.summary, wide.saturating_sub(32))), FG),
            s(ms, DIM),
        ]));
    }
    if r.steps.is_empty() {
        l.push(Line::from(s("It answered without using a tool.", DIM)));
    }
    let height = (l.len() as u16 + 2).min(h);
    let shown = height.saturating_sub(2) as usize;
    let at = app.inspecting.unwrap_or(0).min(l.len().saturating_sub(shown));
    let more = if l.len() > shown { format!(" · {}–{} of {} · ↑↓", at + 1, at + shown, l.len()) } else { String::new() };
    app.inspecting = Some(at);
    let inner = popup(f, w, height, vec![s("the run", HI), s(format!("{more} · any key closes"), DIM)]);
    lines(f, inner, l.into_iter().skip(at).collect());
}

/// The models the followed run could go on with, or be asked again on.
fn fork(f: &mut Frame, app: &App) {
    let Some(at) = app.fork else { return };
    let mut l: Vec<Line> = app
        .models
        .iter()
        .enumerate()
        .map(|(n, m)| Line::from(vec![b(if n == at { "› " } else { "  " }, LIME), s(short_model(&m.id).to_string(), if n == at { HI } else { FG })]))
        .collect();
    l.push(Line::default());
    l.push(Line::from(s("A coding run carries on from where it is. A turn is asked again and only", DIM)));
    l.push(Line::from(s("says what it would do; i shows it. ↵ go · esc close", DIM)));
    let inner = popup(f, 78, l.len() as u16 + 2, vec![s("the run on another model", HI)]);
    lines(f, inner, l);
}

/// What was said in any room.
fn find(f: &mut Frame, app: &App) {
    let Some(j) = &app.find else { return };
    let hits = app.found();
    let h = f.area().height.saturating_sub(4).min(hits.len() as u16 + 5).max(6);
    let w = f.area().width.saturating_sub(4).min(110);
    let inner = popup(f, w, h, vec![s("find", HI), s(" · what was said and done, in every room", DIM)]);
    let mut l = vec![Line::from(vec![s("› ", LIME), s(j.query.text.clone(), HI)]), Line::from(s("─".repeat(inner.width as usize), LINE))];
    let shown = (h as usize).saturating_sub(4).max(1);
    let from = (j.sel + 1).saturating_sub(shown);
    for (n, (i, x)) in hits.iter().enumerate().skip(from).take(shown) {
        let r = &app.rooms[*i];
        let on = n == j.sel;
        l.push(Line::from(vec![
            b(if on { "› " } else { "  " }, LIME),
            s(format!("{} ", hhmm(x.at)), DIM),
            s(format!("{} ", fit(&r.name, 12)), r.colour),
            s(
                fit(&format!("{} {}", r.name_of(&x.actor), x.text.replace('\n', " ")), (inner.width as usize).saturating_sub(22)),
                if on { HI } else { FG },
            ),
        ]));
    }
    if hits.is_empty() && !j.query.text.trim().is_empty() {
        l.push(Line::from(s("  nothing matches", DIM)));
    }
    lines(f, inner, l);
}

/// The room's crew, changed as you press.
fn crew(f: &mut Frame, app: &App) {
    let (Some(room), Some(at)) = (app.room(), app.crew) else { return };
    let mut l = vec![];
    for (n, (_, m)) in room.agents().enumerate() {
        let on = n == at;
        l.push(Line::from(vec![
            b(if on { "› " } else { "  " }, LIME),
            b(fit(&m.name, 10), hue(m.role)),
            s(fit(&format!("{:?}", m.role).to_lowercase(), 11), DIM),
            s(fit(short_model(&m.model), 16), if on { HI } else { FG }),
            s(fit(crate::state::effort(m.config.effort()), 9), FG),
            s(if m.state == crate::pb::MemberState::Paused { "paused" } else { "" }, AMBER),
        ]));
    }
    l.push(Line::default());
    l.push(Line::from(if app.removing {
        s("Remove them? Their messages stay, and their work goes back to the Director. y yes · any key no", AMBER)
    } else {
        s("m model · e effort · z pause · + add the next role · D remove · esc close", DIM)
    }));
    let inner = popup(f, 96, l.len() as u16 + 2, vec![s("crew", HI), s(" · changes take effect at once", DIM)]);
    lines(f, inner, l);
}

fn help(f: &mut Frame) {
    const KEYS: [(&str, &str); 28] = [
        ("a  h  w", "approve, hold, or ask why about the decision shown"),
        ("]  [", "step through a decision's other options; a then takes the one shown"),
        ("v", "read the pull request a decision would open"),
        ("g", "jump to a room: g0 fleet, g1 to g9 rooms, or type a name"),
        ("esc", "back to the fleet"),
        ("1 to 5", "focus a pane"),
        ("↵", "write to the room; in the recorder, follow the marked run"),
        ("s", "write to whoever is on the followed run"),
        ("p", "ask a peer"),
        ("tab", "follow the next running run"),
        ("x", "stop the followed run (asks first)"),
        ("i", "what the followed or marked run cost and did"),
        ("f", "carry the followed run on with another model, or ask a turn again"),
        ("b", "be caught up on what happened since you last left the room"),
        ("/", "find anything said, in any room"),
        ("c", "the next theme"),
        ("C", "the crew: change models and effort, pause, add, remove"),
        ("J  K", "in the fleet: put the selected room lower or higher"),
        ("P", "pause or resume the room"),
        ("← →", "filter the room; in the recorder, pick a run"),
        ("↑ ↓ PgUp PgDn", "scroll the room, or the output when pane 5 is focused"),
        ("G", "back to the newest"),
        ("", ""),
        ("↑ ↓", "in the composer: what you sent before, and back to what you were writing"),
        ("/pause /resume", "in the composer: pause or resume the room"),
        ("/queue /steer", "in the composer: say yourself that it is new work, or a change to the active task"),
        ("", ""),
        ("q", "quit; the crew keeps working"),
    ];
    let inner = popup(f, 78, KEYS.len() as u16 + 2, vec![s("keys", HI)]);
    lines(f, inner, KEYS.iter().map(|(k, what)| Line::from(vec![s(fit(k, 16), LIME), s(*what, FG)])).collect());
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::app::tests::press;
    use crate::pb::{self, event::Body};
    use crate::state::tests::ev;
    use ratatui::{Terminal, backend::TestBackend};

    #[test]
    fn wrapping_fits_and_keeps_every_word() {
        let l = wrap("a status about https://example.com/a/very/long/path and 日本語 text", 6, 12);
        assert!(l[0].width() <= 6 && l[1..].iter().all(|x| x.width() <= 12), "{l:?}");
        assert_eq!(l.concat().replace(' ', ""), "astatusabouthttps://example.com/a/very/long/pathand日本語text");
    }

    #[test]
    fn an_old_task_move_shows_only_what_it_opens_with() {
        assert_eq!(room::opening("handed in T-1: It works."), "handed in T-1: It works.");
        let old = format!("handed in T-1: It works. Check: {}", "make test, é; ".repeat(40));
        assert_eq!(room::opening(&old), "handed in T-1: It works.");
        assert!(room::opening(&"é ".repeat(300)).ends_with('…'));
    }

    #[test]
    fn fit_is_exact() {
        for (t, w) in [("", 0), ("abc", 0), ("abc", 2), ("日本語", 4), ("ab", 5)] {
            assert_eq!(fit(t, w).width(), w, "{t:?} in {w}");
        }
    }

    fn busy() -> App {
        let (tx, _) = tokio::sync::mpsc::unbounded_channel();
        let mut a = App::new(tx, "test".into(), None, true);
        (a.online, a.ever_online) = (true, true);
        let mut r = Room::new("r", "supernova", 0xD4FF3F);
        let roles = [
            ("you", "You", pb::Role::Person),
            ("morgan", "Morgan", pb::Role::Director),
            ("kai", "Kai", pb::Role::Engineer),
            ("rowan", "Rowan", pb::Role::Reviewer),
            ("kai-1", "Kai·1", pb::Role::Subagent),
        ];
        let mut seq = 0;
        let mut add = |who: &str, run: &str, task: &str, body: Body| {
            seq += 1;
            r.apply(pb::Event { run_id: run.into(), task_id: task.into(), ..ev(seq, who, body) });
        };
        for (id, name, role) in roles {
            let config = pb::MemberConfig {
                name: name.into(),
                role: role as i32,
                model: "claude-opus-5-5".into(),
                parent_id: if id == "kai-1" { "kai".into() } else { "".into() },
                ..Default::default()
            };
            add("you", "", "", Body::MemberJoined(pb::MemberJoined { member_id: id.into(), config: Some(config) }));
        }
        add("morgan", "", "", Body::GoalStarted(pb::GoalStarted { goal_id: "g".into(), title: "orchy --install".into(), ..Default::default() }));
        let contract = pb::Contract { estimate: Some(pb::Estimate { minutes: 20, tokens: 0 }), ..Default::default() };
        add(
            "morgan",
            "",
            "T-1",
            Body::TaskCreated(pb::TaskCreated {
                task_id: "T-1".into(),
                goal_id: "g".into(),
                title: "uninstall".into(),
                owner_id: "kai".into(),
                contract: Some(contract),
                ..Default::default()
            }),
        );
        add(
            "kai",
            "run1",
            "T-1",
            Body::RunStarted(pb::RunStarted { member_id: "kai".into(), kind: pb::RunKind::Coding as i32, ..Default::default() }),
        );
        add(
            "kai",
            "run1",
            "T-1",
            Body::RunStep(pb::RunStep { index: 1, tool: "Bash".into(), summary: "pytest".into(), duration_ms: 900, ..Default::default() }),
        );
        add(
            "kai",
            "",
            "",
            Body::ConsultOpened(pb::ConsultOpened {
                consult_id: "c".into(),
                peer_id: "rowan".into(),
                question: "fails only under launchd?".into(),
                ..Default::default()
            }),
        );
        add(
            "morgan",
            "",
            "",
            Body::ApprovalRequested(pb::ApprovalRequested {
                approval_id: "a".into(),
                summary: "Open a PR from feat/orchy-install?".into(),
                evidence: vec!["tests 41/41".into()],
                pull_request: Some(pb::PullRequest {
                    head: "orchy/t-1".into(),
                    base: "main".into(),
                    body: format!("## Why\n\n{}- the last line", "- a reason\n".repeat(60)),
                    ..Default::default()
                }),
                ..Default::default()
            }),
        );
        r.output(pb::OutputChunk { run_id: "run1".into(), seq: 1, data: b"4 passed in 0.9s\n".to_vec(), ..Default::default() });
        a.rooms = vec![r, Room::new("s", "swarm-finder", 0xB79CFF)];
        a
    }

    fn shot(app: &mut App, w: u16, h: u16) -> String {
        let mut t = Terminal::new(TestBackend::new(w, h)).unwrap();
        t.draw(|f| draw(f, app)).unwrap();
        t.backend().to_string()
    }

    #[test]
    fn every_screen_draws_at_every_size() {
        let mut a = busy();
        for keys in ["", "g", "\x1b?", " g1", "2", "3", "5", "\x1bi", "\x1b/a", "\x1b\x1bf", "\x1b\x1bC", "D", "\x1b\x1b4\nhello @ro", "\x1bv"] {
            press(&mut a, keys);
            for (w, h) in [(1, 1), (20, 5), (40, 12), (80, 24), (120, 40), (200, 50), (320, 90)] {
                shot(&mut a, w, h);
            }
        }
    }

    #[test]
    fn a_pull_request_can_be_read_to_its_end_before_answering() {
        let mut a = busy();
        a.open(0);
        press(&mut a, "v");
        assert!(shot(&mut a, 100, 30).contains("## Why"));
        for _ in 0..10 {
            press(&mut a, "          ");
            shot(&mut a, 100, 30);
        }
        assert!(shot(&mut a, 100, 30).contains("the last line"));
        press(&mut a, "x"); // closes it, and stops nothing
        assert!(a.reading.is_none() && a.stopping.is_none());
    }

    #[test]
    fn the_room_shows_the_decision_the_run_and_the_stream() {
        let mut a = busy();
        a.open(0);
        for (w, h) in [(120, 40), (200, 50)] {
            let got = shot(&mut a, w, h);
            for want in ["Open a PR from feat/orchy-install?", "tests 41/41", "4 passed in 0.9s", "fails only under", "NEEDS YOU"] {
                assert!(got.contains(want), "no {want:?} at {w}×{h}:\n{got}");
            }
        }
        let small = shot(&mut a, 80, 24); // one pane at a time, the decision still on top
        assert!(small.contains("Open a PR") && small.contains("fails only under"), "{small}");
    }
}
