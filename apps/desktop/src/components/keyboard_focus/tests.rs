use gpui_kit::component::{
    date_picker::DatePickerState,
    input::{Input, InputState},
    radio::RadioGroup,
};
use gpui_kit::{
    Context, Entity, FocusHandle, IntoElement, Modifiers, Render, TestAppContext,
    VisualTestContext, Window, div, point, prelude::*, px,
};

use super::{button, date_picker, radio};
use crate::test_support::focus_ring::focus_ring_is_painted_around;

/// A trigger button that moves focus to the target button when clicked, as the workspace does
/// when it hands focus back to the pane toggle, and a third button for Tab to reach.
struct ButtonHarness {
    target_focus: FocusHandle,
}

impl Render for ButtonHarness {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .id("button-harness")
            .debug_selector(|| "inert-area".to_owned())
            .size_full()
            .flex()
            .flex_col()
            .gap_4()
            .p_4()
            .child(div().debug_selector(|| "trigger".to_owned()).child(
                button("trigger", window).label("Trigger").on_click(
                    cx.listener(|harness, _, window, cx| harness.target_focus.focus(window, cx)),
                ),
            ))
            .child(
                div().debug_selector(|| "target".to_owned()).child(
                    button("target", window)
                        .label("Target")
                        .track_focus(&self.target_focus),
                ),
            )
            .child(
                div()
                    .debug_selector(|| "after".to_owned())
                    .child(button("after", window).label("After")),
            )
    }
}

fn open_window<V: Render + 'static>(
    cx: &mut TestAppContext,
    build: impl FnOnce(&mut Window, &mut Context<V>) -> V + 'static,
) -> &mut VisualTestContext {
    cx.update(gpui_kit::init);
    let (_, context) = cx.add_window_view(move |window, cx| {
        let harness = cx.new(|cx| build(window, cx));
        gpui_kit::base::Root::new(harness, window, cx)
    });
    context.run_until_parked();
    context
}

fn open_buttons(cx: &mut TestAppContext) -> &mut VisualTestContext {
    open_window(cx, |_, cx| ButtonHarness {
        target_focus: cx.focus_handle().tab_stop(true),
    })
}

fn click(context: &mut VisualTestContext, selector: &'static str) {
    let bounds = context
        .debug_bounds(selector)
        .unwrap_or_else(|| panic!("`{selector}` is rendered"));
    context.simulate_click(bounds.center(), Modifiers::default());
    context.run_until_parked();
}

fn press(context: &mut VisualTestContext, keys: &'static str) {
    context.simulate_keystrokes(keys);
    context.run_until_parked();
}

fn draw(context: &mut VisualTestContext) {
    context.update(|window, app| {
        let _ = window.draw(app);
    });
}

fn is_focused(context: &mut VisualTestContext, label: &str) -> bool {
    use gpui_kit::test::TestQueryExt as _;
    context.update(|window, _| window.find_by_label(label).focused()) == Some(true)
}

#[gpui_kit::test]
fn a_button_the_app_focuses_after_a_click_shows_no_ring(cx: &mut TestAppContext) {
    let context = open_buttons(cx);

    click(context, "trigger");

    assert!(is_focused(context, "Target"), "the click moved focus");
    assert!(!focus_ring_is_painted_around(context, "target"));
}

#[gpui_kit::test]
fn tabbing_after_a_click_shows_the_ring_on_the_button_that_takes_focus(cx: &mut TestAppContext) {
    let context = open_buttons(cx);
    click(context, "trigger");

    press(context, "tab");

    assert!(is_focused(context, "After"));
    assert!(focus_ring_is_painted_around(context, "after"));
    assert!(
        !focus_ring_is_painted_around(context, "target"),
        "the ring follows focus"
    );
}

#[gpui_kit::test]
fn tabbing_back_shows_the_ring_on_a_button_focused_earlier_by_a_click(cx: &mut TestAppContext) {
    let context = open_buttons(cx);
    click(context, "trigger");

    press(context, "tab");
    press(context, "shift-tab");

    assert!(is_focused(context, "Target"));
    assert!(focus_ring_is_painted_around(context, "target"));
}

