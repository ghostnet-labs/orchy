//! One room's mission control: three columns when there's space, two on a
//! medium terminal, and one pane at a time on a small one.
use super::*;
use crate::app::FILTERS;
use crate::pb::{MemberState, OutputStream, Role, RunResult};
use crate::state::{Kind, Member, Run};

pub fn draw(f: &mut Frame, app: &mut App, area: Rect) {
    let Some(r) = app.room() else { return };
    let needs = needs_height(app, r, if area.width >= 170 { 60 } else { area.width * 2 / 5 }).min(area.height / 2);
    if area.width < 100 {
        // Small: the focused pane, under any decision waiting on you.
        let h = if r.waiting().next().is_some() { needs_height(app, r, area.width).min(area.height / 2) } else { 0 };
        let [top, rest] = Layout::vertical([Constraint::Length(h), Constraint::Min(0)]).areas(area);
        if h > 0 {
            needs_you(f, app, top);
        }
        return focused(f, app, rest);
    }
    let graph_h = graph_height(r);
    let crew_h = r.agents().count() as u16 + 2;
    let left = |f: &mut Frame, app: &App, area: Rect| {
        let [a, b, d] = Layout::vertical([Constraint::Length(graph_h), Constraint::Length(crew_h), Constraint::Min(0)]).areas(area);
        graph(f, app, a);
        progress(f, app, b);
        spend(f, app, d);
    };
    let three = area.width >= 170;
    let side = if three { 60 } else { area.width * 2 / 5 };
    let [l, mid, right] = Layout::horizontal([Constraint::Length(if three { 42 } else { 0 }), Constraint::Min(0), Constraint::Length(side)])
        .spacing(if three { 1 } else { 0 })
        .areas(area);
    if three {
        left(f, app, l);
    }
    let rec_h = (r.agents().count() as u16 + 4).min(area.height / 2);
    let [rec, stream] = Layout::vertical([Constraint::Length(rec_h), Constraint::Min(0)]).areas(mid);
    let [top, run] = Layout::vertical([Constraint::Length(needs), Constraint::Min(0)]).areas(right);
    needs_you(f, app, top);
    if !three && app.focus <= 2 {
        left(f, app, run); // panes 1 and 2 borrow the live run's space
    } else {
        live_run(f, app, run);
    }
    recorder(f, app, rec);
    room_pane(f, app, stream);
}

fn focused(f: &mut Frame, app: &mut App, area: Rect) {
    match app.focus {
        1 => graph(f, app, area),
        2 => {
            let crew = app.room().map_or(0, |r| r.agents().count()) as u16 + 2;
            let [a, b] = Layout::vertical([Constraint::Length(crew), Constraint::Min(0)]).areas(area);
            progress(f, app, a);
            spend(f, app, b);
        }
        3 => recorder(f, app, area),
        5 => live_run(f, app, area),
        _ => room_pane(f, app, area),
    }
}

fn title(n: u8, name: &str, note: &str) -> Spans {
    vec![s(format!("{n} "), LIME), b(name.to_string(), HI), s(format!(" {note}").trim_end().to_string(), DIM)]
}

// ---- 1 crew graph ----

/// Levels of the crew, top down: you, who directs, who builds, their subagents.
fn levels(r: &Room) -> [Vec<(&String, &Member)>; 3] {
    let pick = |roles: &[Role]| r.agents().filter(|(_, m)| roles.contains(&m.role)).collect::<Vec<_>>();
    [pick(&[Role::Director, Role::TechLead]), pick(&[Role::Engineer, Role::Reviewer, Role::Unspecified]), pick(&[Role::Subagent])]
}

fn graph_height(r: &Room) -> u16 {
    3 + 3 * levels(r).iter().filter(|l| !l.is_empty()).count() as u16
}

struct Grid {
    w: usize,
    cells: Vec<Vec<(char, u32, bool)>>,
}

impl Grid {
    fn put(&mut self, x: isize, y: usize, text: &str, rgb: u32, bold: bool) {
        for (i, ch) in text.chars().enumerate() {
            let x = x + i as isize;
            if x >= 0 && (x as usize) < self.w && y < self.cells.len() {
                self.cells[y][x as usize] = (ch, rgb, bold);
            }
        }
    }
    /// One row of box lines from a parent above to its children below.
    fn connect(&mut self, y: usize, parent: usize, children: &[(usize, u32)], trunk: u32) {
        let Some(lo) = children.iter().map(|c| c.0).chain([parent]).min() else { return };
        let hi = children.iter().map(|c| c.0).chain([parent]).max().unwrap_or(lo);
        for x in lo..=hi {
            let child = children.iter().find(|c| c.0 == x);
            let ch = match (x == parent, child.is_some(), x > lo, x < hi) {
                (true, true, false, false) => '│',
                (true, true, true, true) => '┼',
                (true, true, true, false) => '┤',
                (true, true, false, true) => '├',
                (true, false, true, true) => '┴',
                (true, false, true, false) => '╯',
                (true, false, false, _) => '╰',
                (false, true, true, true) => '┬',
                (false, true, true, false) => '╮',
                (false, true, false, _) => '╭',
                _ => '─',
            };
            self.put(x as isize, y, &ch.to_string(), child.map_or(trunk, |c| c.1), false);
        }
    }
    fn lines(self) -> Vec<Line<'static>> {
        let style = |(_, rgb, bold): (char, u32, bool)| {
            let st = Style::new().fg(c(rgb));
            if bold { st.add_modifier(Modifier::BOLD) } else { st }
        };
        let spans = |row: Vec<(char, u32, bool)>| row.into_iter().map(|x| Span::styled(x.0.to_string(), style(x))).collect::<Vec<_>>();
        self.cells.into_iter().map(|row| Line::from(spans(row))).collect()
    }
}

