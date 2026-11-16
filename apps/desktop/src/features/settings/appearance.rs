use std::{
    fs::{self, File, OpenOptions},
    io::{self, Read, Write},
    path::PathBuf,
};

use gpui_kit::{WindowAppearance, component::ThemeMode};
use serde::{Deserialize, Serialize};
use tempfile::NamedTempFile;
#[cfg(not(feature = "ui-preview"))]
use xdg::BaseDirectories;

#[cfg(not(feature = "ui-preview"))]
const SETTINGS_FILE: &str = "preferences.json";
const MAX_SETTINGS_BYTES: usize = 1024;

#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum AppearancePreference {
    #[default]
    System,
    Light,
    Dark,
}

impl AppearancePreference {
    pub(crate) fn theme_mode(self, system_appearance: WindowAppearance) -> ThemeMode {
        match self {
            Self::System => system_appearance.into(),
            Self::Light => ThemeMode::Light,
            Self::Dark => ThemeMode::Dark,
        }
    }

    pub(crate) fn radio_index(self) -> usize {
        match self {
            Self::System => 0,
            Self::Light => 1,
            Self::Dark => 2,
        }
    }

    pub(crate) fn from_radio_index(index: usize) -> Option<Self> {
        match index {
            0 => Some(Self::System),
            1 => Some(Self::Light),
            2 => Some(Self::Dark),
            _ => None,
        }
    }
}

/// How the navigation pane and rail paint their surface.
///
/// `Translucent` is the experimental setting that lets the desktop show through the pane. The
/// content panes stay opaque in both.
#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum NavigationSurfaceAppearance {
    #[default]
    Opaque,
    Translucent,
}

/// The app-wide appearance settings saved in the XDG config file.
///
/// A file written before `navigation_surface` existed loads with the opaque pane.
#[derive(Clone, Copy, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
pub(crate) struct AppearanceSettings {
    pub(crate) appearance: AppearancePreference,
    #[serde(default)]
    pub(crate) navigation_surface: NavigationSurfaceAppearance,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(crate) enum AppearanceSettingsNotice {
    LoadFailed,
    SaveFailed,
}

impl AppearanceSettingsNotice {
    pub(crate) fn message(self) -> &'static str {
        match self {
            Self::LoadFailed => {
                "The saved appearance settings could not be read. System appearance and an opaque navigation pane are active."
            }
            Self::SaveFailed => {
                "The setting changed for this session, but Einfach Mail could not save it."
            }
        }
    }
}

#[derive(Clone)]
pub(crate) struct AppearanceSettingsStore {
    path: PathBuf,
}

impl AppearanceSettingsStore {
    #[cfg(not(feature = "ui-preview"))]
    pub(crate) fn new() -> io::Result<Self> {
        let path = BaseDirectories::with_prefix("einfach-mail")
            .get_config_file(SETTINGS_FILE)
            .ok_or_else(|| io::Error::other("could not resolve the XDG config file path"))?;
        Ok(Self { path })
    }

    /// Reads the saved settings. A missing file gives the defaults and creates no file.
    pub(crate) fn load(&self) -> io::Result<AppearanceSettings> {
        let file = match File::open(&self.path) {
            Ok(file) => file,
            Err(error) if error.kind() == io::ErrorKind::NotFound => {
                return Ok(AppearanceSettings::default());
            }
            Err(error) => return Err(error),
        };

        let mut bytes = Vec::new();
        Read::take(file, (MAX_SETTINGS_BYTES + 1) as u64).read_to_end(&mut bytes)?;
        if bytes.len() > MAX_SETTINGS_BYTES {
            return Err(invalid_settings_file());
        }

        serde_json::from_slice(&bytes)
            .map_err(|error| io::Error::new(io::ErrorKind::InvalidData, error))
    }

    pub(crate) fn save(&self, settings: AppearanceSettings) -> io::Result<()> {
        let bytes = serde_json::to_vec_pretty(&settings).map_err(io::Error::other)?;
        let parent = self
            .path
            .parent()
            .ok_or_else(|| io::Error::other("the XDG config file has no parent directory"))?;

        fs::create_dir_all(parent)?;
        let mut temporary = NamedTempFile::new_in(parent)?;
        temporary.write_all(&bytes)?;
        temporary.as_file().sync_all()?;
        temporary.persist(&self.path).map_err(|error| error.error)?;
        sync_directory(parent)
    }

    #[cfg(any(test, feature = "ui-preview"))]
    pub(crate) fn at_path(path: PathBuf) -> Self {
        Self { path }
    }
}

