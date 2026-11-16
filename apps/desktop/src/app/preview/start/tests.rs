use super::{PreviewDestination, PreviewStart, PreviewStartValues, PreviewWindowSize};
use crate::features::{AppearancePreference, AppearanceSettings, NavigationSurfaceAppearance};

fn parse_destination(value: &str) -> std::io::Result<PreviewStart> {
    PreviewStart::parse(PreviewStartValues {
        destination: Some(value),
        ..PreviewStartValues::default()
    })
}

fn parse_appearance(value: &str) -> std::io::Result<PreviewStart> {
    PreviewStart::parse(PreviewStartValues {
        appearance: Some(value),
        ..PreviewStartValues::default()
    })
}

fn parse_navigation_surface(value: &str) -> std::io::Result<PreviewStart> {
    PreviewStart::parse(PreviewStartValues {
        navigation_surface: Some(value),
        ..PreviewStartValues::default()
    })
}

fn parse_window_size(value: &str) -> std::io::Result<PreviewStart> {
    PreviewStart::parse(PreviewStartValues {
        window_size: Some(value),
        ..PreviewStartValues::default()
    })
}

#[test]
fn omitted_choices_keep_the_default_preview() {
    assert_eq!(
        PreviewStart::parse(PreviewStartValues::default()).expect("defaults are valid"),
        PreviewStart {
            destination: PreviewDestination::Accounts,
            appearance_settings: AppearanceSettings {
                appearance: AppearancePreference::System,
                navigation_surface: NavigationSurfaceAppearance::Opaque,
            },
            window_size: None,
        }
    );
}

#[test]
fn every_documented_choice_parses() {
    for (value, destination) in [
        ("accounts", PreviewDestination::Accounts),
        ("mail", PreviewDestination::Mail),
        ("mail-reader", PreviewDestination::MailReader),
        ("calendar", PreviewDestination::Calendar),
        ("settings", PreviewDestination::Settings),
        (
            "settings-experimental",
            PreviewDestination::SettingsExperimental,
        ),
        ("mail-navigation", PreviewDestination::MailNavigation),
        (
            "calendar-navigation",
            PreviewDestination::CalendarNavigation,
        ),
    ] {
        assert_eq!(
            parse_destination(value)
                .expect("documented destination is valid")
                .destination,
            destination
        );
    }
    assert_eq!(
        PreviewStart::parse(PreviewStartValues {
            appearance: Some("dark"),
            navigation_surface: Some("translucent"),
            window_size: Some("900x700"),
            ..PreviewStartValues::default()
        })
        .expect("choices are valid"),
        PreviewStart {
            destination: PreviewDestination::Accounts,
            appearance_settings: AppearanceSettings {
                appearance: AppearancePreference::Dark,
                navigation_surface: NavigationSurfaceAppearance::Translucent,
            },
            window_size: Some(PreviewWindowSize {
                width: 900,
                height: 700,
            }),
        }
    );
    assert_eq!(
        parse_appearance("light")
            .expect("light is valid")
            .appearance_settings
            .appearance,
        AppearancePreference::Light
    );
    assert_eq!(
        parse_navigation_surface("opaque")
            .expect("opaque is valid")
            .appearance_settings
            .navigation_surface,
        NavigationSurfaceAppearance::Opaque
    );
}

#[test]
fn unknown_choices_name_the_variable_and_the_accepted_values() {
    for (result, variable) in [
        (
            parse_destination("inbox"),
            "EINFACH_MAIL_UI_PREVIEW_DESTINATION",
        ),
        (parse_destination(""), "EINFACH_MAIL_UI_PREVIEW_DESTINATION"),
        (
            parse_appearance("system"),
            "EINFACH_MAIL_UI_PREVIEW_APPEARANCE",
        ),
        (
            parse_appearance("Dark"),
            "EINFACH_MAIL_UI_PREVIEW_APPEARANCE",
        ),
        (
            parse_navigation_surface("1"),
            "EINFACH_MAIL_UI_PREVIEW_NAVIGATION_SURFACE",
        ),
        (
            parse_navigation_surface("Translucent"),
            "EINFACH_MAIL_UI_PREVIEW_NAVIGATION_SURFACE",
        ),
    ] {
        let error = result.expect_err("unknown preview choice is rejected");
        assert!(
            error.to_string().contains(variable),
            "{error} names {variable}"
        );
    }
}

#[test]
fn window_sizes_need_two_positive_bounded_edges() {
    for value in [
        "",
        "900",
        "x700",
        "900x",
        "0x700",
        "900x0",
        "-900x700",
        "900X700",
        "900x700x1",
        "9e2x700",
        "16385x700",
        " 900x700",
    ] {
        let error = parse_window_size(value).expect_err("malformed window size is rejected");
        assert!(
            error
                .to_string()
                .contains("EINFACH_MAIL_UI_PREVIEW_WINDOW_SIZE"),
            "{value:?} is rejected with the variable name"
        );
    }
    assert_eq!(
        parse_window_size("16384x1")
            .expect("edge limits are inclusive")
            .window_size,
        Some(PreviewWindowSize {
            width: 16_384,
            height: 1,
        })
    );
}