fn graph(f: &mut Frame, app: &App, area: Rect) {
    let Some(r) = app.room() else { return };
    let inner = pane(f, area, title(1, "crew graph", "· edges = traffic"), app.focus == 1);
    let (w, now) = (inner.width as usize, app.now());
    if w < 8 {
        return;
    }
    let mut g = Grid { w, cells: vec![vec![(' ', FG, false); w]; inner.height as usize] };
    let you = w / 2;
    g.put(you as isize - 1, 0, "(Y)", HI, true);
    let queued = if r.queue.is_empty() {
        " you".into()
    } else {
        format!(" you · {} queued{}", r.queue.len(), if r.queue[0].urgent { ", one urgent" } else { "" })
    };
    g.put(you as isize + 3, 0, &queued, DIM, false);

    let x_of = |i: usize, n: usize| w * (2 * i + 1) / (2 * n);
    let busy = |m: &Member| matches!(m.state, MemberState::Working | MemberState::Thinking);
    let mut above: Vec<(&String, usize)> = vec![];
    let mut y = 1;
    for (depth, level) in levels(r).iter().enumerate().filter(|(_, l)| !l.is_empty()) {
        let at: Vec<(&String, usize)> = level.iter().enumerate().map(|(i, (id, _))| (*id, x_of(i, level.len()))).collect();
        // Who each of them hangs from: subagents from the agent that leads
        // them, everyone else from the first member of the level above.
        let first = above.first().map_or(you, |p| p.1);
        let mut groups: Vec<(usize, Vec<(usize, u32)>)> = vec![];
        for (i, (_, m)) in level.iter().enumerate() {
            let parent = above.iter().find(|p| *p.0 == m.parent && depth == 2).map_or(first, |p| p.1);
            let rgb = match m.state {
                MemberState::WaitingOnYou => LIME,
                _ if busy(m) => hue(m.role),
                _ => LINE,
            };
            match groups.iter_mut().find(|g| g.0 == parent) {
                Some(g) => g.1.push((at[i].1, rgb)),
                None => groups.push((parent, vec![(at[i].1, rgb)])),
            }
        }
        for (parent, kids) in &groups {
            let trunk = if kids.iter().any(|k| k.1 == LIME) { LIME } else { LINE };
            g.connect(y, *parent, kids, trunk);
            if trunk == LIME && app.tick % 8 < 4 {
                g.put(*parent as isize, y, "▲", LIME, true);
            }
        }
        y += 1;
        // Peers on a level are joined; a packet marches while they consult.
        for p in at.windows(2) {
            let (a, z) = (p[0].1 + 2, p[1].1.saturating_sub(1));
            let talk = r.consults.iter().rev().find(|c| c.open && ((c.from == *p[0].0 && c.to == *p[1].0) || (c.from == *p[1].0 && c.to == *p[0].0)));
            for x in a..z {
                let Some(talk) = talk else {
                    if depth < 2 {
                        g.put(x as isize, y, "─", LINE, false);
                    }
                    continue;
                };
                let right = talk.from == *p[0].0;
                let phase = if right { x as isize - app.tick as isize / 2 } else { x as isize + app.tick as isize / 2 };
                let ch = if phase.rem_euclid(4) != 0 {
                    "─"
                } else if right {
                    "▸"
                } else {
                    "◂"
                };
                g.put(x as isize, y, ch, r.hue_of(&talk.from), false);
            }
        }
        for (i, (id, m)) in level.iter().enumerate() {
            let x = at[i].1 as isize;
            let letter = m.name.rsplit('·').next().and_then(|p| p.chars().next()).unwrap_or('?').to_ascii_uppercase();
            g.put(x - 1, y, &format!("({letter})"), hue(m.role), true);
            let task = r.run_of(id).and_then(|run| r.tasks.get(&run.task).map(|t| (run, t)));
            let (text, rgb) = match (m.state, task) {
                (MemberState::WaitingOnYou, _) => ("on you".to_string(), LIME),
                (_, Some((run, t))) if t.behind_min > 0 => (format!("{} +{}m", run.task, t.behind_min), AMBER),
                (_, Some((run, t))) if t.est_min > 0 => (format!("{} {:.0}%", run.task, r.progress(id, now).0 * 100.0), DIM),
                (_, Some((run, _))) => (run.task.clone(), DIM),
                _ => (state_name(m.state).to_string(), DIM),
            };
            let slot = (w / level.len()).saturating_sub(1);
            let text = fit(&text, text.width().min(slot));
            g.put(x - text.width() as isize / 2, y + 1, &text, rgb, false);
        }
        y += 2;
        above = at;
    }
    lines(f, inner, g.lines());
}

