use gpui_kit::component::WindowExt as _;
use gpui_kit::test::TestWindowExt as _;
use gpui_kit::{Modifiers, Pixels, Role, size};

use super::calendar_navigation::open_calendar_workspace;
use super::destination_switcher::open_mail_workspace;
use super::*;
use crate::components::NavigationPaneMode;
use crate::test_support::focus_ring::focus_ring_is_painted_around;

const WINDOW_HEIGHT: f32 = 720.;
/// 69rem at the 16px test rem size: the narrowest window with the expanded pane.
const EXPANDED_THRESHOLD: f32 = 1104.;
/// A rail window wide enough for Mail to keep its list and reader side by side.
pub(super) const RAIL_WINDOW: f32 = 1000.;

const DESTINATIONS: [(&str, &str); 4] = [
    ("Mail", "nav-mail"),
    ("Calendar", "nav-calendar"),
    ("Accounts", "nav-accounts"),
    ("Settings", "nav-settings"),
];

pub(super) fn resize(context: &mut VisualTestContext, width: f32) {
    context.simulate_resize(size(px(width), px(WINDOW_HEIGHT)));
    context.run_until_parked();
    draw_account_view(context);
}

fn pane_width(context: &mut VisualTestContext) -> Pixels {
    context.update(|window, _| window.find_by_label("Main navigation").bounds().size.width)
}

fn rem_width(context: &mut VisualTestContext, mode: NavigationPaneMode) -> Pixels {
    let rem_size = context.update(|window, _| window.rem_size());
    mode.width().to_pixels(rem_size)
}

fn focus_toggle(view: &WorkspaceTestView, context: &mut VisualTestContext) {
    let toggle = context
        .cx
        .update(|cx| view.read(cx).test_pane_toggle_focus());
    context.update(|window, cx| toggle.focus(window, cx));
}

pub(super) fn press(context: &mut VisualTestContext, key: &'static str) {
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

/// Presses a key that a key binding handles, which `press` does not route.
pub(super) fn press_binding(context: &mut VisualTestContext, key: &'static str) {
    context.simulate_keystrokes(key);
    context.run_until_parked();
    draw_account_view(context);
}

pub(super) fn is_focused(context: &mut VisualTestContext, label: &str) -> bool {
    context.update(|window, _| window.find_by_label(label).focused()) == Some(true)
}

pub(super) fn open_overlay_with_keyboard(
    view: &WorkspaceTestView,
    context: &mut VisualTestContext,
) {
    focus_toggle(view, context);
    press(context, "enter");
    assert!(
        context.update(|window, _| window.try_find_by_label("Close navigation").is_some()),
        "Enter on the toggle opens the pane over the content"
    );
}

type WorkspaceTestView = gpui_kit::Entity<Workspace<TestProvider>>;

#[gpui_kit::test]
async fn the_pane_is_a_rail_one_pixel_below_the_threshold_and_expanded_at_it(
    cx: &mut TestAppContext,
) {
    let (_view, context) = open_mail_workspace(cx).await;

    resize(context, EXPANDED_THRESHOLD);
    assert_eq!(
        pane_width(context),
        rem_width(context, NavigationPaneMode::Expanded)
    );
    assert!(context.debug_bounds("nav-pane-toggle").is_none());

    resize(context, EXPANDED_THRESHOLD - 1.);
    assert_eq!(
        pane_width(context),
        rem_width(context, NavigationPaneMode::Rail)
    );
    assert!(context.debug_bounds("nav-pane-toggle").is_some());
    assert!(
        context.debug_bounds("folder:inbox").is_none(),
        "the rail has no folder list"
    );
}

#[gpui_kit::test]
async fn the_rail_names_the_toggle_and_every_destination(cx: &mut TestAppContext) {
    let (_view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);

    let rail = context.update(|window, _| window.find_by_label("Main navigation").bounds());
    for (label, id) in DESTINATIONS {
        let (role, tooltip, bounds) = context.update(|window, _| {
            let item = window.find_by_label(label);
            (
                item.role(),
                item.description().map(str::to_owned),
                item.bounds(),
            )
        });
        assert_eq!(role, Some(Role::Button), "{label} is a button");
        assert_eq!(tooltip.as_deref(), Some(label), "{label} has a tooltip");
        assert_eq!(context.debug_bounds(id), Some(bounds), "{label} keeps {id}");
        assert!(
            bounds.left() >= rail.left() && bounds.right() <= rail.right(),
            "{label} fits inside the rail"
        );
    }
    let toggle = context.update(|window, _| {
        let toggle = window.find_by_label("Open navigation");
        (toggle.role(), toggle.description().map(str::to_owned))
    });
    assert_eq!(
        toggle,
        (Some(Role::Button), Some("Open navigation".to_owned()))
    );
    let new_mail = context.update(|window, _| {
        let new_mail = window.find_by_label("New mail");
        (new_mail.role(), new_mail.description().map(str::to_owned))
    });
    assert_eq!(
        new_mail,
        (Some(Role::Button), Some("New mail".to_owned())),
        "the rail keeps New mail as a named icon"
    );
}

#[gpui_kit::test]
async fn tab_order_in_the_rail_runs_from_the_toggle_to_the_destinations(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    focus_toggle(&view, context);
    assert!(is_focused(context, "Open navigation"));

    for label in ["New mail", "Mail", "Calendar", "Accounts", "Settings"] {
        context.update(|window, cx| window.focus_next(cx));
        assert!(
            is_focused(context, label),
            "Tab reaches {label} in rail order"
        );
    }
}

#[gpui_kit::test]
async fn the_toggle_opens_the_full_pane_over_the_content_without_moving_it(
    cx: &mut TestAppContext,
) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    let reader_before = context.update(|window, _| window.find_by_label("Message reader").bounds());
    let expanded = rem_width(context, NavigationPaneMode::Expanded);

    open_overlay_with_keyboard(&view, context);

    assert_eq!(pane_width(context), expanded);
    for selector in ["folder:inbox", "new-mail-message"] {
        assert!(
            context.debug_bounds(selector).is_some(),
            "{selector} is in the opened pane"
        );
    }
    assert!(is_focused(context, "Close navigation"));
    let reader_after = context.update(|window, _| window.try_find_by_label("Message reader"));
    assert!(
        reader_after.is_some_and(|reader| reader.bounds() == reader_before),
        "the content stays where it was under the pane"
    );
}

