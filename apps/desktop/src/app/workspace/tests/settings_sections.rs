use std::path::PathBuf;

use gpui_kit::base::Root;
use gpui_kit::test::TestWindowExt as _;
use gpui_kit::{
    AppContext as _, Fill, Modifiers, Role, Styled as _, WindowHandle, transparent_black,
};
use tempfile::{TempDir, tempdir};

use super::*;
use crate::components::install_theme;
use crate::features::{
    AppearancePreference, AppearanceSettings, AppearanceSettingsStore, SettingsSection,
};

type WorkspaceTestView = gpui_kit::Entity<Workspace<TestProvider>>;

struct SettingsWindow<'cx> {
    view: WorkspaceTestView,
    root: WindowHandle<Root>,
    context: &'cx mut VisualTestContext,
    settings_path: PathBuf,
    _directory: TempDir,
}

/// Opens the workspace inside a GPUI Kit `Root`, as the app does, so the root surface is real.
fn open_settings_window(
    cx: &mut TestAppContext,
    saved: Option<AppearanceSettings>,
) -> SettingsWindow<'_> {
    cx.update(|cx| {
        gpui_kit::init(cx);
        install_theme(cx);
    });
    let directory = tempdir().expect("temporary settings directory is created");
    let settings_path = directory.path().join("preferences.json");
    let store = AppearanceSettingsStore::at_path(settings_path.clone());
    if let Some(saved) = saved {
        store
            .save(saved)
            .expect("saved settings fixture is written");
    }
    let workflow = Arc::new(AccountWorkflow::new(TestProvider::default()));
    let factory = unused_account_session_factory();
    let root = cx.add_window(move |window, cx| {
        let workspace = cx.new(|cx| {
            Workspace::new_with_appearance_store_for_test(
                Ok(AccountServices::new(workflow, factory)),
                Ok(store),
                window,
                cx,
            )
        });
        Root::new(workspace, window, cx)
    });
    let view = root
        .update(cx, |root, _, _| {
            root.view().clone().downcast::<Workspace<TestProvider>>()
        })
        .expect("the test window is open")
        .expect("the root view is the workspace");
    let context = VisualTestContext::from_window(root.into(), cx).into_mut();
    draw_account_view(context);
    SettingsWindow {
        view,
        root,
        context,
        settings_path,
        _directory: directory,
    }
}

fn open_settings(window: &mut SettingsWindow<'_>) {
    click(window.context, "nav-settings");
}

fn open_section(
    view: &WorkspaceTestView,
    context: &mut VisualTestContext,
) -> Option<SettingsSection> {
    context
        .cx
        .update(|cx| view.read(cx).test_settings_section())
}

fn section_item_is_focused(context: &mut VisualTestContext, label: &str) -> bool {
    context.update(|window, _| {
        window
            .within("settings-sections")
            .find_by_label(label)
            .focused()
    }) == Some(true)
}

fn press(context: &mut VisualTestContext, key: &'static str) {
    let keystroke = gpui_kit::Keystroke::parse(key).expect("the keystroke is valid");
    context.simulate_event(gpui_kit::KeyDownEvent {
        keystroke: keystroke.clone(),
        is_held: false,
        prefer_character_input: false,
    });
    context.simulate_event(gpui_kit::KeyUpEvent { keystroke });
    context.run_until_parked();
    draw_account_view(context);
}

fn toggle_translucency_switch(context: &mut VisualTestContext) {
    let bounds = context.update(|window, _| {
        let switches = window.find_all_by_role(Role::Switch);
        assert_eq!(switches.len(), 1, "Experimental shows one switch");
        switches[0].bounds()
    });
    context.simulate_click(bounds.center(), Modifiers::default());
    context.run_until_parked();
    draw_account_view(context);
}

fn translucency_switch_is_on(context: &mut VisualTestContext) -> bool {
    context.update(|window, _| window.find_all_by_role(Role::Switch)[0].checked()) == Some(true)
}

fn root_background(window: &mut SettingsWindow<'_>) -> Option<Fill> {
    window
        .root
        .update(&mut window.context.cx, |root, _, _| {
            root.style().background.clone()
        })
        .expect("the test window is open")
}

fn saved_settings(window: &SettingsWindow<'_>) -> AppearanceSettings {
    AppearanceSettingsStore::at_path(window.settings_path.clone())
        .load()
        .expect("saved settings can be reloaded")
}