// ---- 2 crew progress, and spend ----

fn progress(f: &mut Frame, app: &App, area: Rect) {
    let Some(r) = app.room() else { return };
    let inner = pane(f, area, title(2, "crew progress", "· task · eta"), app.focus == 2);
    let now = app.now();
    let bar = (inner.width as usize).saturating_sub(28).clamp(4, 24);
    let rows = r.agents().map(|(id, m)| {
        let (p, over) = r.progress(id, now);
        let run = r.run_of(id);
        let late = run.and_then(|x| r.tasks.get(&x.task)).map_or(0, |t| t.behind_min);
        let rgb = if over { AMBER } else { hue(m.role) };
        let (eta, eta_rgb) = match (m.state, run) {
            (MemberState::WaitingOnYou, _) => ("you".into(), LIME),
            (_, Some(_)) if late > 0 => (format!("+{late}m"), AMBER),
            (_, Some(_)) if r.eta.get(id).is_some_and(|e| *e > 0) => (hhmm(r.eta[id]), FG),
            (MemberState::Paused, _) => ("paused".into(), DIM),
            _ => ("—".into(), FAINT),
        };
        let mut l = vec![s(fit(&m.name.to_lowercase(), 9), hue(m.role))];
        l.extend(gauge(p, bar, rgb, "▰", "▱"));
        l.push(s(if run.is_some() { format!(" {} ", spin(app)) } else { "   ".into() }, rgb));
        l.push(s(fit(run.map_or("", |x| &x.task), 8), DIM));
        l.push(s(eta, eta_rgb));
        Line::from(l)
    });
    lines(f, inner, rows.collect());
}

fn spend(f: &mut Frame, app: &App, area: Rect) {
    let Some(r) = app.room() else { return };
    let inner = pane(f, area, vec![b("spend", HI)], false);
    let (now, w) = (app.now(), inner.width as usize);
    let hour = 3_600_000;
    let (spent, burn, cap) = (r.spent_since(app.midnight()), r.spent_since(now - hour), r.cap_today(app.midnight()));
    let mut l = vec![{
        let mut x = vec![s("today ", DIM), b(money(spent), HI), s(format!(" of {}", round_money(cap)), DIM)];
        // When today's cap runs out at this burn rate, if it does today.
        let end = now + ((cap - spent) / burn.max(1e-9) * hour as f64).min(1e12) as i64;
        if burn > 0.0 && spent >= cap {
            x.push(s(" · cap reached", AMBER));
        } else if burn > 0.0 && end < app.midnight() + 24 * hour {
            x.push(s(format!(" · cap {}", hhmm(end)), AMBER));
        }
        Line::from(x)
    }];
    // The last hour in five-minute steps, newest on the right.
    let mut slots = [0.0f64; 12];
    for run in r.runs.iter().filter(|x| x.end > now - hour && x.end <= now) {
        slots[11 - ((now - run.end) / 300_000).min(11) as usize] += run.cost;
    }
    let top = slots.iter().cloned().fold(0.0, f64::max).max(1e-9);
    let spark: String = slots.iter().map(|v| ['▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'][(v / top * 7.0).round() as usize]).collect();
    l.push(Line::from(vec![s("burn  ", DIM), s(spark, LIME), s(format!(" {}/h", money(burn)), DIM)]));
    if let Some(g) = r.goal.as_ref().filter(|g| g.budget > 0.0) {
        let spent = r.goal_spent();
        let mut x = vec![s("goal  ", DIM)];
        x.extend(gauge(spent / g.budget, 16, if spent > g.budget * 0.85 { AMBER } else { HI }, "█", "█"));
        x.push(s(format!(" {}/{}", money(spent), round_money(g.budget)), DIM));
        l.push(Line::from(x));
    }
    let model = w.saturating_sub(24).clamp(6, 16);
    l.extend([Line::default(), Line::from(s(format!("{}{}{}{:>7}", fit("agent", 9), fit("model", model + 1), fit("p50", 7), "cost"), DIM))]);
    for (id, m) in r.agents() {
        let mut took: Vec<i64> = r.runs.iter().filter(|x| x.member == *id && x.latency > 0).map(|x| x.latency).collect();
        took.sort_unstable();
        let p50 = took.get(took.len() / 2).map_or("—".into(), |t| format!("{:.1}s", *t as f64 / 1000.0));
        let cost: f64 = r.runs.iter().filter(|x| x.member == *id).map(|x| x.cost).sum();
        l.push(Line::from(vec![
            s(fit(&m.name.to_lowercase(), 9), hue(m.role)),
            s(format!("{} ", fit(&model_name(&m.model), model)), DIM),
            s(format!("{}{:>7}", fit(&p50, 7), money(cost)), FG),
        ]));
    }
    lines(f, inner, l);
}

