//! The fleet: every room at a glance, and every decision in one inbox.
use super::*;
use crate::pb::Provider;
use crate::state::Kind;

pub fn draw(f: &mut Frame, app: &App, area: Rect) {
    let rooms_h = app.rooms.len() as u16 * 2 + 3;
    let n = app.decisions().len();
    if area.width >= 150 {
        let [l, r] = Layout::horizontal([Constraint::Min(0), Constraint::Length(60)]).spacing(1).areas(area);
        let [a, b, d] = Layout::vertical([
            Constraint::Length(rooms_h),
            Constraint::Length(4 + app.usage.iter().filter(|u| u.installed).count() as u16),
            Constraint::Min(0),
        ])
        .areas(l);
        rooms(f, app, a);
        tokens(f, app, b);
        feed(f, app, d);
        inbox(f, app, r);
    } else {
        let want = if n == 0 { 3 } else { inbox_lines(app, area.width.saturating_sub(4) as usize).0.len() as u16 + 2 };
        let inbox_h = want.min(area.height.saturating_sub(rooms_h + 4).max(6));
        let [a, b, d] = Layout::vertical([Constraint::Length(rooms_h), Constraint::Length(inbox_h), Constraint::Min(0)]).areas(area);
        rooms(f, app, a);
        inbox(f, app, b);
        feed(f, app, d);
    }
}

fn rooms(f: &mut Frame, app: &App, area: Rect) {
    let inner = pane(f, area, vec![b("rooms", HI), s(" · ↵ opens", DIM)], false);
    let w = inner.width as usize;
    let wide = w >= 100;
    let (bar, crew) = (if wide { 18 } else { 8 }, app.rooms.iter().map(|r| r.agents().count()).max().unwrap_or(0).max(4));
    let fixed = 5 + 17 + bar + 3 + 7 + crew + 2 + 8 + 10 + if wide { 10 } else { 0 };
    let goal_w = w.saturating_sub(fixed);
    let mut l = vec![Line::from(s(
        format!(
            "     {}{}{}   {}{}  {}{}state",
            fit("room", 17),
            fit("goal", goal_w),
            fit("progress", bar),
            fit("eta", 7),
            fit("crew", crew),
            fit("today", 8),
            " ".repeat(if wide { 10 } else { 0 })
        ),
        DIM,
    ))];
    let midnight = app.midnight();
    for (i, r) in app.rooms.iter().enumerate() {
        let on = i == app.sel;
        let bg = if on { 0x16191E } else { BG };
        let working = r.working();
        let eta = match (r.paused, r.behind(), r.goal_eta()) {
            (true, ..) => ("paused".into(), DIM),
            (_, late, _) if late > 0 => (format!("+{late}m"), AMBER),
            (.., 0) => ("—".into(), FAINT),
            (.., t) => (hhmm(t), FG),
        };
        let mut a = vec![
            b(if on { "› " } else { "  " }, LIME),
            s(if i < 9 { format!("{} ", i + 1) } else { "  ".into() }, DIM),
            s("■", r.colour),
            if on { b(format!(" {}", fit(&r.name, 16)), HI) } else { s(format!(" {}", fit(&r.name, 16)), FG) },
            s(fit(r.goal.as_ref().map_or("no goal yet", |g| &g.title), goal_w.saturating_sub(1)) + if goal_w > 0 { " " } else { "" }, FG),
        ];
        a.extend(goal_bar(r, bar, "▰", "▱"));
        a.push(s(if working > 0 && !r.paused { format!(" {} ", spin(app)) } else { "   ".into() }, AMBER));
        a.push(s(fit(&eta.0, 7), eta.1));
        let mut lit = 0;
        for (_, m) in r.agents() {
            use crate::pb::MemberState::*;
            let rgb = match m.state {
                WaitingOnYou => LIME,
                Working | Thinking => hue(m.role),
                _ => FAINT,
            };
            a.push(b(m.name.rsplit('·').next().and_then(|p| p.chars().next()).unwrap_or('?').to_string(), rgb));
            lit += 1;
        }
        let spent = r.spent_since(midnight);
        a.push(s(" ".repeat(crew - lit + 2) + &fit(&money(spent), 8), FG));
        if wide {
            a.extend(gauge(if r.cap_today(midnight) > 0.0 { spent / r.cap_today(midnight) } else { 0.0 }, 8, r.colour, "█", "█"));
            a.push(s("  ", FG));
        }
        let (state, rgb) = state_of(r);
        a.push(b(state, rgb));
        l.push(filled(a, w, bg));

        let needs = r.waiting().count();
        let mut sub = vec![format!("{working} working")];
        if needs > 0 {
            sub.push(format!("{needs} decision{}", if needs == 1 { "" } else { "s" }));
        }
        if !r.queue.is_empty() {
            sub.push(format!("{} queued", r.queue.len()));
        }
        let repo = r.repo.trim_start_matches("https://").trim_start_matches("github.com/");
        let place = [repo, &r.branch].into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join(" · ");
        l.push(filled(
            vec![s(
                fit(&format!("      {}", [place, sub.join(" · ")].into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join("   ")), w),
                DIM,
            )],
            w,
            bg,
        ));
    }
    lines(f, inner, l);
}

