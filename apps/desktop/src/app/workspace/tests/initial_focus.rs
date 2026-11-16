use gpui_kit::test::TestWindowExt as _;
use gpui_kit::{
    AppContext as _, Bounds, Entity, Modifiers, WindowBounds, WindowOptions, point, px,
};

use super::destination_switcher::{connect, folder_session_factory, session_factory_with_lists};
use super::navigation_rail::{
    RAIL_WINDOW, is_focused, open_overlay_with_keyboard, press, press_binding, resize,
};
use super::*;
use crate::app::bootstrap::{initialize_application, open_workspace_root};
use crate::app::workspace::state::WorkspaceSection;
use crate::test_support::calendar::timed_event_with_id;
use crate::test_support::focus_ring::focus_ring_surrounds;
use crate::test_support::wait_for_ui_condition;
use gpui_kit::Role;
use gpui_kit::component::WindowExt as _;

type BootstrapWorkspace = Entity<Workspace<TestProvider>>;

/// Opens the workspace the way `open_workspace_window` does and presses nothing.
pub(super) fn open_like_bootstrap(
    cx: &mut TestAppContext,
    factory: Arc<dyn AccountSessionFactory>,
) -> (BootstrapWorkspace, &'static mut VisualTestContext) {
    cx.update(initialize_application);
    let workflow = Arc::new(AccountWorkflow::new(TestProvider::default()));
    let services = AccountServices::new(workflow, factory);
    let mut workspace = None;
    cx.update(|cx| {
        let options = WindowOptions {
            window_bounds: Some(WindowBounds::Windowed(Bounds::maximized(None, cx))),
            ..WindowOptions::default()
        };
        open_workspace_root(
            options,
            NavigationSurfaceAppearance::Opaque,
            cx,
            |window, cx| {
                let view = cx.new(|cx| {
                    Workspace::new_for_window(
                        Ok(services),
                        crate::features::AppearanceSettingsState::default(),
                        window,
                        cx,
                    )
                });
                workspace = Some(view.clone());
                view
            },
        )
        .expect("the test window opens");
    });
    let window = cx.windows()[0];
    let context = VisualTestContext::from_window(window, cx).into_mut();
    context.run_until_parked();
    draw_account_view(context);
    (
        workspace.expect("the workspace is built with the window"),
        context,
    )
}

fn focused_labels(context: &mut VisualTestContext) -> Vec<String> {
    context.update(|window, _| {
        window
            .elements()
            .into_iter()
            .filter(|element| element.focused() == Some(true))
            .filter_map(|element| element.label().map(str::to_owned))
            .collect()
    })
}

fn navigate(view: &BootstrapWorkspace, section: WorkspaceSection, context: &mut VisualTestContext) {
    context.cx.update(|cx| {
        view.update(cx, |workspace, cx| workspace.navigate_to(section, cx));
    });
    context.run_until_parked();
    draw_account_view(context);
}

fn connected_workspace(
    cx: &mut TestAppContext,
) -> (BootstrapWorkspace, &'static mut VisualTestContext) {
    let (factory, profile) = folder_session_factory();
    let (view, context) = open_like_bootstrap(cx, factory);
    connect(&view, profile, context);
    (view, context)
}

fn ring_is_painted_around(context: &mut VisualTestContext, label: &str) -> bool {
    draw_account_view(context);
    let bounds = context.update(|window, _| window.find_by_label(label).bounds());
    focus_ring_surrounds(context, bounds)
}

fn any_button_shows_a_ring(context: &mut VisualTestContext) -> bool {
    draw_account_view(context);
    let buttons = context.update(|window, _| {
        window
            .find_all_by_role(Role::Button)
            .into_iter()
            .map(|button| button.bounds())
            .collect::<Vec<_>>()
    });
    buttons
        .into_iter()
        .any(|bounds| focus_ring_surrounds(context, bounds))
}

fn anchor_is_focused(view: &BootstrapWorkspace, context: &mut VisualTestContext) -> bool {
    let anchor = context.cx.update(|cx| view.read(cx).test_focus_anchor());
    context.update(|window, _| anchor.is_focused(window))
}

fn focus_is_inside_the_workspace(
    view: &BootstrapWorkspace,
    context: &mut VisualTestContext,
) -> bool {
    let anchor = context.cx.update(|cx| view.read(cx).test_focus_anchor());
    context.update(|window, cx| anchor.contains_focused(window, cx))
}

fn assert_first_tab_reaches(context: &mut VisualTestContext, label: &str) {
    assert!(
        !ring_is_painted_around(context, label),
        "{label} shows no ring before any key press"
    );

    press_binding(context, "tab");

    assert!(is_focused(context, label), "the first Tab reaches {label}");
    assert!(
        ring_is_painted_around(context, label),
        "{label} shows its ring because the keyboard moved focus there"
    );
}

