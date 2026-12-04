package mail

import "github.com/egoist/mygo/ui"

// HTMLRenderer loads sanitized email HTML documents into an isolated native
// web view surface when the user explicitly opts into viewing HTML.
type HTMLRenderer interface {
	// Available reports whether LoadHTML can be attempted.
	Available() bool
	// LoadHTML renders doc. It may block and is called off the UI thread.
	LoadHTML(doc string, dark bool) error
	// Clear drops the rendered document.
	Clear()
	// NativeView returns the surface to embed, or nil before the first load.
	NativeView() ui.NativeWebView
}
