// Package components holds the domain-agnostic widgets, built on MyGo's [ui]
// package and the theme tokens.
//
// A widget builds once into the current view. A func() T field, or a signal the
// widget also writes, is read in bindings and may change while the widget
// shows. A nil function gives the zero value. Other fields are read once. An
// item of a list widget is known by its ID: it keeps its element and focus
// while its other fields change, and its OnClick is looked up at click time, so
// it never acts on an earlier state. Callers keep keyboard focus in a
// [FocusTarget] or a [FocusGroup].
package components