#[gpui_kit::test]
fn a_new_window_holds_focus_in_the_workspace_and_paints_no_ring(cx: &mut TestAppContext) {
    let (factory, _) = folder_session_factory();
    let (view, context) = open_like_bootstrap(cx, factory);

    assert!(
        anchor_is_focused(&view, context),
        "focus rests on the workspace without a click"
    );
    assert!(
        !any_button_shows_a_ring(context),
        "initial focus paints no focus ring"
    );
}

#[gpui_kit::test]
fn the_first_tab_in_a_new_window_reaches_the_first_available_destination(cx: &mut TestAppContext) {
    let (factory, _) = folder_session_factory();
    let (_view, context) = open_like_bootstrap(cx, factory);

    assert_first_tab_reaches(context, "Accounts");
}

#[gpui_kit::test]
fn the_first_tab_in_the_accounts_destination_reaches_the_first_destination(
    cx: &mut TestAppContext,
) {
    let (_view, context) = connected_workspace(cx);

    assert_first_tab_reaches(context, "Mail");
}

#[gpui_kit::test]
fn the_first_tab_in_settings_reaches_the_first_settings_section(cx: &mut TestAppContext) {
    let (view, context) = connected_workspace(cx);
    navigate(&view, WorkspaceSection::Settings, context);

    assert_first_tab_reaches(context, "Appearance");
}

#[gpui_kit::test]
async fn the_first_tab_in_mail_reaches_new_mail(cx: &mut TestAppContext) {
    let (view, context) = connected_workspace(cx);
    navigate(&view, WorkspaceSection::Mail, context);
    wait_for_ui_condition(context, |window, _| {
        window.try_find("folder:inbox").is_some()
    })
    .await;

    assert_first_tab_reaches(context, "New mail");
}

#[gpui_kit::test]
fn the_first_tab_in_calendar_reaches_the_first_pane_control(cx: &mut TestAppContext) {
    let (view, context) = connected_workspace(cx);
    navigate(&view, WorkspaceSection::Calendar, context);

    assert_first_tab_reaches(context, "Previous month");
}

#[gpui_kit::test]
fn the_first_tab_in_a_rail_window_reaches_the_pane_toggle(cx: &mut TestAppContext) {
    let (_view, context) = connected_workspace(cx);
    resize(context, RAIL_WINDOW);

    assert_first_tab_reaches(context, "Open navigation");
}

#[gpui_kit::test]
async fn focus_inside_a_destination_that_closes_returns_to_the_workspace(cx: &mut TestAppContext) {
    let (view, context) = connected_workspace(cx);
    navigate(&view, WorkspaceSection::Mail, context);
    wait_for_ui_condition(context, |window, _| {
        window.try_find("folder:inbox").is_some()
    })
    .await;
    for _ in 0..8 {
        press_binding(context, "tab");
    }
    assert!(
        is_focused(context, "Sync"),
        "the eighth Tab moved focus into the Mail content"
    );

    navigate(&view, WorkspaceSection::Accounts, context);

    assert!(
        focus_is_inside_the_workspace(&view, context),
        "focus is not left empty when the focused view goes away"
    );
    assert!(!any_button_shows_a_ring(context));
    assert_first_tab_reaches(context, "Mail");
}

#[gpui_kit::test]
async fn closing_the_composer_opened_from_the_pane_keeps_focus_in_the_workspace(
    cx: &mut TestAppContext,
) {
    let (view, context) = connected_workspace(cx);
    navigate(&view, WorkspaceSection::Mail, context);
    wait_for_ui_condition(context, |window, _| {
        window.try_find("folder:inbox").is_some()
            && window.find_by_label("New mail").disabled() != Some(true)
    })
    .await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    press_binding(context, "tab");
    assert!(is_focused(context, "New mail"));
    press(context, "enter");
    context.run_until_parked();
    draw_account_view(context);
    assert!(context.update(|window, cx| window.has_active_sheet(cx)));

    press_binding(context, "escape");
    context.run_until_parked();
    draw_account_view(context);

    assert!(!context.update(|window, cx| window.has_active_sheet(cx)));
    assert!(
        focus_is_inside_the_workspace(&view, context),
        "focus is not left empty after the sheet closes"
    );
    assert!(!any_button_shows_a_ring(context));
    press_binding(context, "tab");
    assert!(
        !focused_labels(context).is_empty(),
        "Tab still moves focus after the sheet closed"
    );
}

const AGENDA_WINDOW: f32 = 700.;