#[gpui_kit::test]
async fn folders_and_new_mail_are_reachable_by_keyboard_in_the_opened_pane(
    cx: &mut TestAppContext,
) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    for label in [
        "New mail", "Inbox", "Archive", "Mail", "Calendar", "Accounts", "Settings",
    ] {
        context.update(|window, cx| window.focus_next(cx));
        assert!(
            is_focused(context, label),
            "Tab reaches {label} in pane order"
        );
    }
}

#[gpui_kit::test]
async fn escape_closes_the_opened_pane_and_returns_focus_to_the_toggle(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    context.update(|window, cx| window.focus_next(cx));
    assert!(is_focused(context, "New mail"), "focus is inside the pane");

    press_binding(context, "escape");

    assert!(context.debug_bounds("folder:inbox").is_none());
    assert_eq!(
        pane_width(context),
        rem_width(context, NavigationPaneMode::Rail)
    );
    assert!(
        is_focused(context, "Open navigation"),
        "focus returns to the toggle"
    );
}

#[gpui_kit::test]
async fn pressing_the_toggle_again_closes_the_pane(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    press(context, "enter");

    assert!(context.debug_bounds("folder:inbox").is_none());
    assert!(is_focused(context, "Open navigation"));
}

#[gpui_kit::test]
async fn choosing_a_folder_closes_the_pane_and_returns_focus_to_the_toggle(
    cx: &mut TestAppContext,
) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    click(context, "folder:archive");

    assert!(context.debug_bounds("folder:inbox").is_none());
    assert!(
        is_focused(context, "Open navigation"),
        "focus returns to the toggle"
    );
}

#[gpui_kit::test]
async fn the_toggle_shows_no_ring_when_a_click_returned_focus_to_it(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    click(context, "folder:archive");

    assert!(is_focused(context, "Open navigation"));
    assert!(!focus_ring_is_painted_around(context, "nav-pane-toggle"));
}

#[gpui_kit::test]
async fn the_toggle_shows_a_ring_when_a_key_press_returned_focus_to_it(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    for _ in 0..3 {
        context.update(|window, cx| window.focus_next(cx));
    }
    assert!(is_focused(context, "Archive"));

    press(context, "enter");

    assert!(is_focused(context, "Open navigation"));
    assert!(focus_ring_is_painted_around(context, "nav-pane-toggle"));
}

#[gpui_kit::test]
async fn choosing_a_destination_closes_the_pane_and_opens_it(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    click(context, "nav-settings");

    assert!(context.debug_bounds("folder:inbox").is_none());
    assert_eq!(
        context
            .cx
            .update(|cx| view.read(cx).test_selected_section()),
        WorkspaceTestSection::Settings
    );
    assert!(is_focused(context, "Open navigation"));
}

