// Package components provides the reusable, domain-agnostic widgets of the
// application, built on MyGo's [ui] package and the tokens of the theme
// package.
//
// Every widget is a function that builds once into the current view and returns
// the [ui.Element] it created. What a widget shows follows the caller's state
// through functions, which it reads in bindings:
//
//   - A field that can change while the widget shows is a func() T, or a signal
//     where the widget writes the value too. A nil function gives the zero
//     value. The other fields are read once, as the widget is built.
//   - A widget of a list of items takes a function returning them all as plain
//     structs. An item is known by its ID: it keeps its element and its focus
//     while its other fields change, and its OnClick is looked up as it is
//     clicked, so it never acts on an earlier state.
//
// Callers keep keyboard focus in a [FocusTarget] or a [FocusGroup].
package components
