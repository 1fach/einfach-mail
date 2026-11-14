//! Dimensions the application shell shares with the features it hosts.

use gpui_kit::{Pixels, Rems, rems};

/// The width of the full navigation pane.
const EXPANDED_PANE_WIDTH: Rems = rems(16.);
/// The width of the icon rail: one 2.25rem navigation item between 0.5rem of padding on each side.
const RAIL_WIDTH: Rems = rems(3.25);
/// The narrowest window that shows the expanded pane. It equals the pane plus Mail's default list
/// width, minimum reader width and split handle reserve, so the pane never forces Mail into a
/// single column that the rail would have kept in two.
const EXPANDED_PANE_MINIMUM_WINDOW_WIDTH: Rems = rems(69.);

/// How the navigation pane shows itself in the current window.
///
/// The pane, Mail and Calendar all read the mode from one window width, so the pane and the
/// content beside it never disagree about how much room each has.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(crate) enum NavigationPaneMode {
    /// The full pane sits beside the content.
    Expanded,
    /// An icon rail sits beside the content. The full pane opens over the content on request.
    Rail,
}

/// Emitted by an entity inside the navigation pane when the user picks something there, such as a
/// folder or a day. The workspace closes a pane that opened over the content.
pub(crate) struct NavigationChosen;

impl NavigationPaneMode {
    /// The mode for a window `window_width` wide.
    pub(crate) fn for_window_width(window_width: Pixels, rem_size: Pixels) -> Self {
        if window_width >= EXPANDED_PANE_MINIMUM_WINDOW_WIDTH.to_pixels(rem_size) {
            Self::Expanded
        } else {
            Self::Rail
        }
    }

    /// The width the pane takes from the window. The full pane that opens over a rail takes none.
    pub(crate) fn width(self) -> Rems {
        match self {
            Self::Expanded => EXPANDED_PANE_WIDTH,
            Self::Rail => RAIL_WIDTH,
        }
    }

    /// The width beside the pane in a window `window_width` wide.
    pub(crate) fn content_width(window_width: Pixels, rem_size: Pixels) -> Pixels {
        let pane = Self::for_window_width(window_width, rem_size).width();
        window_width - pane.to_pixels(rem_size)
    }
}

#[cfg(test)]
mod tests;
