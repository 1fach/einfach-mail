//! Constructors for controls whose focus ring shows only for keyboard focus.
//!
//! GPUI Kit draws a control's ring whenever the control holds focus. The app also moves focus
//! itself, for example back to the pane toggle after a click, and a ring after a click reads as a
//! web page. These constructors turn the ring on only while the last input was the keyboard, as
//! WinUI does (ADR 0066, decision 11).
//!
//! `clippy.toml` rejects the direct constructors of the controls below, so a new call site cannot
//! skip the rule. A text field keeps its ring while focused, whatever moved focus there. The
//! ring marks where typing goes, and the field has no other focus cue.

#![expect(
    clippy::disallowed_methods,
    reason = "These constructors are the one place that builds the controls they wrap."
)]

use gpui_kit::component::{
    FocusableExt,
    button::Button,
    date_picker::{DatePicker, DatePickerState},
    input::{Input, InputState, Textarea, TextareaState},
    radio::Radio,
    searchable_list::{SearchableListDelegate, SearchableListItem},
    select::{Select, SelectState},
    switch::Switch,
};
use gpui_kit::{ElementId, Entity, Window};

/// Makes `control` draw its focus ring only after keyboard input.
///
/// Use it on a control that GPUI Kit builds and hands to a callback, such as the button of a
/// dialog close action. A control the app builds comes from the constructors below.
pub(crate) fn keyboard_ring<C: FocusableExt>(control: C, window: &Window) -> C {
    control.focus_ring(window.last_input_was_keyboard())
}

/// A button that draws its focus ring only after keyboard input.
pub(crate) fn button(id: impl Into<ElementId>, window: &Window) -> Button {
    keyboard_ring(Button::new(id), window)
}

/// A text input that keeps its focus cue while focused, including after pointer input.
pub(crate) fn input(state: &Entity<InputState>) -> Input {
    Input::new(state)
}

/// A text area that keeps its focus cue while focused, including after pointer input.
pub(crate) fn textarea(state: &Entity<TextareaState>) -> Textarea {
    Textarea::new(state)
}

/// Keep select focus feedback consistent with other keyboard-aware controls.
pub(crate) fn select<D>(state: &Entity<SelectState<D>>, window: &Window) -> Select<D>
where
    D: SearchableListDelegate + 'static,
    <D::Item as SearchableListItem>::Value: PartialEq + Clone,
{
    keyboard_ring(Select::new(state), window)
}

/// A radio option that draws its focus ring only after keyboard input.
pub(crate) fn radio(id: impl Into<ElementId>, window: &Window) -> Radio {
    keyboard_ring(Radio::new(id), window)
}

/// A switch that draws its focus ring only after keyboard input.
pub(crate) fn switch(id: impl Into<ElementId>, window: &Window) -> Switch {
    keyboard_ring(Switch::new(id), window)
}

/// A date field that draws its focus ring only after keyboard input.
pub(crate) fn date_picker(state: &Entity<DatePickerState>, window: &Window) -> DatePicker {
    keyboard_ring(DatePicker::new(state), window)
}

#[cfg(test)]
mod tests;