// ---- 3 flight recorder ----

const HOUR: i64 = 3_600_000;

fn recorder(f: &mut Frame, app: &App, area: Rect) {
    let Some(r) = app.room() else { return };
    let inner = pane(f, area, title(3, "flight recorder", "· last hour"), app.focus == 3);
    const NAMES: usize = 10;
    let w = (inner.width as usize).saturating_sub(NAMES);
    if w < 10 {
        return;
    }
    let now = app.now();
    let (t1, span) = (now + HOUR * 6 / 100, HOUR);
    let t0 = t1 - span;
    let x = |t: i64| ((t - t0) as f64 / span as f64 * w as f64).floor() as isize;
    let now_x = x(now);

    // A tick every ten minutes, or every twenty when they'd touch.
    let mut axis = vec![' '; w];
    let every = if w >= 60 { 600_000 } else { 1_200_000 };
    let mut t = (t0 / every + 1) * every;
    while t < now {
        let label = hhmm(t);
        let at = x(t);
        if at >= 0 && at as usize + label.len() + 1 < now_x as usize {
            for (i, ch) in label.chars().enumerate() {
                axis[at as usize + i] = ch;
            }
        }
        t += every;
    }
    for (i, ch) in "now".chars().enumerate() {
        if let Some(cell) = axis.get_mut(now_x as usize + i) {
            *cell = ch;
        }
    }
    let mut l = vec![Line::from(s(" ".repeat(NAMES) + &axis.iter().collect::<String>(), DIM))];
    let followed = r.followed().map(|x| x.id.as_str()).unwrap_or("");
    for (id, m) in r.agents() {
        let mut cells: Vec<(char, u32)> = vec![('·', LINE); w];
        for run in r.runs.iter().filter(|x| x.member == *id && (x.end == 0 || x.end > t0)) {
            let end = if run.end == 0 { now } else { run.end };
            let task = r.tasks.get(&run.task);
            let est = task.filter(|t| t.est_min > 0).map_or(i64::MAX, |t| run.start + t.est_min as i64 * 60_000);
            let late = task.is_some_and(|t| t.behind_min > 0);
            let a = x(run.start).max(0);
            for i in a..=x(end).clamp(a, w as isize - 1) {
                let at = t0 + (i as i64 * span) / w as i64;
                let picked = app.scrub.as_deref() == Some(&run.id) || (app.scrub.is_none() && run.id == followed);
                let over = late || at > est;
                cells[i as usize] = match (app.scrub.as_deref() == Some(&run.id), over) {
                    (true, _) => ('█', HI),
                    (_, true) => ('▒', AMBER),
                    _ => (if picked { '█' } else { '▆' }, hue(m.role)),
                };
            }
        }
        if let Some(cell) = cells.get_mut(now_x as usize) {
            *cell = ('│', LIME);
        }
        let sub = if m.role == Role::Subagent { format!("└ {}", m.name.to_lowercase()) } else { m.name.to_lowercase() };
        let mut row = vec![s(fit(&sub, NAMES), hue(m.role))];
        for run in cells.chunk_by(|a, b| a.1 == b.1) {
            row.push(s(run.iter().map(|x| x.0).collect::<String>(), run[0].1));
        }
        l.push(Line::from(row));
    }
    if let Some(run) = app.scrub.as_ref().and_then(|id| r.runs.iter().find(|x| x.id == *id)) {
        let what = r.tasks.get(&run.task).map_or(model_name(&run.model), |t| format!("{} {}", run.task, t.title));
        let till = if run.end == 0 { "now".into() } else { hhmm(run.end) };
        let took = dur(if run.end == 0 { now } else { run.end } - run.start);
        l.push(Line::from(vec![
            s(r.name_of(&run.member), r.hue_of(&run.member)),
            s(format!(" {what}"), HI),
            s(format!(" · {}–{till} · {took} · {}", hhmm(run.start), money(run.cost)), DIM),
        ]));
    }
    lines(f, inner, l);
}

// ---- 4 room ----

fn kind_look(k: Kind) -> (&'static str, u32) {
    match k {
        Kind::Chat => ("CHAT", DIM),
        Kind::Ask => ("ASK", HI),
        Kind::Queue => ("QUEUE", BLUE),
        Kind::Steer => ("STEER", ORANGE),
        Kind::Digest => ("DIGEST", DIM),
        Kind::Status => ("STATUS", BLUE),
        Kind::Heartbeat => ("HEARTBEAT", FAINT),
        Kind::Event => ("EVENT", DIM),
        Kind::Consult => ("CONSULT", HI),
        Kind::Fixed => ("FIXED", GREEN),
        Kind::Behind => ("BEHIND", AMBER),
        Kind::NeedsYou => ("NEEDS YOU", LIME),
        Kind::Decided => ("DECIDED", VIOLET),
    }
}

