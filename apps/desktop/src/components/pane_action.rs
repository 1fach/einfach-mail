//! The primary action of a navigation pane section, such as New mail or New event.

use gpui_kit::component::{
    Disableable as _, Icon,
    button::{Button, ButtonVariants as _},
};
use gpui_kit::prelude::*;
use gpui_kit::{SharedString, Window};

use super::icon::AppIcon;
use super::keyboard_focus;

/// How a pane action shows its label.
#[derive(Clone, Copy)]
pub(crate) enum ActionPresentation {
    /// The icon and the label fill the pane's width.
    Labeled,
    /// The icon fills the button, and the label names it for assistive technology and a tooltip.
    IconOnly,
}

/// What a section's main action is: its identity, icon, label, and whether it is available.
pub(crate) struct PaneAction {
    pub(crate) id: &'static str,
    pub(crate) icon: AppIcon,
    pub(crate) label: &'static str,
    pub(crate) disabled: bool,
}

/// A full-width primary button for a section's main action. The caller adds the click handler.
pub(crate) fn pane_action_button(
    action: &PaneAction,
    presentation: ActionPresentation,
    window: &Window,
) -> Button {
    let label = SharedString::from(action.label);
    let button = keyboard_focus::button(action.id, window)
        .primary()
        .icon(Icon::new(action.icon))
        .w_full()
        .disabled(action.disabled);
    match presentation {
        ActionPresentation::Labeled => button.label(label),
        ActionPresentation::IconOnly => button.accessibility_label(label.clone()).tooltip(label),
    }
}
