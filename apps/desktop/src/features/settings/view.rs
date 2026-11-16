use gpui_kit::component::radio::RadioGroup;
use gpui_kit::{App, IntoElement, Window, prelude::*};

use super::{AppearancePreference, AppearanceSettingsNotice};
use crate::components::{AppIcon, InfoBar, Page, SettingsCard, StatusTone, keyboard_focus};

pub(crate) struct SettingsViewState {
    appearance: AppearancePreference,
    notice: Option<AppearanceSettingsNotice>,
}

impl SettingsViewState {
    pub(crate) fn new(
        appearance: AppearancePreference,
        notice: Option<AppearanceSettingsNotice>,
    ) -> Self {
        Self { appearance, notice }
    }
}

pub(crate) fn render(
    state: SettingsViewState,
    window: &Window,
    on_change: impl Fn(&usize, &mut Window, &mut App) + 'static,
) -> impl IntoElement {
    let appearance = SettingsCard::new("settings-appearance-group", "Appearance")
        .icon(AppIcon::Appearance)
        .description("Follow the desktop theme or choose light or dark.")
        .trailing(render_appearance_options(
            state.appearance,
            window,
            on_change,
        ));
    Page::new("settings-scroll-viewport", "Settings")
        .description("Choose how Einfach Mail displays its workspace.")
        .child(appearance)
        .when_some(state.notice, |page, notice| {
            page.child(
                InfoBar::status("settings-appearance-notice", notice.message())
                    .tone(notice_tone(notice)),
            )
        })
}

fn notice_tone(notice: AppearanceSettingsNotice) -> StatusTone {
    match notice {
        AppearanceSettingsNotice::LoadFailed => StatusTone::Warning,
        AppearanceSettingsNotice::SaveFailed => StatusTone::Error,
    }
}

fn render_appearance_options(
    appearance: AppearancePreference,
    window: &Window,
    on_change: impl Fn(&usize, &mut Window, &mut App) + 'static,
) -> impl IntoElement {
    RadioGroup::horizontal("appearance-preference")
        .selected_index(Some(appearance.radio_index()))
        .children([
            keyboard_focus::radio("appearance-system", window).label("System"),
            keyboard_focus::radio("appearance-light", window).label("Light"),
            keyboard_focus::radio("appearance-dark", window).label("Dark"),
        ])
        .on_change(on_change)
}
