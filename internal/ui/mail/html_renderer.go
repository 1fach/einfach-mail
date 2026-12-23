package mail

import "github.com/egoist/mygo/ui"

// HTMLRenderer loads sanitized email HTML into an isolated native web view,
// only when the user opts in.
type HTMLRenderer interface {
	Available() bool
	// LoadHTML may block and is called off the UI thread.
	LoadHTML(doc string, dark bool) error
	Clear()
	// NativeView is nil before the first load.
	NativeView() ui.NativeWebView
}
