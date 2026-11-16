use std::rc::Rc;

use gpui_kit::component::radio::RadioGroup;
use gpui_kit::component::{ActiveTheme as _, StyledExt as _};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{AnyElement, App, IntoElement, Role, Window, div, prelude::*};

use super::{
    AppearancePreference, AppearanceSettings, AppearanceSettingsNotice,
    NavigationSurfaceAppearance, SettingsSection,
};
use crate::components::{
    AppIcon, InfoBar, NavItem, Page, SettingsCard, StatusTone, keyboard_focus,
};

/// What a Settings page shows: the open section, the settings in effect, and the notice about
/// the last load or save.
pub(crate) struct SettingsViewState {
    section: SettingsSection,
    settings: AppearanceSettings,
    notice: Option<AppearanceSettingsNotice>,
}

impl SettingsViewState {
    pub(crate) fn new(
        section: SettingsSection,
        settings: AppearanceSettings,
        notice: Option<AppearanceSettingsNotice>,
    ) -> Self {
        Self {
            section,
            settings,
            notice,
        }
    }
}

/// Renders the open section's page. Each handler runs with the value the user picked.
pub(crate) fn render(
    state: SettingsViewState,
    window: &Window,
    on_appearance_change: impl Fn(AppearancePreference, &mut Window, &mut App) + 'static,
    on_navigation_surface_change: impl Fn(NavigationSurfaceAppearance, &mut Window, &mut App) + 'static,
) -> impl IntoElement {
    let section = state.section;
    let card = match section {
        SettingsSection::Appearance => {
            render_appearance_card(state.settings.appearance, window, on_appearance_change)
        }
        SettingsSection::Experimental => render_translucency_card(
            state.settings.navigation_surface,
            window,
            on_navigation_surface_change,
        ),
    };
    Page::new("settings-scroll-viewport", section.title())
        .description(section_description(section))
        .child(card)
        .when_some(state.notice, |page, notice| {
            page.child(
                InfoBar::status("settings-appearance-notice", notice.message())
                    .tone(notice_tone(notice)),
            )
        })
}

fn section_description(section: SettingsSection) -> &'static str {
    match section {
        SettingsSection::Appearance => "Choose how Einfach Mail displays its workspace.",
        SettingsSection::Experimental => {
            "Try features that are still in testing. They can change or go away in a later version."
        }
    }
}

/// The Settings sidebar: one item per available section, with `selected` marked as current.
///
/// `on_select` runs with the section the user picked by pointer or keyboard.
pub(crate) fn render_section_navigation(
    selected: SettingsSection,
    on_select: impl Fn(SettingsSection, &mut Window, &mut App) + 'static,
    cx: &App,
) -> AnyElement {
    let on_select = Rc::new(on_select);
    let sections = div()
        .id("settings-sections")
        .role(Role::Group)
        .aria_label("Settings sections")
        .w_full()
        .flex_1()
        .min_h_0()
        .flex()
        .flex_col()
        .gap_1()
        .px_2()
        .py_2()
        .child(
            div()
                .px_3()
                .text_xs()
                .font_semibold()
                .text_color(cx.theme().muted_foreground)
                .child("Settings"),
        )
        .children(SettingsSection::available().iter().map(|&section| {
            let on_select = Rc::clone(&on_select);
            NavItem::new(section.navigation_id(), section.title(), section.icon())
                .selected(section == selected)
                .on_click(move |_, window, cx| on_select(section, window, cx))
        }));
    #[cfg(test)]
    let sections = sections.test_support();
    sections.into_any_element()
}

fn notice_tone(notice: AppearanceSettingsNotice) -> StatusTone {
    match notice {
        AppearanceSettingsNotice::LoadFailed => StatusTone::Warning,
        AppearanceSettingsNotice::SaveFailed => StatusTone::Error,
    }
}

fn render_appearance_card(
    appearance: AppearancePreference,
    window: &Window,
    on_change: impl Fn(AppearancePreference, &mut Window, &mut App) + 'static,
) -> SettingsCard {
    let options = RadioGroup::horizontal("appearance-preference")
        .selected_index(Some(appearance.radio_index()))
        .children([
            keyboard_focus::radio("appearance-system", window).label("System"),
            keyboard_focus::radio("appearance-light", window).label("Light"),
            keyboard_focus::radio("appearance-dark", window).label("Dark"),
        ])
        .on_change(move |index, window, cx| {
            if let Some(appearance) = AppearancePreference::from_radio_index(*index) {
                on_change(appearance, window, cx);
            }
        });
    SettingsCard::new("settings-appearance-group", "Appearance")
        .icon(AppIcon::Appearance)
        .description("Follow the desktop theme or choose light or dark.")
        .trailing(options)
}

fn render_translucency_card(
    navigation_surface: NavigationSurfaceAppearance,
    window: &Window,
    on_change: impl Fn(NavigationSurfaceAppearance, &mut Window, &mut App) + 'static,
) -> SettingsCard {
    let switch = keyboard_focus::switch("settings-translucent-navigation", window)
        .accessibility_label(TRANSLUCENCY_TITLE)
        .checked(navigation_surface == NavigationSurfaceAppearance::Translucent)
        .on_change(move |translucent, window, cx| {
            let surface = if *translucent {
                NavigationSurfaceAppearance::Translucent
            } else {
                NavigationSurfaceAppearance::Opaque
            };
            on_change(surface, window, cx);
        });
    SettingsCard::new("settings-translucency-group", TRANSLUCENCY_TITLE)
        .icon(AppIcon::Experimental)
        .description(
            "Lets the desktop show through the navigation pane and rail. Mail, the reader and \
             Calendar stay opaque. On X11 without a compositor, the pane may look dark.",
        )
        .trailing(switch)
}

const TRANSLUCENCY_TITLE: &str = "Translucent navigation pane";
