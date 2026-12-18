//! Graphite and lime, the same as the web page's.
use std::sync::OnceLock;

use ratatui::style::Color;

use crate::pb::{MemberState, MessageKind, OutputStream, Role};

// One constant for each colour in design/theme.json, which the web page reads too.
mod token {
    include!(concat!(env!("OUT_DIR"), "/theme.rs"));
}
pub use token::{AMBER, BG, BLUE, FAINT, GREEN, LIME, ORANGE, RED, VIOLET};
pub use token::{BG_BAR as TABS, BG_DEEP as TERM, FG as HI, FG_2 as FG, LINE as SEL, LINE_STRONG as LINE, MUTED as DIM, PANEL as BAR};

/// Whether the terminal takes 24-bit colour. SSH often drops COLORTERM, so a
/// terminal known to support it counts too; the rest get the 256 palette.
fn truecolor() -> bool {
    static T: OnceLock<bool> = OnceLock::new();
    *T.get_or_init(|| {
        let var = |k| std::env::var(k).unwrap_or_default();
        matches!(var("COLORTERM").as_str(), "truecolor" | "24bit")
            || ["ghostty", "kitty", "wezterm", "alacritty", "direct"].iter().any(|t| var("TERM").contains(t))
    })
}

pub fn c(rgb: u32) -> Color {
    let (r, g, b) = ((rgb >> 16) as u8, (rgb >> 8) as u8, rgb as u8);
    if truecolor() { Color::Rgb(r, g, b) } else { Color::Indexed(to_256(r, g, b)) }
}

fn to_256(r: u8, g: u8, b: u8) -> u8 {
    let (lo, hi) = (r.min(g).min(b), r.max(g).max(b));
    if hi - lo < 20 {
        // The 24-step grey ramp keeps the dark panels apart; the cube can't.
        return 232 + ((hi as u16).saturating_sub(8) / 10).min(23) as u8;
    }
    let q = |v: u8| {
        if v < 48 {
            0
        } else if v < 115 {
            1
        } else {
            (v - 35) / 40
        }
    };
    16 + 36 * q(r) + 6 * q(g) + q(b)
}

/// "#RRGGBB" from a room's settings.
pub fn hex(s: &str) -> u32 {
    u32::from_str_radix(s.trim_start_matches('#'), 16).unwrap_or(0x9BA1AB)
}

pub fn hue(r: Role) -> u32 {
    match r {
        Role::Director => VIOLET,
        Role::TechLead => ORANGE,
        Role::Engineer => GREEN,
        Role::Reviewer => token::PINK,
        Role::Subagent => token::MINT,
        Role::Person => HI,
        Role::Unspecified => DIM,
    }
}

pub fn state_name(s: MemberState) -> &'static str {
    match s {
        MemberState::Thinking => "thinking",
        MemberState::Working => "working",
        MemberState::WaitingOnYou => "waiting on you",
        MemberState::Paused => "paused",
        _ => "idle",
    }
}

pub fn output(s: OutputStream) -> u32 {
    match s {
        OutputStream::Stderr => RED,
        OutputStream::Narration => GREEN,
        _ => FG,
    }
}

/// The composer's three kinds, as on the web.
pub const MODES: [(MessageKind, &str, &str); 3] = [
    (MessageKind::Ask, "ask", "a question or chat; the Director answers unless you @mention someone"),
    (MessageKind::Queue, "queue", "new work for the Queue; the Director replies with its place in line"),
    (MessageKind::Steer, "steer", "about the active task; taken at the next safe point"),
];

#[cfg(test)]
mod tests {
    #[test]
    fn the_256_palette_keeps_panels_apart() {
        let dark = [super::BG, super::BAR, super::SEL, super::LINE].map(|v| super::to_256((v >> 16) as u8, (v >> 8) as u8, v as u8));
        assert!(dark.windows(2).all(|w| w[0] < w[1]), "{dark:?}");
        assert_eq!(super::to_256(0xD4, 0xFF, 0x3F), 191);
    }
}
