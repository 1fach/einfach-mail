use std::{cell::Cell, rc::Rc};

use gpui_kit::test::TestQueryExt as _;
use gpui_kit::{
    App, ClickEvent, Context, IntoElement, Modifiers, Render, Role, TestAppContext,
    VisualTestContext, Window, div, prelude::*, px,
};

use super::{AppIcon, NavItem, PILL_HEIGHT, PILL_WIDTH, unread_count_text};
use crate::components::NavigationPaneMode;

const UNAVAILABLE_REASON: &str = "Wait for the current update to finish.";

struct NavItemHarness {
    activations: Rc<Cell<usize>>,
}

impl Render for NavItemHarness {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        let count_activation = |activations: &Rc<Cell<usize>>| {
            let activations = Rc::clone(activations);
            move |_: &ClickEvent, _: &mut Window, _: &mut App| {
                activations.set(activations.get() + 1)
            }
        };
        div()
            .w(NavigationPaneMode::Expanded.width())
            .flex()
            .flex_col()
            .gap_1()
            .p_2()
            .child(
                NavItem::new("nav-selected", "Inbox", AppIcon::Folder)
                    .selected(true)
                    .on_click(count_activation(&self.activations)),
            )
            .child(NavItem::new("nav-idle", "Archive", AppIcon::Folder).selected(false))
            .child(NavItem::icon_only(
                "nav-action",
                "Open navigation",
                AppIcon::Menu,
            ))
            .child(
                NavItem::new("nav-blocked", "Drafts", AppIcon::Folder)
                    .unavailable(Some(UNAVAILABLE_REASON))
                    .on_click(count_activation(&self.activations)),
            )
            .child(NavItem::new("nav-unread", "Sent Items", AppIcon::Folder).unread_count(Some(12)))
            .child(NavItem::new("nav-huge", "Junk Email", AppIcon::Folder).unread_count(Some(1000)))
            .child(NavItem::new("nav-zero", "Deleted Items", AppIcon::Folder).unread_count(Some(0)))
            .child(
                div()
                    .flex()
                    .gap_1()
                    .child(
                        NavItem::icon_only("nav-icon-selected", "Settings", AppIcon::Settings)
                            .selected(true),
                    )
                    .child(
                        NavItem::icon_only("nav-icon-idle", "Calendar", AppIcon::Calendar)
                            .selected(false),
                    )
                    .child(
                        NavItem::icon_only("nav-icon-counted", "Accounts", AppIcon::Accounts)
                            .unread_count(Some(3)),
                    ),
            )
    }
}

fn open_harness(cx: &mut TestAppContext) -> (&mut VisualTestContext, Rc<Cell<usize>>) {
    cx.update(gpui_kit::init);
    let activations = Rc::new(Cell::new(0));
    let harness_activations = Rc::clone(&activations);
    let (_, context) = cx.add_window_view(move |window, cx| {
        let harness = cx.new(|_| NavItemHarness {
            activations: harness_activations,
        });
        gpui_kit::base::Root::new(harness, window, cx)
    });
    context.run_until_parked();
    context.update(|window, app| {
        let _ = window.draw(app);
    });
    (context, activations)
}

#[gpui_kit::test]
fn the_selected_labeled_item_shows_a_centered_accent_pill(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);
    let rem_size = context.update(|window, _| window.rem_size());
    let item = context
        .debug_bounds("nav-selected")
        .expect("the selected item is rendered");
    let pill = context
        .debug_bounds("nav-selected-pill")
        .expect("the selected item shows a pill");

    assert_eq!(pill.size.width, PILL_WIDTH.to_pixels(rem_size));
    assert_eq!(pill.size.height, PILL_HEIGHT.to_pixels(rem_size));
    assert!(
        (pill.center().y - item.center().y).abs() < px(0.5),
        "pill {pill:?} is vertically centered on its item {item:?}"
    );
    assert!(pill.left() > item.left() && pill.right() < item.right());
    assert!(pill.top() > item.top() && pill.bottom() < item.bottom());
}

#[gpui_kit::test]
fn a_selected_icon_only_item_shows_selection_without_a_pill(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);

    assert!(
        context.debug_bounds("nav-icon-selected").is_some(),
        "the selected icon-only item is rendered"
    );
    assert!(
        context.debug_bounds("nav-icon-selected-pill").is_none(),
        "an icon-only item has no pill"
    );
}

#[gpui_kit::test]
fn an_unselected_item_has_no_pill(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);

    for pill in ["nav-idle-pill", "nav-blocked-pill", "nav-icon-idle-pill"] {
        assert!(context.debug_bounds(pill).is_none(), "{pill} is absent");
    }
}

#[gpui_kit::test]
fn pointer_hits_on_the_pill_reach_the_item(cx: &mut TestAppContext) {
    let (context, activations) = open_harness(cx);
    let pill = context
        .debug_bounds("nav-selected-pill")
        .expect("the selected item shows a pill");

    context.simulate_click(pill.center(), Modifiers::default());
    context.run_until_parked();

    assert_eq!(activations.get(), 1);
}

#[gpui_kit::test]
fn an_icon_only_item_is_named_and_described_by_its_label(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);

    context.update(|window, _| {
        for label in ["Settings", "Calendar"] {
            let item = window.find_by_label(label);
            assert_eq!(item.role(), Some(Role::Button));
            assert_eq!(item.description(), Some(label));
        }
    });
}

