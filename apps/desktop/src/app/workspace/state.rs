use gpui_kit::base::Root;
use gpui_kit::{
    App, Background, Styled as _, Window, WindowBackgroundAppearance, transparent_black,
};

use crate::components::AppIcon;
use crate::features::{
    CalendarNavigation, CalendarView, MailFolderNavigation, MailView, NavigationSurfaceAppearance,
    SettingsSection,
};

#[derive(Clone, Copy, Eq, PartialEq)]
pub(super) enum OpeningContent {
    Mail,
    Calendar,
}

#[derive(Clone, Copy, Eq, PartialEq)]
pub(super) enum WorkspaceSection {
    Mail,
    Calendar,
    Accounts,
    Settings,
}

impl NavigationSurfaceAppearance {
    pub(super) fn navigation_background(self, sidebar: Background) -> Background {
        match self {
            Self::Opaque => sidebar,
            Self::Translucent => sidebar.opacity(NAVIGATION_SURFACE_OPACITY),
        }
    }

    /// Sets the window root's own background for this appearance.
    ///
    /// The root paints the theme background under the whole window by default, so the
    /// translucent appearance clears it and leaves each content region to paint its own. The
    /// opaque appearance removes the override, which restores the theme background.
    pub(crate) fn apply_to_root(self, root: &mut Root) {
        root.style().background = match self {
            Self::Opaque => None,
            Self::Translucent => Some(transparent_black().into()),
        };
    }

    /// Applies this appearance to an open window: its platform background and its root surface.
    ///
    /// The root is left alone when the window's root view is not a GPUI Kit [`Root`], as in
    /// headless tests that open the workspace directly.
    pub(crate) fn apply_to_window(self, window: &mut Window, cx: &mut App) {
        window.set_background_appearance(self.window_background());
        if let Some(root) = window.root::<Root>().flatten() {
            root.update(cx, |root, cx| {
                self.apply_to_root(root);
                cx.notify();
            });
        }
    }

    pub(crate) fn window_background(self) -> WindowBackgroundAppearance {
        match self {
            Self::Opaque => WindowBackgroundAppearance::Opaque,
            Self::Translucent => WindowBackgroundAppearance::Blurred,
        }
    }
}

pub(super) const NAVIGATION_SURFACE_OPACITY: f32 = 0.88;

impl WorkspaceSection {
    pub(super) fn navigation_identity(self) -> (&'static str, &'static str, AppIcon) {
        match self {
            Self::Mail => ("nav-mail", "Mail", AppIcon::Mail),
            Self::Calendar => ("nav-calendar", "Calendar", AppIcon::Calendar),
            Self::Accounts => ("nav-accounts", "Accounts", AppIcon::Accounts),
            Self::Settings => ("nav-settings", "Settings", AppIcon::Settings),
        }
    }
}

pub(super) enum WorkspaceContent {
    Accounts,
    Settings(SettingsSection),
    Opening(OpeningContent),
    Mail {
        view: gpui_kit::Entity<MailView>,
        folder_navigation: gpui_kit::Entity<MailFolderNavigation>,
        subscription: gpui_kit::Subscription,
    },
    Calendar {
        view: gpui_kit::Entity<CalendarView>,
        navigation: gpui_kit::Entity<CalendarNavigation>,
        subscription: gpui_kit::Subscription,
    },
}

impl WorkspaceContent {
    pub(super) fn opening_kind(&self) -> Option<OpeningContent> {
        match self {
            Self::Opening(opening) => Some(*opening),
            Self::Accounts | Self::Settings(_) | Self::Mail { .. } | Self::Calendar { .. } => None,
        }
    }

    pub(super) fn selected_section(&self) -> WorkspaceSection {
        match self {
            Self::Mail { .. } => WorkspaceSection::Mail,
            Self::Calendar { .. } => WorkspaceSection::Calendar,
            Self::Settings(_) => WorkspaceSection::Settings,
            Self::Opening(OpeningContent::Mail) => WorkspaceSection::Mail,
            Self::Opening(OpeningContent::Calendar) => WorkspaceSection::Calendar,
            Self::Accounts => WorkspaceSection::Accounts,
        }
    }
}