/// One thing said, wrapped under its own name rather than the time column.
fn said(head: Spans, who: Spans, text: &str, rgb: u32, w: usize) -> Vec<Line<'static>> {
    let indent: usize = head.iter().map(Span::width).sum();
    let name: usize = who.iter().map(Span::width).sum::<usize>() + 1;
    let rest = w.saturating_sub(indent).max(8);
    // Each line an agent wrote starts a new one here; **bold** marks are dropped.
    let text = text.replace("**", "");
    let mut written = text.lines().map(str::trim_end).filter(|l| !l.is_empty());
    let mut parts = wrap(written.next().unwrap_or("").trim_start(), rest.saturating_sub(name), rest);
    for l in written {
        match l.trim_start().strip_prefix("- ") {
            Some(item) => {
                let (pad, mark) = if l.starts_with("  ") { ("  ", "◦ ") } else { ("", "• ") };
                let room = rest - pad.len() - 2;
                parts.extend(wrap(item, room, room).into_iter().enumerate().map(|(i, p)| format!("{pad}{}{p}", if i == 0 { mark } else { "  " })))
            }
            None => parts.extend(wrap(l.trim_start(), rest, rest)),
        }
    }
    let mut parts = parts.into_iter();
    let mut first = head;
    first.extend(who);
    first.push(s(format!(" {}", parts.next().unwrap_or_default()), rgb));
    let mut out = vec![Line::from(first)];
    out.extend(parts.map(|p| Line::from(s(" ".repeat(indent) + &p, rgb))));
    out
}

/// What a long task move opens with: before evidence was kept apart it was part
/// of the text, and the opening is the part meant for the person.
pub fn opening(text: &str) -> String {
    const MAX: usize = 280;
    if text.len() <= MAX {
        return text.to_string();
    }
    let line = text.lines().next().unwrap_or_default();
    let start = &line[..line.floor_char_boundary(MAX)];
    match [". ", "! ", "? "].iter().filter_map(|e| start.rfind(e)).max() {
        Some(i) => start[..=i].to_string(),
        None => format!("{}…", start.rsplit_once(' ').map_or(start, |x| x.0)),
    }
}

fn room_pane(f: &mut Frame, app: &mut App, area: Rect) {
    let Some(r) = app.room() else { return };
    let mut t = vec![s("4 ", LIME), b("room ", HI), s("·", DIM)];
    for (i, (name, _)) in FILTERS.iter().enumerate() {
        t.push(if i == app.filter { b(format!(" {name}"), LIME) } else { s(format!(" {name}"), DIM) });
    }
    let inner = pane(f, area, t, app.focus == 4);
    let [view, rule, input, hint] =
        Layout::vertical([Constraint::Min(0), Constraint::Length(1), Constraint::Length(1), Constraint::Length(u16::from(app.composing))])
            .areas(inner);
    let (w, h) = (view.width as usize, view.height as usize);

    // Built from the newest up, and only as far as the screen needs.
    let name = |id: &str| s(r.name_of(id), r.hue_of(id));
    let mut up: Vec<Line> = vec![];
    for (id, m) in r.agents().filter(|(_, m)| m.state == MemberState::Thinking).collect::<Vec<_>>().into_iter().rev() {
        up.push(Line::from(vec![s("now   ", DIM), s("TYPING    ", hue(m.role)), name(id), s(format!(" is thinking {}", spin(app)), DIM)]));
    }
    let kinds = FILTERS[app.filter].1;
    let want = h + app.scroll;
    for row in r.rows.iter().rev().filter(|x| kinds.is_empty() || kinds.contains(&x.kind)) {
        if up.len() >= want {
            break;
        }
        let (kind, rgb) = kind_look(row.kind);
        let mut who = vec![name(&row.actor)];
        if !row.to.is_empty() {
            who.extend([s("→", DIM), name(&row.to)]);
        }
        if let Some((to, what)) = &row.answers {
            let what = what.split_whitespace().collect::<Vec<_>>().join(" ");
            who.extend([s(" answers ", DIM), name(to), s(format!(" “{}”", fit(&what, 40).trim_end()), FAINT)]);
        }
        if row.repeats > 1 {
            who.push(s(format!(" ×{} since {}", row.repeats, hhmm(row.since)), FAINT));
        }
        let text = if row.kind == Kind::Event { opening(&row.text) } else { row.text.clone() };
        let muted = row.kind == Kind::Heartbeat;
        let mut block = said(vec![s(format!("{} ", hhmm(row.at)), DIM), s(fit(kind, 10), rgb)], who, &text, if muted { FAINT } else { FG }, w);
        const MOST: usize = 6;
        for x in row.files.iter().take(MOST) {
            let mut l = vec![s(" ".repeat(16), DIM)];
            if x.added + x.removed > 0 {
                l.extend([s(format!("{:>5} ", format!("+{}", x.added)), GREEN), s(format!("{:<5} ", format!("−{}", x.removed)), RED)]);
            } else {
                l.push(s("changed     ", DIM));
            }
            l.push(s(x.path.clone(), DIM));
            block.push(Line::from(l));
        }
        if row.files.len() > MOST {
            block.push(Line::from(s(format!("{}and {} more files", " ".repeat(16), row.files.len() - MOST), DIM)));
        }
        for (who, what) in &row.replies {
            block.extend(said(vec![s(" ".repeat(14) + "↳ ", DIM)], vec![name(who)], what, FG, w));
        }
        up.extend(block.into_iter().rev());
    }
    let past_top = up.len() < want;
    let scroll = app.scroll.min(up.len().saturating_sub(h));
    let mut shown: Vec<Line> = up.into_iter().skip(scroll).take(h).collect();
    shown.reverse();
    if shown.is_empty() {
        shown.push(Line::from(s("Nothing here yet.", DIM)));
    }
    lines(f, view, shown);

    let mark = if scroll > 0 { format!("─ {scroll} newer below · G jumps there ") } else { String::new() };
    lines(f, rule, vec![Line::from(s(fit(&mark, mark.width()) + &"─".repeat(w.saturating_sub(mark.width())), LINE))]);

    let [mark, field] = Layout::horizontal([Constraint::Length(3), Constraint::Min(0)]).areas(input);
    lines(f, mark, vec![Line::from(s(" › ", LIME))]);
    if app.composing || !app.input.text.is_empty() {
        // Long text slides left so the cursor stays in view.
        let at = app.input.text[..app.input.at].width();
        let slide = (at + 1).saturating_sub(field.width as usize);
        f.render_widget(Paragraph::new(s(app.input.text.clone(), HI)).scroll((0, slide as u16)), field);
        if app.composing && field.width > 0 {
            f.set_cursor_position((field.x + (at - slide) as u16, field.y));
        }
    } else {
        lines(f, field, vec![Line::from(s("↵ to write · @agent, /command or words", DIM))]);
    }
    if app.composing {
        let names = app.mentions();
        let l = if names.is_empty() {
            s("the Director works out what it is; @mention someone to write to them", DIM)
        } else {
            s(format!("{}  tab completes", names.iter().map(|n| format!("@{n}")).collect::<Vec<_>>().join(" ")), BLUE)
        };
        lines(f, hint, vec![Line::from(l)]);
    }
    if past_top {
        app.scroll = scroll; // don't count keys pressed past the top
    }
}

