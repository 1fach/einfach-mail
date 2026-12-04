// Package components provides the reusable, domain-agnostic widgets of the
// application, built on MyGo's [ui] package and the Fluent tokens of the
// theme package.
//
// Every widget is a function that builds into the current view and returns the
// [ui.Element] it created. Elements expire before the next build pass, so
// callers keep widget state in their own model and persistent identity in a
// [ui.Handle]; widgets here never store an element or a [ui.Context].
package components
