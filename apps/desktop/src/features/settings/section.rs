use crate::components::AppIcon;

/// A page of Settings, chosen from the Settings sidebar in the navigation pane.
#[derive(Clone, Copy, Debug, Default, Eq, PartialEq)]
pub(crate) enum SettingsSection {
    #[default]
    Appearance,
    Experimental,
}

impl SettingsSection {
    /// The sections with working settings on this platform, in sidebar order.
    ///
    /// Experimental holds only the translucent navigation pane, which the app offers on Linux
    /// alone, so other platforms list Appearance only.
    pub(crate) fn available() -> &'static [Self] {
        if cfg!(target_os = "linux") {
            &[Self::Appearance, Self::Experimental]
        } else {
            &[Self::Appearance]
        }
    }

    /// The sidebar item's element id, which is also its test selector.
    pub(crate) fn navigation_id(self) -> &'static str {
        match self {
            Self::Appearance => "settings-section-appearance",
            Self::Experimental => "settings-section-experimental",
        }
    }

    /// The name in the sidebar and the page title.
    pub(crate) fn title(self) -> &'static str {
        match self {
            Self::Appearance => "Appearance",
            Self::Experimental => "Experimental",
        }
    }

    pub(crate) fn icon(self) -> AppIcon {
        match self {
            Self::Appearance => AppIcon::Appearance,
            Self::Experimental => AppIcon::Experimental,
        }
    }
}