/// The settings in effect, the store that saves changes, and the notice about the last load or
/// save.
#[cfg_attr(test, derive(Default))]
pub(crate) struct AppearanceSettingsState {
    settings: AppearanceSettings,
    store: Option<AppearanceSettingsStore>,
    notice: Option<AppearanceSettingsNotice>,
}

impl AppearanceSettingsState {
    /// Loads the saved settings. A store that could not be opened or a file that could not be
    /// read gives the defaults and [`AppearanceSettingsNotice::LoadFailed`]. The file stays as it
    /// is until the next change saves over it.
    pub(crate) fn load(store: io::Result<AppearanceSettingsStore>) -> Self {
        let Ok(store) = store else {
            return Self {
                settings: AppearanceSettings::default(),
                store: None,
                notice: Some(AppearanceSettingsNotice::LoadFailed),
            };
        };
        let (settings, notice) = match store.load() {
            Ok(settings) => (settings, None),
            Err(_) => (
                AppearanceSettings::default(),
                Some(AppearanceSettingsNotice::LoadFailed),
            ),
        };
        Self {
            settings,
            store: Some(store),
            notice,
        }
    }

    pub(crate) fn settings(&self) -> AppearanceSettings {
        self.settings
    }

    pub(crate) fn notice(&self) -> Option<AppearanceSettingsNotice> {
        self.notice
    }

    /// Makes `settings` current and saves them. A failed save keeps them for this session and
    /// sets [`AppearanceSettingsNotice::SaveFailed`]. Returns false, and saves nothing, when
    /// `settings` are already current and no notice is showing.
    pub(crate) fn change(&mut self, settings: AppearanceSettings) -> bool {
        if self.settings == settings && self.notice.is_none() {
            return false;
        }
        self.settings = settings;
        self.notice = match &self.store {
            Some(store) if store.save(settings).is_ok() => None,
            Some(_) | None => Some(AppearanceSettingsNotice::SaveFailed),
        };
        true
    }
}

fn invalid_settings_file() -> io::Error {
    io::Error::new(
        io::ErrorKind::InvalidData,
        "appearance settings file exceeds the supported size",
    )
}

fn sync_directory(path: &std::path::Path) -> io::Result<()> {
    OpenOptions::new().read(true).open(path)?.sync_all()
}

#[cfg(test)]
mod tests {
    use std::fs;

    use gpui_kit::{WindowAppearance, component::ThemeMode};
    use tempfile::tempdir;

    use super::{
        AppearancePreference, AppearanceSettings, AppearanceSettingsNotice,
        AppearanceSettingsState, AppearanceSettingsStore, MAX_SETTINGS_BYTES,
        NavigationSurfaceAppearance,
    };

    fn dark_translucent() -> AppearanceSettings {
        AppearanceSettings {
            appearance: AppearancePreference::Dark,
            navigation_surface: NavigationSurfaceAppearance::Translucent,
        }
    }

    #[test]
    fn missing_settings_default_to_system_and_an_opaque_pane_without_creating_a_file() {
        let directory = tempdir().expect("temporary directory is created");
        let path = directory.path().join("preferences.json");
        let store = AppearanceSettingsStore::at_path(path.clone());

        assert_eq!(
            store.load().expect("missing settings use the default"),
            AppearanceSettings {
                appearance: AppearancePreference::System,
                navigation_surface: NavigationSurfaceAppearance::Opaque,
            }
        );
        assert!(!path.exists());
    }

    #[test]
    fn saves_and_loads_every_appearance_and_navigation_surface() {
        let directory = tempdir().expect("temporary directory is created");
        let store = AppearanceSettingsStore::at_path(directory.path().join("preferences.json"));

        for appearance in [
            AppearancePreference::System,
            AppearancePreference::Light,
            AppearancePreference::Dark,
        ] {
            for navigation_surface in [
                NavigationSurfaceAppearance::Opaque,
                NavigationSurfaceAppearance::Translucent,
            ] {
                let settings = AppearanceSettings {
                    appearance,
                    navigation_surface,
                };
                store.save(settings).expect("settings are saved");
                assert_eq!(store.load().expect("saved settings are loaded"), settings);
            }
        }
    }

