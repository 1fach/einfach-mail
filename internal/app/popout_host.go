package app

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
	"einfach-mail/internal/ui/theme"
)

var _ uimail.PopoutWindowHost = (*desktopPopoutHost)(nil)

// popoutNative is the part of a MyGo window a pop-out window uses. *mygo.Window
// satisfies it; the tests stand in for it, because a native window needs a
// desktop.
type popoutNative interface {
	Focus()
	Invalidate()
	Close()
	Minimize()
	ToggleMaximize()
	IsMaximized() bool
	SetVibrancy(v mygo.Vibrancy)
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	OnClosed(fn func()) (off func())
}

// popoutRenderer is the web view of one pop-out window, which that window
// destroys when it closes.
type popoutRenderer interface {
	uimail.HTMLRenderer
	Close()
}

// popoutWindowOptions describes a pop-out window: the workspace draws its own
// caption-only title bar, so the window hides the system's, as the main
// window does.
func popoutWindowOptions(opts uimail.PopoutWindowOptions, translucent bool, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:             opts.Title,
		Width:             opts.Width,
		Height:            opts.Height,
		MinWidth:          opts.MinWidth,
		MinHeight:         opts.MinHeight,
		Vibrancy:          vibrancyFor(translucent),
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		TitleBarHeight:    int(theme.TitleBarHeight),
		Content:           content,
	}
}

// desktopPopoutHost opens the composer and reader windows of the Mail view.
// Each is a MyGo window of its own with its own web view, never the main
// window's.
type desktopPopoutHost struct {
	// main is the main window, which the user returns to when a pop-out
	// window docks back.
	main func() *mygo.Window
	// appearance applies the shared appearance and text size to a window.
	appearance func()
	// translucent reports the translucent navigation setting.
	translucent func() bool
	// open creates the native window, and newRenderer its web view. They are
	// fields so the tests can open windows without a desktop.
	open        func(opts mygo.WindowOptions) popoutNative
	newRenderer func(win func() *mygo.Window) popoutRenderer

	mu       sync.Mutex
	windows  map[*desktopPopout]struct{}
	quitting bool
}

func newDesktopPopoutHost(main func() *mygo.Window, appearance func(), translucent func() bool) *desktopPopoutHost {
	return &desktopPopoutHost{
		main:        main,
		appearance:  appearance,
		translucent: translucent,
		open:        func(opts mygo.WindowOptions) popoutNative { return mygo.NewWindow(opts) },
		newRenderer: func(win func() *mygo.Window) popoutRenderer { return newDesktopHTMLRenderer(win) },
		windows:     map[*desktopPopout]struct{}{},
	}
}

// desktopPopout is one open pop-out window.
type desktopPopout struct {
	host     *desktopPopoutHost
	opts     uimail.PopoutWindowOptions
	win      popoutNative
	renderer popoutRenderer
	// programmatic is set when the view closes the window itself, which
	// OnCloseRequest is not asked about.
	programmatic atomic.Bool
}

// OpenWindow opens a pop-out window and the web view that belongs to it.
func (h *desktopPopoutHost) OpenWindow(opts uimail.PopoutWindowOptions) (uimail.PopoutWindow, uimail.HTMLRenderer, error) {
	p := &desktopPopout{host: h, opts: opts}
	p.renderer = h.newRenderer(func() *mygo.Window {
		win, _ := p.win.(*mygo.Window)
		return win
	})
	p.win = h.open(popoutWindowOptions(opts, h.translucent(), ui.View(p.build)))
	if win, ok := p.win.(*mygo.Window); ok {
		redrawOnMaximize(win)
	}
	p.win.OnClose(p.onClose)
	p.win.OnClosed(p.onClosed)
	h.mu.Lock()
	h.windows[p] = struct{}{}
	h.mu.Unlock()
	return &popoutHandle{p: p}, p.renderer, nil
}

// build draws the window: the shared appearance and text size, in-window menus
// and the status toasts, around the view's content.
func (p *desktopPopout) build() {
	c := ui.Current()
	if p.host.appearance != nil {
		p.host.appearance()
	}
	c.SetMenuPresentation(ui.PopoverMenus)
	p.opts.Build(p)
	components.FeedbackHost()
}

// onClose lets the view veto a close the user asked for, such as one while a
// send is in flight. A close the view asked for, and a quit, are not asked.
func (p *desktopPopout) onClose(e *mygo.CloseEvent) {
	if p.programmatic.Load() || p.host.isQuitting() || p.opts.OnCloseRequest == nil {
		return
	}
	if !p.opts.OnCloseRequest() {
		e.PreventDefault()
	}
}

// onClosed destroys the window's web view, forgets the window and tells the
// view. After a close the view asked for, such as Dock back, the user lands on
// the main window.
func (p *desktopPopout) onClosed() {
	p.renderer.Close()
	p.host.forget(p)
	if p.opts.OnClosed != nil {
		p.opts.OnClosed()
	}
	if p.programmatic.Load() && !p.host.isQuitting() {
		if main := p.host.main(); main != nil {
			main.Focus()
		}
	}
}

// Minimize, ToggleMaximize, IsMaximized and Close are the caption controls.
// Close is a user close, which the view may veto.
func (p *desktopPopout) Minimize()         { p.win.Minimize() }
func (p *desktopPopout) ToggleMaximize()   { p.win.ToggleMaximize() }
func (p *desktopPopout) IsMaximized() bool { return p.win.IsMaximized() }
func (p *desktopPopout) Close()            { p.win.Close() }

// popoutHandle is the view's hold on a pop-out window. Its Close is the view
// closing the window itself, which OnCloseRequest is not asked about, unlike the
// caption Close of the controls.
type popoutHandle struct{ p *desktopPopout }

// Focus brings the window forward, and Invalidate redraws it.
func (h *popoutHandle) Focus() { h.p.win.Focus() }
func (h *popoutHandle) Invalidate() {
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	h.p.win.Invalidate()
}

// Close closes the window without asking the view.
func (h *popoutHandle) Close() { h.p.forceClose() }

// forceClose closes the window without asking the view.
func (p *desktopPopout) forceClose() {
	p.programmatic.Store(true)
	p.win.Close()
}

func (h *desktopPopoutHost) forget(p *desktopPopout) {
	h.mu.Lock()
	delete(h.windows, p)
	h.mu.Unlock()
}

func (h *desktopPopoutHost) isQuitting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.quitting
}

func (h *desktopPopoutHost) snapshot() []*desktopPopout {
	h.mu.Lock()
	defer h.mu.Unlock()
	open := make([]*desktopPopout, 0, len(h.windows))
	for p := range h.windows {
		open = append(open, p)
	}
	return open
}

// setVibrancy gives every open pop-out window the translucent navigation
// setting, as it does the main window.
func (h *desktopPopoutHost) setVibrancy(translucent bool) {
	for _, p := range h.snapshot() {
		p.win.SetVibrancy(vibrancyFor(translucent))
	}
}

// quit marks the application as quitting, so no window vetoes the close.
func (h *desktopPopoutHost) quit() {
	h.mu.Lock()
	h.quitting = true
	h.mu.Unlock()
}

// closeWithMain closes every pop-out window when the main window closes, so no
// window outlives the workspace it belongs to. The main window is gone, so no
// window vetoes the close or looks for it to focus.
func (h *desktopPopoutHost) closeWithMain(main popoutNative) {
	main.OnClosed(func() {
		h.quit()
		h.closeAll()
	})
}

// closeAll closes every open pop-out window, which destroys its web view.
func (h *desktopPopoutHost) closeAll() {
	for _, p := range h.snapshot() {
		p.forceClose()
	}
}
