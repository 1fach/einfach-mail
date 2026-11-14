//! Dimensions the application shell shares with the features it hosts.

use gpui_kit::component::WindowExt as _;
use gpui_kit::{App, Pixels, Rems, Window, rems};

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

/// Emitted by an entity inside the navigation pane when the user picks something there. The
/// workspace closes a pane that opened over the content, and the variant says where focus goes.
pub(crate) enum NavigationChosen {
    /// A folder or a day. Focus returns to the toggle that opened the pane.
    Selection,
    /// An action that opened a sheet, which now holds focus.
    OpenedSheet,
}

impl NavigationChosen {
    /// The choice after an action that may have opened a sheet. An action that was unavailable
    /// opens none, so focus still returns to the toggle.
    pub(crate) fn after_action(window: &mut Window, cx: &mut App) -> Self {
        if window.has_active_sheet(cx) {
            Self::OpenedSheet
        } else {
            Self::Selection
        }
    }
}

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