    #[test]
    fn a_file_without_the_navigation_surface_keeps_its_appearance_and_an_opaque_pane() {
        let directory = tempdir().expect("temporary directory is created");
        let path = directory.path().join("preferences.json");
        fs::write(&path, br#"{"appearance":"dark"}"#).expect("older settings fixture is written");

        assert_eq!(
            AppearanceSettingsStore::at_path(path)
                .load()
                .expect("settings written before translucency load"),
            AppearanceSettings {
                appearance: AppearancePreference::Dark,
                navigation_surface: NavigationSurfaceAppearance::Opaque,
            }
        );
    }

    #[test]
    fn invalid_settings_are_reported_without_replacing_the_file() {
        let directory = tempdir().expect("temporary directory is created");
        for contents in [
            b"not json".as_slice(),
            br#"{"appearance":"dark","navigation_surface":"blurred"}"#,
            br#"{"appearance":"dark","navigation_surface":true}"#,
        ] {
            let path = directory.path().join("preferences.json");
            fs::write(&path, contents).expect("invalid config fixture is written");
            let store = AppearanceSettingsStore::at_path(path.clone());

            let error = store.load().expect_err("invalid settings are rejected");

            assert_eq!(error.kind(), std::io::ErrorKind::InvalidData);
            assert_eq!(
                fs::read(path).expect("invalid config remains available for recovery"),
                contents
            );
        }
    }

    #[test]
    fn unreadable_settings_load_as_the_defaults_with_a_notice() {
        let directory = tempdir().expect("temporary directory is created");
        let path = directory.path().join("preferences.json");
        fs::write(
            &path,
            br#"{"appearance":"dark","navigation_surface":"blurred"}"#,
        )
        .expect("corrupt translucency fixture is written");

        for state in [
            AppearanceSettingsState::load(Ok(AppearanceSettingsStore::at_path(path))),
            AppearanceSettingsState::load(Err(std::io::Error::other("no config directory"))),
        ] {
            assert_eq!(state.settings(), AppearanceSettings::default());
            assert_eq!(
                state.settings().navigation_surface,
                NavigationSurfaceAppearance::Opaque
            );
            assert_eq!(state.notice(), Some(AppearanceSettingsNotice::LoadFailed));
        }
    }

    #[test]
    fn a_change_is_saved_and_an_unchanged_value_is_not() {
        let directory = tempdir().expect("temporary directory is created");
        let path = directory.path().join("preferences.json");
        let mut state =
            AppearanceSettingsState::load(Ok(AppearanceSettingsStore::at_path(path.clone())));

        assert!(!state.change(AppearanceSettings::default()));
        assert!(!path.exists(), "an unchanged value writes no file");

        assert!(state.change(dark_translucent()));
        assert_eq!(state.settings(), dark_translucent());
        assert_eq!(state.notice(), None);
        assert_eq!(
            AppearanceSettingsStore::at_path(path)
                .load()
                .expect("the change was saved"),
            dark_translucent()
        );
    }

    #[test]
    fn a_failed_save_keeps_the_change_for_the_session() {
        let mut state =
            AppearanceSettingsState::load(Err(std::io::Error::other("no config directory")));

        assert!(state.change(dark_translucent()));

        assert_eq!(state.settings(), dark_translucent());
        assert_eq!(state.notice(), Some(AppearanceSettingsNotice::SaveFailed));
    }

    #[test]
    fn settings_limit_is_enforced() {
        let directory = tempdir().expect("temporary directory is created");
        let path = directory.path().join("preferences.json");
        let store = AppearanceSettingsStore::at_path(path.clone());
        // Accept the exact limit and reject the first larger size to catch off-by-one errors.
        let mut exact_limit = br#"{"appearance":"dark"}"#.to_vec();
        exact_limit.resize(MAX_SETTINGS_BYTES, b' ');
        fs::write(&path, exact_limit).expect("maximum-size settings fixture is written");

        assert_eq!(
            store
                .load()
                .expect("the exact size limit is accepted")
                .appearance,
            AppearancePreference::Dark
        );

        let mut over_limit = fs::read(&path).expect("settings fixture is readable");
        over_limit.push(b' ');
        fs::write(&path, over_limit).expect("oversized settings fixture is written");

        assert_eq!(
            store
                .load()
                .expect_err("one byte beyond the size limit is rejected")
                .kind(),
            std::io::ErrorKind::InvalidData
        );
    }

    #[test]
    fn system_uses_window_appearance_and_fixed_modes_override_it() {
        assert_eq!(
            AppearancePreference::System.theme_mode(WindowAppearance::Dark),
            ThemeMode::Dark
        );
        assert_eq!(
            AppearancePreference::System.theme_mode(WindowAppearance::Light),
            ThemeMode::Light
        );
        assert_eq!(
            AppearancePreference::Light.theme_mode(WindowAppearance::Dark),
            ThemeMode::Light
        );
        assert_eq!(
            AppearancePreference::Dark.theme_mode(WindowAppearance::Light),
            ThemeMode::Dark
        );
    }
}