#[gpui_kit::test]
fn an_unavailable_item_is_disabled_and_explains_why(cx: &mut TestAppContext) {
    let (context, activations) = open_harness(cx);
    let blocked = context
        .debug_bounds("nav-blocked")
        .expect("the unavailable item is rendered");

    context.simulate_click(blocked.center(), Modifiers::default());
    context.run_until_parked();

    context.update(|window, _| {
        let item = window.find_by_label("Drafts");
        assert_eq!(item.disabled(), Some(true));
        assert_eq!(item.description(), Some(UNAVAILABLE_REASON));
    });
    assert_eq!(activations.get(), 0);
}

#[gpui_kit::test]
fn an_unread_count_trails_the_label_and_joins_the_accessible_name(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);
    let item = context
        .debug_bounds("nav-unread")
        .expect("the counted item is rendered");
    let count = context
        .debug_bounds("nav-unread-unread")
        .expect("an unread count above zero is rendered");

    assert!(
        count.left() > item.center().x && count.right() < item.right(),
        "the count {count:?} sits in the trailing half of its item {item:?}"
    );
    context.update(|window, _| {
        let counted = window.find_by_label("Sent Items, 12 unread");
        assert_eq!(counted.role(), Some(Role::Button));
        assert!(window.try_find_by_label("Sent Items").is_none());
    });
}

#[gpui_kit::test]
fn an_unread_count_above_the_cap_keeps_the_exact_number_in_the_accessible_name(
    cx: &mut TestAppContext,
) {
    let (context, _) = open_harness(cx);

    assert!(context.debug_bounds("nav-huge-unread").is_some());
    context.update(|window, _| {
        assert!(
            window
                .try_find_by_label("Junk Email, 1000 unread")
                .is_some()
        );
    });
}

#[test]
fn an_unread_count_shows_in_full_up_to_999_and_as_999_plus_above() {
    assert_eq!(unread_count_text(1), "1");
    assert_eq!(unread_count_text(999), "999");
    assert_eq!(unread_count_text(1000), "999+");
    assert_eq!(unread_count_text(u32::MAX), "999+");
}

#[gpui_kit::test]
fn a_zero_count_and_an_icon_only_item_show_no_count_and_keep_their_name(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);

    for selector in [
        "nav-zero-unread",
        "nav-icon-counted-unread",
        "nav-idle-unread",
    ] {
        assert!(
            context.debug_bounds(selector).is_none(),
            "{selector} is absent"
        );
    }
    context.update(|window, _| {
        assert!(window.try_find_by_label("Deleted Items").is_some());
        assert!(window.try_find_by_label("Accounts").is_some());
    });
}

#[gpui_kit::test]
fn the_selected_item_reports_the_pressed_state_and_others_report_not_pressed(
    cx: &mut TestAppContext,
) {
    let (context, _) = open_harness(cx);

    context.update(|window, _| {
        for (label, pressed) in [
            ("Inbox", true),
            ("Archive", false),
            ("Settings", true),
            ("Calendar", false),
        ] {
            let item = window.find_by_label(label);
            assert_eq!(item.role(), Some(Role::Button), "{label} stays a button");
            assert_eq!(item.checked(), Some(pressed), "{label} pressed state");
        }
    });
}

#[gpui_kit::test]
fn an_item_that_is_not_a_destination_reports_no_pressed_state(cx: &mut TestAppContext) {
    let (context, _) = open_harness(cx);

    context.update(|window, _| {
        let action = window.find_by_label("Open navigation");
        assert_eq!(action.role(), Some(Role::Button));
        assert_eq!(action.checked(), None);
    });
}

struct MovingSelectionHarness {
    selected: Rc<Cell<usize>>,
}

impl Render for MovingSelectionHarness {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().w(NavigationPaneMode::Expanded.width()).children(
            ["Inbox", "Archive", "Drafts"]
                .into_iter()
                .enumerate()
                .map(|(index, label)| {
                    NavItem::new(format!("nav-{index}"), label, AppIcon::Folder)
                        .selected(self.selected.get() == index)
                }),
        )
    }
}

#[gpui_kit::test]
fn the_pressed_state_follows_the_selection(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let selected = Rc::new(Cell::new(0));
    let harness_selected = Rc::clone(&selected);
    let (_, context) = cx.add_window_view(move |window, cx| {
        let harness = cx.new(|_| MovingSelectionHarness {
            selected: harness_selected,
        });
        gpui_kit::base::Root::new(harness, window, cx)
    });
    let pressed = |context: &mut VisualTestContext| {
        context.update(|window, _| {
            ["Inbox", "Archive", "Drafts"].map(|label| window.find_by_label(label).checked())
        })
    };
    let redraw = |context: &mut VisualTestContext| {
        context.update(|window, app| {
            window.refresh();
            let _ = window.draw(app);
        });
        context.run_until_parked();
    };
    redraw(context);
    assert_eq!(pressed(context), [Some(true), Some(false), Some(false)]);

    selected.set(2);
    redraw(context);
    assert_eq!(pressed(context), [Some(false), Some(false), Some(true)]);
}