// ---- needs you ----

fn card_lines(app: &App, r: &Room, w: usize) -> Vec<Line<'static>> {
    let Some(a) = r.waiting().next() else {
        return vec![Line::from(s("Nothing is waiting on you.", DIM))];
    };
    decision(a, w, Some(app.other))
}

/// A decision as a card: the question, its evidence, and the keys that answer it.
pub fn decision(a: &crate::state::Approval, w: usize, active: Option<usize>) -> Vec<Line<'static>> {
    let mut l: Vec<Line> = wrap(&a.summary, w, w).into_iter().map(|t| Line::from(b(t, HI))).collect();
    if let Some(pr) = &a.pr {
        l.extend(
            wrap(&format!("{} → {} at {}", pr.head, pr.base, pr.commit.get(..7).unwrap_or_default()), w, w)
                .into_iter()
                .map(|t| Line::from(s(t, BLUE))),
        );
    }
    l.extend(wrap(&a.evidence.join("  ·  "), w, w).into_iter().filter(|t| !t.is_empty()).map(|t| Line::from(s(t, DIM))));
    if let Some(steps) = active {
        let yes = a.options.get(a.option(steps) as usize).filter(|o| !o.is_empty()).map_or("approve".into(), |o| o.to_lowercase());
        let mut keys = vec![s("  h", LIME), s(" hold", FG), s("  w", LIME), s(" why?", FG)];
        if a.options.len() > 1 {
            keys.extend([s("  ]", LIME), s(format!(" {} more", a.options.len() - 1), FG)]);
        }
        if a.pr.is_some() {
            keys.extend([s("  v", LIME), s(" read it", FG)]);
        }
        let used: usize = keys.iter().map(Span::width).sum();
        let mut row = vec![badge(format!("a {}", fit(&yes, yes.width().min(w.saturating_sub(used + 4)))), if steps == 0 { LIME } else { AMBER })];
        row.extend(keys);
        l.push(Line::from(row));
    }
    l
}

fn elsewhere(app: &App) -> Option<Line<'static>> {
    let mut l = vec![];
    for (i, r) in app.rooms.iter().enumerate().filter(|(i, _)| app.cur != Some(*i)) {
        let n = r.waiting().count();
        if n > 0 {
            l.extend([s(format!("  g{} ", i + 1), LIME), s(format!("{} ●{n}", r.name), r.colour)]);
        }
    }
    (!l.is_empty()).then(|| {
        l.insert(0, s("also waiting", DIM));
        Line::from(l)
    })
}