#[gpui_kit::test]
fn clicking_hides_the_ring_a_key_press_showed(cx: &mut TestAppContext) {
    let context = open_buttons(cx);
    click(context, "trigger");
    press(context, "tab");
    assert!(focus_ring_is_painted_around(context, "after"));

    click(context, "inert-area");

    assert!(is_focused(context, "After"), "the click left focus alone");
    assert!(!focus_ring_is_painted_around(context, "after"));
}

#[gpui_kit::test]
fn a_button_focused_by_the_app_before_any_input_shows_no_ring(cx: &mut TestAppContext) {
    let context = open_buttons(cx);

    context.update(|window, cx| window.focus_next(cx));
    draw(context);

    assert!(is_focused(context, "Trigger"));
    assert!(!focus_ring_is_painted_around(context, "trigger"));
}

struct RadioHarness;

impl Render for RadioHarness {
    fn render(&mut self, window: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .size_full()
            .p_4()
            .flex()
            .flex_col()
            .items_start()
            .child(
                div().debug_selector(|| "radios".to_owned()).child(
                    RadioGroup::horizontal("radio-harness")
                        .selected_index(Some(0))
                        .children([radio("radio-one", window).label("One")]),
                ),
            )
    }
}

#[gpui_kit::test]
fn a_radio_shows_its_ring_only_after_a_key_press(cx: &mut TestAppContext) {
    let context = open_window(cx, |_, _| RadioHarness);
    click(context, "radios");
    context.update(|window, cx| window.focus_next(cx));
    draw(context);
    assert!(
        !focus_ring_is_painted_around(context, "radios"),
        "a radio the app focuses after a click shows no ring"
    );

    press(context, "tab");
    press(context, "shift-tab");

    assert!(focus_ring_is_painted_around(context, "radios"));
}

struct DateHarness {
    date: Entity<DatePickerState>,
}

impl Render for DateHarness {
    fn render(&mut self, window: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .size_full()
            .p_4()
            .flex()
            .flex_col()
            .gap_4()
            .child(
                div()
                    .debug_selector(|| "date".to_owned())
                    .child(date_picker(&self.date, window).w_full()),
            )
            .child(
                div()
                    .debug_selector(|| "date-after".to_owned())
                    .child(button("date-after", window).label("After")),
            )
    }
}

#[gpui_kit::test]
fn a_date_field_shows_its_ring_only_after_a_key_press(cx: &mut TestAppContext) {
    let context = open_window(cx, |window, cx| DateHarness {
        date: cx.new(|cx| DatePickerState::new(window, cx)),
    });
    click(context, "date-after");
    context.update(|window, cx| window.focus_next(cx));
    draw(context);
    assert!(
        !focus_ring_is_painted_around(context, "date"),
        "a date field the app focuses after a click shows no ring"
    );

    press(context, "tab");
    press(context, "shift-tab");

    assert!(focus_ring_is_painted_around(context, "date"));
}

#[gpui_kit::test]
fn moving_the_pointer_hides_the_ring(cx: &mut TestAppContext) {
    let context = open_buttons(cx);
    context.update(|window, cx| window.focus_next(cx));
    press(context, "tab");
    assert!(focus_ring_is_painted_around(context, "target"));

    context.simulate_event(gpui_kit::MouseMoveEvent {
        position: point(px(300.), px(300.)),
        pressed_button: None,
        modifiers: Modifiers::default(),
    });
    draw(context);

    assert!(!focus_ring_is_painted_around(context, "target"));
}

struct TextFieldHarness {
    field: Entity<InputState>,
}

impl Render for TextFieldHarness {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().size_full().p_4().child(
            div()
                .debug_selector(|| "field".to_owned())
                .child(Input::new(&self.field)),
        )
    }
}

#[gpui_kit::test]
fn a_text_field_keeps_its_ring_after_a_click(cx: &mut TestAppContext) {
    let context = open_window(cx, |window, cx| TextFieldHarness {
        field: cx.new(|cx| InputState::new(window, cx)),
    });

    click(context, "field");

    assert!(focus_ring_is_painted_around(context, "field"));
}