#[gpui_kit::test]
fn settings_opens_on_appearance_with_a_sidebar_of_working_sections(cx: &mut TestAppContext) {
    let mut window = open_settings_window(cx, None);
    open_settings(&mut window);

    let context = &mut *window.context;
    let sections = context.update(|window, _| {
        window
            .within("settings-sections")
            .find_all_by_role(Role::Button)
            .into_iter()
            .map(|item| (item.label().map(str::to_owned), item.checked()))
            .collect::<Vec<_>>()
    });
    assert_eq!(
        sections,
        [
            (Some("Appearance".to_owned()), Some(true)),
            (Some("Experimental".to_owned()), Some(false)),
        ]
    );
    assert!(context.debug_bounds("settings-appearance-group").is_some());
    assert!(
        context
            .debug_bounds("settings-translucency-group")
            .is_none()
    );
}

#[gpui_kit::test]
fn the_keyboard_moves_between_settings_sections(cx: &mut TestAppContext) {
    let mut window = open_settings_window(cx, None);
    open_settings(&mut window);
    let view = window.view.clone();
    let context = &mut *window.context;

    context.update(|window, cx| window.focus_next(cx));
    assert!(section_item_is_focused(context, "Appearance"));
    context.update(|window, cx| window.focus_next(cx));
    assert!(section_item_is_focused(context, "Experimental"));
    press(context, "enter");

    assert_eq!(
        open_section(&view, context),
        Some(SettingsSection::Experimental)
    );
    assert!(
        context
            .debug_bounds("settings-translucency-group")
            .is_some()
    );
    assert!(context.debug_bounds("settings-appearance-group").is_none());
    assert!(
        section_item_is_focused(context, "Experimental"),
        "focus stays on the chosen section"
    );

    context.update(|window, cx| window.focus_prev(cx));
    assert!(section_item_is_focused(context, "Appearance"));
    press(context, "space");
    assert_eq!(
        open_section(&view, context),
        Some(SettingsSection::Appearance)
    );
    assert!(context.debug_bounds("settings-appearance-group").is_some());
}

#[gpui_kit::test]
fn translucency_is_off_by_default(cx: &mut TestAppContext) {
    let mut window = open_settings_window(cx, None);
    open_settings(&mut window);
    click(window.context, "settings-section-experimental");

    assert!(!translucency_switch_is_on(window.context));
    let view = window.view.clone();
    assert_eq!(
        window
            .context
            .cx
            .update(|cx| view.read(cx).test_navigation_surface()),
        NavigationSurfaceAppearance::Opaque
    );
    assert!(!window.settings_path.exists(), "the default writes no file");
}

#[gpui_kit::test]
fn the_translucency_switch_applies_live_to_the_root_surface_and_is_saved(cx: &mut TestAppContext) {
    let saved = AppearanceSettings {
        appearance: AppearancePreference::Dark,
        ..AppearanceSettings::default()
    };
    let mut window = open_settings_window(cx, Some(saved));
    open_settings(&mut window);
    click(window.context, "settings-section-experimental");
    assert_eq!(root_background(&mut window), None);

    toggle_translucency_switch(window.context);

    assert!(translucency_switch_is_on(window.context));
    let view = window.view.clone();
    assert_eq!(
        window
            .context
            .cx
            .update(|cx| view.read(cx).test_navigation_surface()),
        NavigationSurfaceAppearance::Translucent
    );
    assert_eq!(
        root_background(&mut window),
        Some(Fill::from(transparent_black())),
        "the root stops painting under the pane"
    );
    assert_eq!(
        saved_settings(&window),
        AppearanceSettings {
            appearance: AppearancePreference::Dark,
            navigation_surface: NavigationSurfaceAppearance::Translucent,
        },
        "the switch keeps the saved appearance"
    );

    toggle_translucency_switch(window.context);

    assert!(!translucency_switch_is_on(window.context));
    assert_eq!(
        root_background(&mut window),
        None,
        "the opaque pane restores the theme background"
    );
    assert_eq!(
        saved_settings(&window).navigation_surface,
        NavigationSurfaceAppearance::Opaque
    );
}

#[gpui_kit::test]
fn a_saved_translucent_pane_shows_the_switch_on(cx: &mut TestAppContext) {
    let saved = AppearanceSettings {
        navigation_surface: NavigationSurfaceAppearance::Translucent,
        ..AppearanceSettings::default()
    };
    let mut window = open_settings_window(cx, Some(saved));
    open_settings(&mut window);
    click(window.context, "settings-section-experimental");

    assert!(translucency_switch_is_on(window.context));
}