fn needs_height(app: &App, r: &Room, width: u16) -> u16 {
    let w = width.saturating_sub(4) as usize;
    card_lines(app, r, w).len() as u16 + 2 + u16::from(elsewhere(app).is_some())
}

fn needs_you(f: &mut Frame, app: &App, area: Rect) {
    let Some(r) = app.room() else { return };
    let n = r.waiting().count();
    let t = match r.waiting().next() {
        None => vec![b("needs you", HI), s(" · 0", DIM)],
        Some(a) => {
            let mut t = vec![b("▲ needs you", LIME)];
            if n > 1 {
                t.push(s(format!(" · 1 of {n}"), DIM));
            }
            t.extend([s(" · ", DIM), s(r.name_of(&a.actor), r.hue_of(&a.actor)), s(format!(" · waiting {}", dur(app.now() - a.at)), DIM)]);
            t
        }
    };
    let inner = pane(f, area, t, n > 0);
    let mut l = card_lines(app, r, inner.width as usize);
    // On a short pane the question gives way before the keys do.
    let room = (inner.height as usize).saturating_sub(usize::from(elsewhere(app).is_some()));
    if l.len() > room && room > 0 {
        let keys = l.pop().unwrap_or_default();
        l.truncate(room - 1);
        l.push(keys);
    }
    l.extend(elsewhere(app));
    lines(f, inner, l);
}

// ---- 5 live run ----

/// A run's id is a ULID; its last letters are enough to tell runs apart.
fn short_id(id: &str) -> String {
    if id.len() == 26 { id[20..].to_lowercase() } else { id.to_string() }
}

fn step_look(tool: &str, failed: bool) -> (&'static str, u32) {
    match (failed, tool) {
        (true, _) => ("✗", RED),
        (_, "Edit" | "Write") => ("✎", 0xB7BEC9),
        (_, "ask_peer") => ("⇄", BLUE),
        (_, "Bash") => ("✓", GREEN),
        _ => ("·", 0x8E96A3),
    }
}

fn live_run(f: &mut Frame, app: &mut App, area: Rect) {
    let Some(r) = app.room() else { return };
    let Some(run) = r.followed() else {
        let inner = pane(f, area, title(5, "live run", ""), app.focus == 5);
        return lines(f, inner, vec![Line::from(s("No runs yet.", DIM))]);
    };
    let inner = pane(f, area, title(5, "live run", &format!("· following {}", short_id(&run.id))), app.focus == 5);
    let (w, h, now) = (inner.width as usize, inner.height as usize, app.now());
    let task = r.tasks.get(&run.task);
    let (badge_text, rgb) = match (run.end, run.result, task.map_or(0, |t| t.behind_min)) {
        (0, _, late) if late > 0 => (format!("{} RUNNING +{late}m", spin(app)), AMBER),
        (0, ..) => (format!("{} RUNNING", spin(app)), GREEN),
        (_, RunResult::Ok, _) => ("✓ FINISHED".into(), DIM),
        (_, RunResult::Interrupted, _) => ("■ STOPPED".into(), AMBER),
        (_, RunResult::BudgetExceeded, _) => ("✗ OVER BUDGET".into(), RED),
        (_, RunResult::Refused, _) => ("✗ REFUSED".into(), RED),
        _ => ("✗ FAILED".into(), RED),
    };
    let who = r.name_of(&run.member);
    let what = task.map_or(" · turn".into(), |t| format!(" · {} {}", run.task, t.title));
    let gap = w.saturating_sub(who.width() + badge_text.width() + 1);
    let mut l = vec![Line::from(vec![b(who, r.hue_of(&run.member)), b(fit(&what, gap), HI), s(" ", FG), b(badge_text, rgb)])];
    let lead = r.members.get(&run.member).filter(|m| !m.parent.is_empty()).map_or(String::new(), |m| format!(" · led by {}", r.name_of(&m.parent)));
    l.push(Line::from(s(format!("{} · {} effort{lead}", model_name(&run.model), run.effort), DIM)));
    let end = if run.end == 0 { now } else { run.end };
    let figures = if run.end == 0 { ("…".into(), "…".into()) } else { (count(run.tokens as f64), money(run.cost)) };
    l.push(Line::from(vec![
        s("elapsed ", DIM),
        s(dur(end - run.start), FG),
        s("  tokens ", DIM),
        s(figures.0, FG),
        s("  cost ", DIM),
        s(figures.1, FG),
    ]));
    if run.context.1 > 0 {
        let (used, limit) = run.context;
        let rgb = if used * 5 > limit * 4 { AMBER } else { FG };
        l.push(Line::from(vec![s("context ", DIM), s(format!("{}k", used / 1000), rgb), s(format!(" of {}k", limit / 1000), DIM)]));
    }
    l.push(Line::default());

    // The steps on the run's own clock, as many of the latest as leave the output room.
    let keep = h.saturating_sub(l.len() + 10).min(h / 3).max(1);
    trace(&mut l, r, run, app, w, keep, end);
    let top = (l.len() as u16).min(inner.height);
    let [head, term] = Layout::vertical([Constraint::Length(top), Constraint::Min(0)]).areas(inner);
    lines(f, head, l);
    if term.height < 3 {
        return;
    }

    let steps = run.steps.len();
    let block = Block::bordered()
        .border_type(BorderType::Rounded)
        .border_style(Style::new().fg(c(SEL)))
        .style(Style::new().bg(c(TERM)))
        .title(Line::from(s(format!(" output · step {steps} "), DIM)));
    let out = block.inner(term);
    f.render_widget(block, term);
    let out = out.inner(Margin::new(1, 0));
    let (ow, oh) = (out.width as usize, out.height as usize);
    let mut up: Vec<Line> = vec![];
    // A test suite can print nothing for minutes; say that it is still going.
    let quiet = now - run.steps.last().map_or(0, |s| s.at + s.ms).max(run.start);
    if run.end == 0 && quiet > 5000 {
        up.push(Line::from(s(fit(&format!("still working · {} on this step", dur(quiet)), ow.saturating_sub(1)).trim_end().to_string(), DIM)));
    }
    let want = oh + app.out_scroll;
    let mut shown: Vec<Line> =
        if run.out.is_empty() { vec![Line::from(s(if run.end == 0 { "No output yet." } else { "It printed nothing." }, DIM))] } else { vec![] };
    for (stream, text) in run.out.iter().rev() {
        if up.len() >= want {
            break;
        }
        let arrow = if *stream == OutputStream::Narration { "→ " } else { "" };
        up.extend(cut(&format!("{arrow}{text}"), ow).into_iter().rev().map(|t| Line::from(s(t, output(*stream)))));
    }
    let past_top = up.len() < want;
    let scroll = app.out_scroll.min(up.len().saturating_sub(oh));
    let mut tail: Vec<Line> = up.into_iter().skip(scroll).take(oh).collect();
    tail.reverse();
    if run.end == 0
        && scroll == 0
        && app.tick % 8 < 4
        && let Some(last) = tail.last_mut()
    {
        last.push_span(s("▌", GREEN));
    }
    shown.extend(tail);
    lines(f, out, shown);
    if past_top {
        app.out_scroll = scroll;
    }
}

