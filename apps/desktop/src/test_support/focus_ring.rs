//! Reads the painted frame to tell whether a control shows a focus ring.

use gpui_kit::component::ActiveTheme as _;
use gpui_kit::{Bounds, Hsla, Pixels, VisualTestContext, point, px, size};

const HUE_TOLERANCE: f32 = 0.005;

/// Whether the last frame paints a focus ring around the element that has `selector`.
///
/// The ring is a bordered band in the theme's `ring` color that surrounds the control. The check
/// draws a fresh frame first, so it sees input that arrived since the last draw.
pub(crate) fn focus_ring_is_painted_around(
    context: &mut VisualTestContext,
    selector: &'static str,
) -> bool {
    context.update(|window, app| {
        let _ = window.draw(app);
    });
    let control = context
        .debug_bounds(selector)
        .unwrap_or_else(|| panic!("`{selector}` is rendered"));
    focus_ring_surrounds(context, control)
}

/// Like [`focus_ring_is_painted_around`], for a control found by its bounds instead of a selector.
pub(crate) fn focus_ring_surrounds(
    context: &mut VisualTestContext,
    control: Bounds<Pixels>,
) -> bool {
    context.update(|window, app| {
        let ring = app.theme().ring;
        let scale = window.scale_factor();
        window.painted_quads().iter().any(|quad| {
            let band = Bounds::new(
                point(
                    px(quad.bounds.origin.x.0 / scale),
                    px(quad.bounds.origin.y.0 / scale),
                ),
                size(
                    px(quad.bounds.size.width.0 / scale),
                    px(quad.bounds.size.height.0 / scale),
                ),
            );
            quad.border_widths.top.0 > 0.
                && same_color_ignoring_alpha(quad.border_color, ring)
                && surrounds(band, control)
        })
    })
}

fn same_color_ignoring_alpha(a: Hsla, b: Hsla) -> bool {
    (a.h - b.h).abs() < HUE_TOLERANCE
        && (a.s - b.s).abs() < HUE_TOLERANCE
        && (a.l - b.l).abs() < HUE_TOLERANCE
}

fn surrounds(outer: Bounds<Pixels>, inner: Bounds<Pixels>) -> bool {
    outer.left() < inner.left()
        && outer.top() < inner.top()
        && outer.right() > inner.right()
        && outer.bottom() > inner.bottom()
}