/// A row painted edge to edge, so the selected one reads as a bar.
fn filled(spans: Spans, w: usize, bg: u32) -> Line<'static> {
    let used: usize = spans.iter().map(Span::width).sum();
    let mut l: Spans = spans.into_iter().map(|x| if x.style.bg.is_none() { x.bg(c(bg)) } else { x }).collect();
    l.push(s(" ".repeat(w.saturating_sub(used)), FG).bg(c(bg)));
    Line::from(l)
}

/// Who is using each provider's key, over the last 15 minutes.
fn tokens(f: &mut Frame, app: &App, area: Rect) {
    let inner = pane(f, area, vec![b("tokens by key", HI), s(" · last 15 min · split by room", DIM)], false);
    let since = app.now() - 900_000;
    let w = (inner.width as usize).saturating_sub(30).clamp(10, 60);
    let keys = [(Provider::Anthropic, "anthropic"), (Provider::Openai, "openai")].map(|(p, name)| {
        let used: Vec<(u32, i64)> = app
            .rooms
            .iter()
            .map(|r| {
                (
                    r.colour,
                    r.runs.iter().filter(|x| x.end > since && r.members.get(&x.member).is_some_and(|m| m.provider == p)).map(|x| x.tokens).sum(),
                )
            })
            .collect();
        (name, used.iter().map(|u| u.1).sum::<i64>(), used)
    });
    // The busier key fills its bar, and the other is to the same scale.
    let most = keys.iter().map(|k| k.1).max().unwrap_or(0).max(1);
    let rows = keys.map(|(name, total, used)| {
        let mut l = vec![s(fit(name, 11), FG)];
        let mut left = w;
        for (rgb, n) in used {
            let k = ((n as f64 / most as f64 * w as f64).round() as usize).min(left);
            left -= k;
            l.push(s("█".repeat(k), rgb));
        }
        l.push(s("░".repeat(left), LINE));
        l.push(s(format!("  {} tok/min", count(total as f64 / 15.0)), DIM));
        Line::from(l)
    });
    let mut l = rows.to_vec();
    for u in app.usage.iter().filter(|u| u.installed) {
        let of = if u.limit > 0.0 { format!(" of {}", money(u.limit)) } else { String::new() };
        // Only with the account's own figures, or once the person has looked it
        // up, can it be said what is left.
        let used = u.report.as_ref().map_or(u.spent + u.elsewhere, |r| r.total + r.live);
        let known = u.limit > 0.0 && (u.report.is_some() || u.checked.is_some());
        let left = if known { format!(" · about {} left", money((u.limit - used).max(0.0))) } else { String::new() };
        let who = if u.report.is_some() { "account" } else { "orchy" };
        let until = u
            .resets
            .parse::<chrono::DateTime<chrono::Utc>>()
            .map_or(String::new(), |t| format!(" · resets in {} days", (t - chrono::Utc::now()).num_days()));
        l.push(Line::from(vec![
            s(fit(&u.provider, 11), FG),
            s(format!("{who} used {}{of} this month{left}{until}", money(if u.report.is_some() { used } else { u.spent })), DIM),
        ]));
    }
    lines(f, inner, l);
}

