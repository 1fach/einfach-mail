//! The primary action of a navigation pane section, such as New mail or New event.

use gpui_kit::SharedString;
use gpui_kit::component::{
    Disableable as _, Icon,
    button::{Button, ButtonVariants as _},
};
use gpui_kit::prelude::*;

use super::icon::AppIcon;

/// How a pane action shows its label.
#[derive(Clone, Copy)]
pub(crate) enum ActionPresentation {
    /// The icon and the label fill the pane's width.
    Labeled,
    /// The icon fills the button, and the label names it for assistive technology and a tooltip.
    IconOnly,
}

/// A full-width primary button for a section's main action. The caller adds the click handler.
pub(crate) fn pane_action_button(
    id: &'static str,
    icon: AppIcon,
    label: impl Into<SharedString>,
    disabled: bool,
    presentation: ActionPresentation,
) -> Button {
    let label = label.into();
    let button = Button::new(id)
        .primary()
        .icon(Icon::new(icon))
        .w_full()
        .disabled(disabled);
    match presentation {
        ActionPresentation::Labeled => button.label(label),
        ActionPresentation::IconOnly => button.accessibility_label(label.clone()).tooltip(label),
    }
}
