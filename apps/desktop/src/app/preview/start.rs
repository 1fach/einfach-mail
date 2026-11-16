//! Startup choices for the developer-only UI preview.

use std::io;

use crate::features::{AppearancePreference, AppearanceSettings, NavigationSurfaceAppearance};

/// Environment variable that picks the view the preview opens on.
pub(crate) const DESTINATION_ENV: &str = "EINFACH_MAIL_UI_PREVIEW_DESTINATION";
/// Environment variable that picks the preview's saved appearance.
pub(crate) const APPEARANCE_ENV: &str = "EINFACH_MAIL_UI_PREVIEW_APPEARANCE";
/// Environment variable that picks the preview's saved navigation pane surface.
pub(crate) const NAVIGATION_SURFACE_ENV: &str = "EINFACH_MAIL_UI_PREVIEW_NAVIGATION_SURFACE";
/// Environment variable that picks the preview window size as `WIDTHxHEIGHT`.
pub(crate) const WINDOW_SIZE_ENV: &str = "EINFACH_MAIL_UI_PREVIEW_WINDOW_SIZE";

const MAX_WINDOW_EDGE: u32 = 16_384;

/// A view the preview can open on.
#[derive(Clone, Copy, Debug, Default, Eq, PartialEq)]
pub(crate) enum PreviewDestination {
    #[default]
    Accounts,
    Mail,
    /// Mail with the first synthetic message open in the reader.
    MailReader,
    Calendar,
    /// Settings on its Appearance section.
    Settings,
    /// Settings on its Experimental section.
    SettingsExperimental,
    /// Mail with the full navigation pane open over the content, which a narrow window needs.
    MailNavigation,
    /// Calendar with the full navigation pane open over the content.
    CalendarNavigation,
}

/// Window size in logical pixels.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(crate) struct PreviewWindowSize {
    pub(crate) width: u32,
    pub(crate) height: u32,
}

/// The raw value of each preview environment variable. `None` means the variable is unset.
#[derive(Clone, Copy, Debug, Default)]
pub(crate) struct PreviewStartValues<'env> {
    pub(crate) destination: Option<&'env str>,
    pub(crate) appearance: Option<&'env str>,
    pub(crate) navigation_surface: Option<&'env str>,
    pub(crate) window_size: Option<&'env str>,
}

/// Validated startup choices for one preview run.
#[derive(Clone, Copy, Debug, Default, Eq, PartialEq)]
pub(crate) struct PreviewStart {
    pub(crate) destination: PreviewDestination,
    /// The settings the preview saves before it opens. An unset variable keeps its default: the
    /// system appearance and the opaque navigation pane.
    pub(crate) appearance_settings: AppearanceSettings,
    /// `None` keeps the platform's default window size.
    pub(crate) window_size: Option<PreviewWindowSize>,
}

impl PreviewStart {
    pub(crate) fn parse(values: PreviewStartValues<'_>) -> io::Result<Self> {
        let defaults = AppearanceSettings::default();
        Ok(Self {
            destination: values
                .destination
                .map(parse_destination)
                .transpose()?
                .unwrap_or_default(),
            appearance_settings: AppearanceSettings {
                appearance: values
                    .appearance
                    .map(parse_appearance)
                    .transpose()?
                    .unwrap_or(defaults.appearance),
                navigation_surface: values
                    .navigation_surface
                    .map(parse_navigation_surface)
                    .transpose()?
                    .unwrap_or(defaults.navigation_surface),
            },
            window_size: values.window_size.map(parse_window_size).transpose()?,
        })
    }
}

fn parse_destination(value: &str) -> io::Result<PreviewDestination> {
    match value {
        "accounts" => Ok(PreviewDestination::Accounts),
        "mail" => Ok(PreviewDestination::Mail),
        "mail-reader" => Ok(PreviewDestination::MailReader),
        "calendar" => Ok(PreviewDestination::Calendar),
        "settings" => Ok(PreviewDestination::Settings),
        "settings-experimental" => Ok(PreviewDestination::SettingsExperimental),
        "mail-navigation" => Ok(PreviewDestination::MailNavigation),
        "calendar-navigation" => Ok(PreviewDestination::CalendarNavigation),
        _ => Err(invalid_value(
            DESTINATION_ENV,
            value,
            "accounts, mail, mail-reader, calendar, settings, settings-experimental, mail-navigation, \
             or calendar-navigation",
        )),
    }
}

fn parse_appearance(value: &str) -> io::Result<AppearancePreference> {
    match value {
        "light" => Ok(AppearancePreference::Light),
        "dark" => Ok(AppearancePreference::Dark),
        _ => Err(invalid_value(APPEARANCE_ENV, value, "light or dark")),
    }
}

fn parse_navigation_surface(value: &str) -> io::Result<NavigationSurfaceAppearance> {
    match value {
        "opaque" => Ok(NavigationSurfaceAppearance::Opaque),
        "translucent" => Ok(NavigationSurfaceAppearance::Translucent),
        _ => Err(invalid_value(
            NAVIGATION_SURFACE_ENV,
            value,
            "opaque or translucent",
        )),
    }
}

fn parse_window_size(value: &str) -> io::Result<PreviewWindowSize> {
    let expected = "WIDTHxHEIGHT with each edge from 1 to 16384";
    let (width, height) = value
        .split_once('x')
        .ok_or_else(|| invalid_value(WINDOW_SIZE_ENV, value, expected))?;
    let edge = |text: &str| {
        text.parse::<u32>()
            .ok()
            .filter(|edge| (1..=MAX_WINDOW_EDGE).contains(edge))
            .ok_or_else(|| invalid_value(WINDOW_SIZE_ENV, value, expected))
    };
    Ok(PreviewWindowSize {
        width: edge(width)?,
        height: edge(height)?,
    })
}

fn invalid_value(variable: &str, value: &str, expected: &str) -> io::Error {
    io::Error::new(
        io::ErrorKind::InvalidInput,
        format!("unsupported {variable} value {value:?}; use {expected}"),
    )
}

#[cfg(test)]
mod tests;
