package app

import (
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	uimail "einfach-mail/internal/ui/mail"
	"einfach-mail/internal/ui/theme"
)

var _ uimail.HTMLRenderer = (*desktopHTMLRenderer)(nil)

// blockRemoteContentRulesJSON blocks every network load of the message
// page. Documents stay out of the resource types so a clicked link reaches
// OnWillNavigate, which opens it externally, instead of being dropped.
const blockRemoteContentRulesJSON = `[
  {"trigger": {"url-filter": "^https?://.*", "resource-type": ["image", "style-sheet", "script", "font", "raw", "svg-document", "media", "popup"]}, "action": {"type": "block"}},
  {"trigger": {"url-filter": "^wss?://.*"}, "action": {"type": "block"}},
  {"trigger": {"url-filter": "^ftp://.*"}, "action": {"type": "block"}}
]`

const blankHTMLDocument = `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body></body></html>`

var (
	errHTMLRendererClosed      = errors.New("html renderer closed")
	errHTMLRendererUnavailable = errors.New("html web view unavailable")
)

// desktopHTMLRenderer shows sanitized message HTML in one untrusted,
// ephemeral web view of the main window. WebKitGTK loads lazily on the
// first LoadHTML, never at startup.
type desktopHTMLRenderer struct {
	getWin func() *mygo.Window

	// createMu serializes web view creation. Only background goroutines
	// take it, so it may be held across calls that hop to the main thread.
	createMu sync.Mutex

	mu          sync.Mutex
	wv          *mygo.WebView
	unavailable bool
	closed      bool
}

func newDesktopHTMLRenderer(getWin func() *mygo.Window) *desktopHTMLRenderer {
	return &desktopHTMLRenderer{getWin: getWin}
}

// Available reports whether loading may be attempted. It does not probe
// for WebKitGTK; the first LoadHTML does.
func (r *desktopHTMLRenderer) Available() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.closed && !r.unavailable && r.getWin() != nil
}

// LoadHTML renders doc. It blocks while the web view is created, so call
// it off the UI thread.
func (r *desktopHTMLRenderer) LoadHTML(doc string, dark bool) error {
	wv, err := r.ensureWebView(dark)
	if err != nil {
		return err
	}
	if err := wv.SetBackgroundColor(htmlOuterBackgroundHex(dark)); err != nil {
		return fmt.Errorf("set html background: %w", err)
	}
	wv.Page().LoadHTML(doc, "")
	return nil
}

// Clear replaces the rendered message with an empty document.
func (r *desktopHTMLRenderer) Clear() {
	r.mu.Lock()
	wv, closed := r.wv, r.closed
	r.mu.Unlock()
	if wv != nil && !closed {
		wv.Page().LoadHTML(blankHTMLDocument, "")
	}
}

// NativeView returns the web view, or nil before the first load. It never
// returns a typed nil, which ui.WebView would treat as a view.
func (r *desktopHTMLRenderer) NativeView() ui.NativeWebView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wv == nil || r.closed {
		return nil
	}
	return r.wv
}

// Close destroys the web view and refuses later loads.
func (r *desktopHTMLRenderer) Close() {
	r.mu.Lock()
	r.closed = true
	wv := r.wv
	r.wv = nil
	r.mu.Unlock()
	if wv != nil {
		wv.Destroy()
	}
}

func (r *desktopHTMLRenderer) ensureWebView(dark bool) (*mygo.WebView, error) {
	r.createMu.Lock()
	defer r.createMu.Unlock()

	r.mu.Lock()
	wv, closed, unavailable := r.wv, r.closed, r.unavailable
	r.mu.Unlock()
	switch {
	case closed:
		return nil, errHTMLRendererClosed
	case unavailable:
		return nil, errHTMLRendererUnavailable
	case wv != nil:
		return wv, nil
	}
	win := r.getWin()
	if win == nil {
		return nil, errHTMLRendererUnavailable
	}
	if !mygo.WebViewAvailable() {
		r.mu.Lock()
		r.unavailable = true
		r.mu.Unlock()
		return nil, errHTMLRendererUnavailable
	}
	rules, err := mygo.CompileContentRules("einfach-mail-block-remote", blockRemoteContentRulesJSON)
	if err != nil {
		return nil, fmt.Errorf("compile html content rules: %w", err)
	}
	wv, err = win.NewWebView(mygo.WebViewOptions{
		BackgroundColor: htmlOuterBackgroundHex(dark),
		Page: mygo.PageOptions{
			Untrusted:    true,
			Session:      mygo.NewEphemeralSession(),
			ContentRules: []*mygo.ContentRules{rules},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create html web view: %w", err)
	}
	configureMessagePage(wv.Page())

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		wv.Destroy()
		return nil, errHTMLRendererClosed
	}
	r.wv = wv
	return wv, nil
}

// configureMessagePage keeps the message page on its document: every
// navigation and window.open is refused, and a link the user clicked
// opens in the system browser only after it passes link policy again.
func configureMessagePage(page *mygo.Page) {
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		e.PreventDefault()
		if e.UserInitiated {
			openMessageLinkExternally(e.URL)
		}
	})
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if req.UserInitiated {
			openMessageLinkExternally(req.URL)
		}
		return nil
	})
	page.OnContextMenu(func(e *mygo.ContextMenuEvent) {
		e.Menu.Remove(
			mygo.ContextMenuReload, mygo.ContextMenuBack, mygo.ContextMenuForward,
			mygo.ContextMenuStop, mygo.ContextMenuInspect, mygo.ContextMenuDownloadLink,
			mygo.ContextMenuOpenLinkInNewWindow, mygo.ContextMenuOpenFrameInNewWindow,
		)
	})
}

func openMessageLinkExternally(rawURL string) {
	link, ok := appmail.AllowedExternalMessageURL(rawURL)
	if !ok || !ui.SafeToOpen(link.URL()) {
		return
	}
	go func() { _ = mygo.Shell.OpenExternal(link.URL()) }()
}

// htmlOuterBackgroundHex is the background the web view shows before and while
// a message loads. It is the theme's Card color, the surface the web view sits
// on, so the pane does not flash a different shade.
func htmlOuterBackgroundHex(dark bool) string {
	card := theme.For(dark).Card
	return fmt.Sprintf("#%02X%02X%02X", card.R, card.G, card.B)
}
