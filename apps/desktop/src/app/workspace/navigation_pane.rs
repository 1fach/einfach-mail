//! The navigation pane's state: what it shows at the current width, and the full pane that opens
//! over a rail.

use einfach_mail_application::AccountProvider;
use gpui_kit::{App, Context, FocusHandle, KeyBinding, Window};

use crate::components::{NavigationChosen, NavigationPaneMode};

use super::Workspace;

mod render;

gpui_kit::actions!(navigation_pane, [CloseNavigationPane]);

const NAVIGATION_PANE_CONTEXT: &str = "NavigationPane";

pub(in crate::app) fn bind_navigation_pane_keys(cx: &mut App) {
    cx.bind_keys([KeyBinding::new(
        "escape",
        CloseNavigationPane,
        Some(NAVIGATION_PANE_CONTEXT),
    )]);
}

/// What the pane shows in one frame. The full pane over the content exists only beside a rail, so
/// an expanded pane never has an overlay.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum PanePresentation {
    Expanded,
    Rail,
    RailWithOverlay,
}

impl PanePresentation {
    pub(super) fn new(mode: NavigationPaneMode, overlay_requested: bool) -> Self {
        match (mode, overlay_requested) {
            (NavigationPaneMode::Expanded, _) => Self::Expanded,
            (NavigationPaneMode::Rail, false) => Self::Rail,
            (NavigationPaneMode::Rail, true) => Self::RailWithOverlay,
        }
    }
}

/// Where focus goes when the overlay closes.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FocusAfterClose {
    /// The user closed the pane or chose something in it, so focus returns to the toggle.
    Toggle,
    /// Focus already moved elsewhere, such as into a sheet the pane opened, and stays there.
    Elsewhere,
}

impl From<&NavigationChosen> for FocusAfterClose {
    fn from(chosen: &NavigationChosen) -> Self {
        match chosen {
            NavigationChosen::Selection => Self::Toggle,
            NavigationChosen::OpenedSheet => Self::Elsewhere,
        }
    }
}

/// The state behind the full pane that opens over a rail.
pub(super) struct PaneOverlayState {
    open: bool,
    /// Focus returns to the toggle on the next frame, because the toggle is only rendered once the
    /// overlay is gone.
    restore_toggle_focus: bool,
    /// The toggle that opens and closes the overlay. It sits in the rail, and in the overlay's
    /// header while the overlay is open.
    pub(super) toggle_focus: FocusHandle,
    /// The overlay itself. Focus leaving it closes it.
    pub(super) overlay_focus: FocusHandle,
    /// Whether focus has been inside the overlay since it opened. It is false for the first frame,
    /// where focus is still on the toggle in the rail.
    focus_entered: bool,
    /// The preview asked for the overlay before the window reached its final size.
    #[cfg(feature = "ui-preview")]
    preview_requested: bool,
}

impl PaneOverlayState {
    pub(super) fn new(cx: &mut App) -> Self {
        Self {
            open: false,
            restore_toggle_focus: false,
            toggle_focus: cx.focus_handle().tab_stop(true),
            overlay_focus: cx.focus_handle(),
            focus_entered: false,
            #[cfg(feature = "ui-preview")]
            preview_requested: false,
        }
    }

    /// Forgets the overlay without notifying, for a frame that no longer has a rail.
    pub(super) fn reset(&mut self) {
        self.open = false;
        self.focus_entered = false;
    }

    /// Asks for the overlay to open without moving focus, the next time the pane is a rail. The
    /// preview window is resized after its first frame, which would otherwise drop the request.
    #[cfg(feature = "ui-preview")]
    pub(super) fn request_open_for_preview(&mut self) {
        self.preview_requested = true;
    }

    #[cfg(feature = "ui-preview")]
    pub(super) fn open_for_preview_if_requested(&mut self, mode: NavigationPaneMode) {
        if mode == NavigationPaneMode::Rail && std::mem::take(&mut self.preview_requested) {
            self.open = true;
        }
    }

    pub(super) fn is_open(&self) -> bool {
        self.open
    }

    /// Returns whether the overlay is open and focus has moved out of it after being inside.
    ///
    /// GPUI offers one focus listener per window, which other components already use, so the
    /// workspace checks each frame instead of subscribing.
    pub(super) fn focus_left_overlay(&mut self, window: &Window, cx: &App) -> bool {
        if !self.open {
            return false;
        }
        if self.overlay_focus.contains_focused(window, cx) {
            self.focus_entered = true;
            return false;
        }
        self.focus_entered
    }

    /// Returns whether focus should move to the toggle now, and clears the request.
    pub(super) fn take_toggle_focus_request(&mut self) -> bool {
        std::mem::take(&mut self.restore_toggle_focus)
    }
}

impl<P: AccountProvider + 'static> Workspace<P> {
    fn open_navigation_overlay(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.navigation_pane.open = true;
        self.navigation_pane.toggle_focus.focus(window, cx);
        cx.notify();
    }

    /// Closes the overlay and puts focus where `focus` says.
    pub(super) fn close_navigation_overlay(
        &mut self,
        focus: FocusAfterClose,
        cx: &mut Context<Self>,
    ) {
        if !self.navigation_pane.open {
            return;
        }
        self.navigation_pane.reset();
        self.navigation_pane.restore_toggle_focus = focus == FocusAfterClose::Toggle;
        cx.notify();
    }

    fn toggle_navigation_overlay(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.navigation_pane.open {
            self.close_navigation_overlay(FocusAfterClose::Toggle, cx);
        } else {
            self.open_navigation_overlay(window, cx);
        }
    }
}