fn feed(f: &mut Frame, app: &App, area: Rect) {
    if area.height < 3 {
        return;
    }
    let inner = pane(f, area, vec![b("across rooms", HI)], false);
    let h = inner.height as usize;
    let mut rows: Vec<_> = app
        .rooms
        .iter()
        .flat_map(|r| r.rows.iter().rev().filter(|x| !matches!(x.kind, Kind::Heartbeat | Kind::Ask)).take(h).map(move |x| (r, x)))
        .collect();
    rows.sort_by_key(|(_, x)| std::cmp::Reverse(x.at));
    let w = inner.width as usize;
    lines(
        f,
        inner,
        rows.into_iter()
            .take(h)
            .map(|(r, x)| {
                let who = r.name_of(&x.actor);
                let used = 6 + 17 + who.width() + 1;
                Line::from(vec![
                    s(format!("{} ", hhmm(x.at)), DIM),
                    s(format!("{} ", fit(&r.name, 16)), r.colour),
                    s(who, r.hue_of(&x.actor)),
                    s(format!(" {}", fit(&x.text, w.saturating_sub(used))), if x.kind == Kind::Behind { AMBER } else { FG }),
                ])
            })
            .collect(),
    );
}

/// The inbox's lines, and where the selected decision starts and ends.
fn inbox_lines(app: &App, w: usize) -> (Vec<Line<'static>>, usize, usize) {
    let all = app.decisions();
    let sel = app.inbox.min(all.len().saturating_sub(1));
    let (mut l, mut from, mut to) = (vec![], 0, 0);
    for (n, (i, a)) in all.iter().enumerate() {
        let r = &app.rooms[*i];
        if n > 0 {
            l.push(Line::from(s("─".repeat(w), SEL)));
        }
        if n == sel {
            from = l.len();
        }
        l.push(Line::from(vec![
            b(if n == sel { "› " } else { "  " }, LIME),
            b(format!("■ {}", r.name), r.colour),
            s(format!(" · {} · waiting {}", r.name_of(&a.actor), dur(app.now() - a.at)), DIM),
        ]));
        l.extend(room::decision(a, w.saturating_sub(2), (n == sel).then_some(app.other)).into_iter().map(|mut x| {
            x.spans.insert(0, Span::raw("  "));
            x
        }));
        if n == sel {
            l.last_mut().expect("has its keys").spans.extend([s("  o", LIME), s(" open room", FG)]);
            to = l.len();
        }
    }
    (l, from, to)
}

fn inbox(f: &mut Frame, app: &App, area: Rect) {
    let n = app.decisions().len();
    if n == 0 {
        let inner = pane(f, area, vec![b("needs you", HI), s(" · 0", DIM)], false);
        return lines(f, inner, vec![Line::from(s("Nothing is waiting on you in any room.", DIM))]);
    }
    let inner = pane(f, area, vec![b("▲ needs you", LIME), s(format!(" · {n} across rooms · tab next"), DIM)], true);
    let (l, from, to) = inbox_lines(app, inner.width as usize);
    // Scrolled just enough to show the selected decision whole.
    let skip = to.saturating_sub(inner.height as usize).min(from);
    lines(f, inner, l.into_iter().skip(skip).collect());
}
