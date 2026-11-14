use gpui_kit::px;

use super::*;

const REM: Pixels = px(16.);

#[test]
fn the_pane_is_expanded_at_the_threshold_and_a_rail_one_pixel_below_it() {
    let threshold = EXPANDED_PANE_MINIMUM_WINDOW_WIDTH.to_pixels(REM);

    assert_eq!(
        NavigationPaneMode::for_window_width(threshold, REM),
        NavigationPaneMode::Expanded
    );
    assert_eq!(
        NavigationPaneMode::for_window_width(threshold - px(1.), REM),
        NavigationPaneMode::Rail
    );
}

#[test]
fn content_width_is_what_the_mode_for_that_window_leaves() {
    let threshold = EXPANDED_PANE_MINIMUM_WINDOW_WIDTH.to_pixels(REM);

    assert_eq!(
        NavigationPaneMode::content_width(threshold, REM),
        threshold - EXPANDED_PANE_WIDTH.to_pixels(REM)
    );
    assert_eq!(
        NavigationPaneMode::content_width(threshold - px(1.), REM),
        threshold - px(1.) - RAIL_WIDTH.to_pixels(REM)
    );
}

#[test]
fn the_rail_fits_one_navigation_item_and_its_padding() {
    let item = rems(2.25);
    let padding = rems(0.5);

    assert_eq!(RAIL_WIDTH, rems(item.0 + 2. * padding.0));
}
