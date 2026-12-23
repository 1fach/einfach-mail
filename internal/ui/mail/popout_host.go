package mail

// PopoutWindowControls are the actions a pop-out window's caption buttons run.
// Close is a user close: the window's OnCloseRequest may veto it. A binding
// reads IsMaximized, so it must follow a signal that changes with the window.
type PopoutWindowControls interface {
	Minimize()
	ToggleMaximize()
	IsMaximized() bool
	Close()
}

// PopoutWindowOptions describes one secondary window the Mail view opens for
// the composer or a reader.
type PopoutWindowOptions struct {
	// Title is the operating system's window title.
	Title string
	// Width, Height, MinWidth and MinHeight size the window in pixels.
	Width, Height       int
	MinWidth, MinHeight int
	// Build builds the window's content, once, as the window's view does: the
	// content follows the Mail view by itself. The host applies the window's
	// appearance, menu presentation and status toasts around it. It may run
	// before OpenWindow returns.
	Build func(controls PopoutWindowControls)
	// OnCloseRequest runs when the user closes the window. Returning false
	// keeps it open. A close the view asks for through PopoutWindow.Close does
	// not ask.
	OnCloseRequest func() bool
	// OnClosed runs once the window is gone, however it closed.
	OnClosed func()
}

// PopoutWindow is an open secondary window.
type PopoutWindow interface {
	// Focus brings the window forward.
	Focus()
	// Close closes the window without asking OnCloseRequest, and destroys the
	// HTML renderer it was opened with.
	Close()
}

// PopoutWindowHost opens secondary windows. The renderer it returns belongs to
// that window alone: it never shares the main window's web view, and it is
// destroyed when the window closes.
type PopoutWindowHost interface {
	OpenWindow(opts PopoutWindowOptions) (PopoutWindow, HTMLRenderer, error)
}

const (
	popoutWidth     = 960
	popoutHeight    = 760
	popoutMinWidth  = 560
	popoutMinHeight = 480
)