#[gpui_kit::test]
async fn clicking_the_content_beside_the_opened_pane_closes_it(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    context.simulate_click(
        gpui_kit::point(px(RAIL_WINDOW - 20.), px(WINDOW_HEIGHT / 2.)),
        Modifiers::default(),
    );
    context.run_until_parked();
    draw_account_view(context);

    assert!(context.debug_bounds("folder:inbox").is_none());
    assert!(is_focused(context, "Open navigation"));
}

#[gpui_kit::test]
async fn tabbing_out_of_the_opened_pane_closes_it(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    let settings = context.cx.update(|cx| {
        view.read(cx)
            .test_navigation_focus(WorkspaceTestSection::Settings)
    });
    context.update(|window, cx| settings.focus(window, cx));
    draw_account_view(context);
    context.update(|window, cx| window.focus_next(cx));
    context.run_until_parked();
    draw_account_view(context);
    draw_account_view(context);

    assert!(
        context.debug_bounds("folder:inbox").is_none(),
        "focus left the pane, so the pane closes"
    );
}

#[gpui_kit::test]
async fn widening_the_window_drops_an_opened_pane(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);

    resize(context, 1280.);
    assert_eq!(
        pane_width(context),
        rem_width(context, NavigationPaneMode::Expanded)
    );

    resize(context, RAIL_WINDOW);
    assert_eq!(
        pane_width(context),
        rem_width(context, NavigationPaneMode::Rail),
        "narrowing again shows the rail, not a pane that was open before"
    );
    assert!(context.debug_bounds("folder:inbox").is_none());
}

#[gpui_kit::test]
fn calendar_names_new_event_in_the_rail_and_opens_the_month_by_keyboard(cx: &mut TestAppContext) {
    let (view, context) = open_calendar_workspace(cx);
    resize(context, RAIL_WINDOW);

    let (role, tooltip) = context.update(|window, _| {
        let new_event = window.find_by_label("New event…");
        (new_event.role(), new_event.description().map(str::to_owned))
    });
    assert_eq!(role, Some(Role::Button));
    assert_eq!(tooltip.as_deref(), Some("New event…"));
    assert_eq!(
        context.update(|window, _| window.find_by_label("New event…").disabled()),
        Some(true),
        "the synthetic calendar has not synchronized, so writes are not ready"
    );
    assert!(
        context.debug_bounds("calendar-mini-days").is_none(),
        "the rail has no mini month"
    );

    open_overlay_with_keyboard(&view, context);
    assert!(
        context.debug_bounds("calendar-mini-days").is_some(),
        "the opened pane holds the mini month"
    );
    for _ in 0..6 {
        context.update(|window, cx| window.focus_next(cx));
        if context.update(|window, _| window.find("calendar-mini-days").focused()) == Some(true) {
            return;
        }
    }
    panic!("Tab reaches the mini month from the toggle");
}

#[gpui_kit::test]
fn choosing_a_day_in_the_opened_pane_closes_it(cx: &mut TestAppContext) {
    let (view, context) = open_calendar_workspace(cx);
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    let month = context
        .debug_bounds("calendar-mini-days")
        .expect("the month is drawn");
    context.simulate_click(month.center(), Modifiers::default());
    context.run_until_parked();
    draw_account_view(context);

    assert!(context.debug_bounds("calendar-mini-days").is_none());
    assert!(is_focused(context, "Open navigation"));
}

#[gpui_kit::test]
async fn new_mail_in_the_opened_pane_leaves_focus_in_the_composer(cx: &mut TestAppContext) {
    let (view, context) = open_mail_workspace(cx).await;
    resize(context, RAIL_WINDOW);
    open_overlay_with_keyboard(&view, context);
    context.update(|window, cx| window.focus_next(cx));
    assert!(is_focused(context, "New mail"), "focus is on New mail");

    press(context, "enter");
    context.run_until_parked();
    draw_account_view(context);

    assert!(
        context.debug_bounds("folder:inbox").is_none(),
        "the pane closed"
    );
    assert!(
        context.update(|window, cx| window.has_active_sheet(cx)),
        "the composer sheet is open"
    );
    assert!(
        !is_focused(context, "Open navigation"),
        "focus is not stolen back by the toggle behind the sheet"
    );
    let toggle = context
        .cx
        .update(|cx| view.read(cx).test_pane_toggle_focus());
    assert!(
        context.update(|window, cx| window.focused(cx).is_some_and(|focus| focus != toggle)),
        "focus is on an element of the composer sheet"
    );
}