/// Output keeps its own spacing, so it's cut at the edge rather than wrapped by word.
fn cut(text: &str, w: usize) -> Vec<String> {
    let (mut out, mut used) = (vec![String::new()], 0);
    for ch in text.chars() {
        let cw = ch.width().unwrap_or(0);
        if used + cw > w.max(1) {
            out.push(String::new());
            used = 0;
        }
        out.last_mut().expect("never empty").push(ch);
        used += cw;
    }
    out
}

/// Each step as a bar between the run's start and now, with the estimate marked.
fn trace(l: &mut Vec<Line<'static>>, r: &Room, run: &Run, app: &App, w: usize, keep: usize, end: i64) {
    let label = (w * 2 / 5).clamp(8, 30);
    let lane = w.saturating_sub(label + 3);
    if lane < 8 {
        return;
    }
    let est = r.tasks.get(&run.task).map_or(0, |t| t.est_min as i64 * 60_000);
    // From its start on the left to now, or its end, on the right, for every run.
    let span = (end - run.start).max(1);
    let x = |ms: i64| ((ms as f64 / span as f64 * lane as f64) as usize).min(lane - 1);
    let marks = |cells: &mut Vec<(char, u32)>| {
        if est > 0 && est < span {
            cells[x(est)] = ('┆', AMBER);
        }
    };
    let mut row = |icon: (&'static str, u32), text: &str, from: i64, ms: i64, live: bool| {
        let mut cells = vec![(' ', FG); lane];
        let (a, z) = (x((from - run.start).max(0)), x((from - run.start + ms).max(0)));
        for (i, cell) in cells.iter_mut().enumerate().take(z + 1).skip(a) {
            *cell = (
                if !live {
                    '█'
                } else if (i + app.tick / 2).is_multiple_of(2) {
                    '▓'
                } else {
                    '▒'
                },
                icon.1,
            );
        }
        marks(&mut cells);
        let mut line = vec![s(format!("{} ", icon.0), icon.1), s(format!("{} ", fit(text, label)), if live { HI } else { FG })];
        for part in cells.chunk_by(|a, b| a.1 == b.1) {
            line.push(s(part.iter().map(|p| p.0).collect::<String>(), part[0].1));
        }
        l.push(Line::from(line));
    };
    let working = run.end == 0;
    let hidden = run.steps.len().saturating_sub(keep - usize::from(working && keep > 1));
    for st in &run.steps[hidden..] {
        row(step_look(&st.tool, st.failed), &format!("{} {}", st.tool, st.summary), st.at, st.ms, false);
    }
    if working && keep > 1 {
        let from = run.steps.last().map_or(run.start, |st| st.at + st.ms);
        row(("▶", AMBER), "working", from, (end - from).max(0), true);
    }
}
