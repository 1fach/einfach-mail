package mail

import "einfach-mail/internal/ui/components"

// PopoutWindowControls' Close is a user close, which OnCloseRequest may veto. A
// binding reads IsMaximized and CaptionButtons, so they must follow a signal
// that changes with the window.
type PopoutWindowControls interface {
	CaptionButtons() components.CaptionButtons
	Minimize()
	ToggleMaximize()
	IsMaximized() bool
	Close()
}

type PopoutWindowOptions struct {
	Title string
	// StateKey names the kind of window, so a host that remembers window
	// positions can bring each kind back where the user left it. It is not a
	// promise: a host may leave it unused.
	StateKey string
	// Width, Height, MinWidth and MinHeight are in pixels.
	Width, Height       int
	MinWidth, MinHeight int
	// Build builds the window's content once, and the content follows the Mail
	// view by itself. The host applies the window's appearance, menu
	// presentation and status toasts around it. It may run before OpenWindow
	// returns.
	Build func(controls PopoutWindowControls)
	// OnCloseRequest runs when the user closes the window. Returning false
	// keeps it open. PopoutWindow.Close does not ask.
	OnCloseRequest func() bool
	// OnClosed runs once the window is gone, however it closed.
	OnClosed func()
}

type PopoutWindow interface {
	Focus()
	// Close does not ask OnCloseRequest, and destroys the window's HTML
	// renderer.
	Close()
}

// PopoutWindowHost returns a renderer that belongs to that window alone: it
// never shares the main window's web view, and it is destroyed when the window
// closes.
type PopoutWindowHost interface {
	OpenWindow(opts PopoutWindowOptions) (PopoutWindow, HTMLRenderer, error)
}

const (
	popoutWidth     = 960
	popoutHeight    = 760
	popoutMinWidth  = 560
	popoutMinHeight = 480
)
