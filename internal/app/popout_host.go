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

// popoutNative lets tests stand in for *mygo.Window, which needs a desktop.
type popoutNative interface {
	maximizeSource
	Focus()
	Close()
	Minimize()
	ToggleMaximize()
	SetVibrancy(v mygo.Vibrancy)
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	OnClosed(fn func()) (off func())
}

// popoutRenderer is the web view of one pop-out window, destroyed when that
// window closes.
type popoutRenderer interface {
	uimail.HTMLRenderer
	Close()
}

// popoutWindowOptions hides the system title bar, because the workspace draws
// its own.
func popoutWindowOptions(opts uimail.PopoutWindowOptions, translucent, rememberState bool, content mygo.Content) mygo.WindowOptions {
	stateKey := ""
	if rememberState {
		stateKey = opts.StateKey
	}
	return mygo.WindowOptions{
		Title:             opts.Title,
		Width:             opts.Width,
		Height:            opts.Height,
		MinWidth:          opts.MinWidth,
		MinHeight:         opts.MinHeight,
		StateKey:          stateKey,
		Vibrancy:          vibrancyFor(translucent),
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		TitleBarHeight:    int(theme.TitleBarHeight),
		Content:           content,
	}
}

// desktopPopoutHost gives each composer and reader window its own web view,
// never the main window's.
type desktopPopoutHost struct {
	main        func() *mygo.Window
	appearance  func()
	translucent func() bool
	// desktop says which caption buttons the windows draw.
	desktop desktopButtons
	// rememberState lets the windows keep their position and size between runs.
	// A preview with a fixed window size turns it off, as for the main window.
	rememberState bool
	// open and newRenderer are fields so tests can open windows without a desktop.
	open        func(opts mygo.WindowOptions) popoutNative
	newRenderer func(win func() *mygo.Window) popoutRenderer

	mu       sync.Mutex
	windows  map[*desktopPopout]struct{}
	quitting bool
}

func newDesktopPopoutHost(main func() *mygo.Window, appearance func(), translucent func() bool, desktop desktopButtons, rememberState bool) *desktopPopoutHost {
	return &desktopPopoutHost{
		main:          main,
		desktop:       desktop,
		appearance:    appearance,
		translucent:   translucent,
		rememberState: rememberState,
		open:          func(opts mygo.WindowOptions) popoutNative { return mygo.NewWindow(opts) },
		newRenderer:   func(win func() *mygo.Window) popoutRenderer { return newDesktopHTMLRenderer(win) },
		windows:       map[*desktopPopout]struct{}{},
	}
}

type desktopPopout struct {
	host     *desktopPopoutHost
	opts     uimail.PopoutWindowOptions
	win      popoutNative
	renderer popoutRenderer
	// maximized is what the title bar shows, from before win exists.
	maximized *maximizeState
	// buttons are the caption buttons the title bar draws, and unfollow stops
	// them following the desktop.
	buttons  *windowButtonsState
	unfollow func()
	// programmatic is set when the view closes the window itself.
	programmatic atomic.Bool
}

func (h *desktopPopoutHost) OpenWindow(opts uimail.PopoutWindowOptions) (uimail.PopoutWindow, uimail.HTMLRenderer, error) {
	p := &desktopPopout{host: h, opts: opts, maximized: newMaximizeState(), buttons: newWindowButtonsState()}
	p.buttons.sync(h.desktop)
	p.renderer = h.newRenderer(func() *mygo.Window {
		win, _ := p.win.(*mygo.Window)
		return win
	})
	p.win = h.open(popoutWindowOptions(opts, h.translucent(), h.rememberState, ui.View(p.build)))
	p.maximized.follow(p.win)
	p.unfollow = p.buttons.follow(p.win, h.desktop)
	p.win.OnClose(p.onClose)
	p.win.OnClosed(p.onClosed)
	h.mu.Lock()
	h.windows[p] = struct{}{}
	h.mu.Unlock()
	return &popoutHandle{p: p}, p.renderer, nil
}

func (p *desktopPopout) build() {
	if p.host.appearance != nil {
		p.host.appearance()
	}
	ui.Current().SetMenuPresentation(ui.PopoverMenus)
	p.opts.Build(p)
	components.FeedbackHost()
}

// onClose asks the view only about a close the user requested, not one the view
// requested or a quit.
func (p *desktopPopout) onClose(e *mygo.CloseEvent) {
	if p.programmatic.Load() || p.host.isQuitting() || p.opts.OnCloseRequest == nil {
		return
	}
	if !p.opts.OnCloseRequest() {
		e.PreventDefault()
	}
}

// onClosed returns the user to the main window after a close the view asked
// for, such as Dock back.
func (p *desktopPopout) onClosed() {
	p.unfollow()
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

// CaptionButtons, Minimize, ToggleMaximize, IsMaximized and Close are the
// caption controls. Close is a user close, which the view may veto.
func (p *desktopPopout) CaptionButtons() components.CaptionButtons { return p.buttons.Get() }
func (p *desktopPopout) Minimize()                                 { p.win.Minimize() }
func (p *desktopPopout) ToggleMaximize()                           { p.win.ToggleMaximize() }
func (p *desktopPopout) IsMaximized() bool                         { return p.maximized.Get() }
func (p *desktopPopout) Close()                                    { p.win.Close() }

// popoutHandle is the view's hold on a window. Unlike the caption Close, its
// Close does not ask OnCloseRequest.
type popoutHandle struct{ p *desktopPopout }

func (h *popoutHandle) Focus() { h.p.win.Focus() }

func (h *popoutHandle) Close() { h.p.forceClose() }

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

func (h *desktopPopoutHost) setVibrancy(translucent bool) {
	for _, p := range h.snapshot() {
		p.win.SetVibrancy(vibrancyFor(translucent))
	}
}

// quit marks the application as quitting, so no window vetoes the close.
func (h *desktopPopoutHost) quit() { h.setQuitting(true) }

func (h *desktopPopoutHost) setQuitting(quitting bool) {
	h.mu.Lock()
	h.quitting = quitting
	h.mu.Unlock()
}

// closeWithMain closes every pop-out window with the main window. The main
// window is gone, so none vetoes the close or looks for it to focus.
func (h *desktopPopoutHost) closeWithMain(main popoutNative) {
	main.OnClosed(func() {
		h.quit()
		h.closeAll()
	})
}

func (h *desktopPopoutHost) closeAll() {
	for _, p := range h.snapshot() {
		p.forceClose()
	}
}