fn option_labels(context: &mut VisualTestContext) -> Vec<String> {
    context.update(|window, _| {
        window
            .find_all_by_role(Role::ListBoxOption)
            .into_iter()
            .filter_map(|option| option.label().map(str::to_owned))
            .collect()
    })
}

fn selected_option_labels(context: &mut VisualTestContext) -> Vec<String> {
    context.update(|window, _| {
        window
            .find_all_by_role(Role::ListBoxOption)
            .into_iter()
            .filter(|option| option.selected() == Some(true))
            .filter_map(|option| option.label().map(str::to_owned))
            .collect()
    })
}

fn click_option(context: &mut VisualTestContext, index: usize) {
    let bounds =
        context.update(|window, _| window.find_all_by_role(Role::ListBoxOption)[index].bounds());
    context.simulate_click(bounds.center(), Modifiers::default());
    context.run_until_parked();
    draw_account_view(context);
}

/// Clicks the empty space at the bottom of the navigation pane, which holds no control.
fn click_inert_area(context: &mut VisualTestContext) {
    let pane = context.update(|window, _| window.find_by_label("Main navigation").bounds());
    let blank = point(pane.center().x, pane.bottom() - px(8.));
    context.simulate_click(blank, Modifiers::default());
    context.run_until_parked();
    draw_account_view(context);
}

fn assert_down_moves_the_selection_after_an_inert_click(context: &mut VisualTestContext) {
    let labels = option_labels(context);
    assert!(labels.len() >= 3, "the fixture lists at least three rows");

    click_option(context, 0);
    assert_eq!(selected_option_labels(context), [labels[0].clone()]);

    click_inert_area(context);
    press_binding(context, "down");

    assert_eq!(
        selected_option_labels(context),
        [labels[1].clone()],
        "Down still moves the selection after a click on an inert area"
    );
}

#[gpui_kit::test]
async fn an_inert_click_after_a_message_row_keeps_the_arrow_keys_on_the_list(
    cx: &mut TestAppContext,
) {
    let (factory, profile) = session_factory_with_lists(3, None);
    let (view, context) = open_like_bootstrap(cx, factory);
    connect(&view, profile, context);
    navigate(&view, WorkspaceSection::Mail, context);
    wait_for_ui_condition(context, |window, _| {
        window.find_all_by_role(Role::ListBoxOption).len() == 3
    })
    .await;

    assert_down_moves_the_selection_after_an_inert_click(context);
}

#[gpui_kit::test]
async fn an_inert_click_after_an_agenda_row_keeps_the_arrow_keys_on_the_agenda(
    cx: &mut TestAppContext,
) {
    let week = crate::features::CalendarWeek::for_system(&synthetic_account_id());
    let week_start = week.view().range().start();
    let events = (0..3)
        .map(|index| {
            let start = week_start + time::Duration::hours(9) + time::Duration::minutes(5 * index);
            timed_event_with_id(
                &format!("agenda-event-{index}"),
                start,
                start + time::Duration::minutes(30),
            )
        })
        .collect();
    let (factory, profile) = session_factory_with_lists(1, Some(events));
    let (view, context) = open_like_bootstrap(cx, factory);
    connect(&view, profile, context);
    resize(context, AGENDA_WINDOW);
    navigate(&view, WorkspaceSection::Calendar, context);
    wait_for_ui_condition(context, |window, _| {
        window.find_all_by_role(Role::ListBoxOption).len() == 3
    })
    .await;

    assert_down_moves_the_selection_after_an_inert_click(context);
}

#[gpui_kit::test]
async fn a_click_on_a_button_leaves_focus_in_the_message_list(cx: &mut TestAppContext) {
    let (factory, profile) = session_factory_with_lists(3, None);
    let (view, context) = open_like_bootstrap(cx, factory);
    connect(&view, profile, context);
    navigate(&view, WorkspaceSection::Mail, context);
    wait_for_ui_condition(context, |window, _| {
        window.find_all_by_role(Role::ListBoxOption).len() == 3
    })
    .await;
    click_option(context, 0);
    let list_is_focused = |context: &mut VisualTestContext| {
        context
            .update(|window, _| window.find_all_by_role(Role::ListBox)[0].focused() == Some(true))
    };
    assert!(list_is_focused(context), "a row click focuses the list");

    let sync = context.update(|window, _| window.find_by_label("Sync"));
    assert_ne!(sync.disabled(), Some(true), "Sync is available to click");
    context.simulate_click(sync.bounds().center(), Modifiers::default());
    context.run_until_parked();
    draw_account_view(context);

    assert!(
        list_is_focused(context),
        "clicking Sync leaves focus in the list"
    );
    assert!(!anchor_is_focused(&view, context));
}
