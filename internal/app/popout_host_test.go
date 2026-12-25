package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
)

type fakeNative struct {
	focused, minimized, toggled int
	closes, closed              int
	maximized                   bool
	vibrancy                    mygo.Vibrancy
	onClose                     func(e *mygo.CloseEvent)
	onClosed                    func()

	onMaximize, onUnmaximize, onRestore func()
}

func (n *fakeNative) Focus()                      { n.focused++ }
func (n *fakeNative) Minimize()                   { n.minimized++ }
func (n *fakeNative) IsMaximized() bool           { return n.maximized }
func (n *fakeNative) SetVibrancy(v mygo.Vibrancy) { n.vibrancy = v }

// Update runs fn at once, as the toolkit's window does on the main thread.
func (n *fakeNative) Update(fn func()) { fn() }

func (n *fakeNative) OnMaximize(fn func()) func()   { n.onMaximize = fn; return func() {} }
func (n *fakeNative) OnUnmaximize(fn func()) func() { n.onUnmaximize = fn; return func() {} }
func (n *fakeNative) OnRestore(fn func()) func()    { n.onRestore = fn; return func() {} }

func (n *fakeNative) ToggleMaximize() {
	n.toggled++
	n.maximized = !n.maximized
	if n.maximized {
		n.onMaximize()
	} else {
		n.onUnmaximize()
	}
}

func (n *fakeNative) OnClose(fn func(e *mygo.CloseEvent)) func() {
	n.onClose = fn
	return func() {}
}

func (n *fakeNative) OnClosed(fn func()) func() {
	n.onClosed = fn
	return func() {}
}

// Close is the native close: as in the toolkit, the close listener may veto it,
// and a close that goes through ends in OnClosed.
func (n *fakeNative) Close() { n.closeWith(false) }

// closeQuitting simulates a close driven by App.Quit, SIGINT or SIGTERM.
func (n *fakeNative) closeQuitting() { n.closeWith(true) }

func (n *fakeNative) closeWith(quitting bool) {
	n.closes++
	ev := &mygo.CloseEvent{Quitting: quitting}
	if n.onClose != nil {
		n.onClose(ev)
	}
	if ev.DefaultPrevented() {
		return
	}
	n.closed++
	if n.onClosed != nil {
		n.onClosed()
	}
}

type fakeRenderer struct {
	uimail.HTMLRenderer
	closed int
}

func (r *fakeRenderer) Close() { r.closed++ }

type popoutRig struct {
	host        *desktopPopoutHost
	natives     []*fakeNative
	renderers   []*fakeRenderer
	options     []mygo.WindowOptions
	translucent bool
}

func newPopoutRig() *popoutRig { return newPopoutRigOn(newFakeDesktop(desktopWithAll)) }

func newPopoutRigOn(desktop desktopButtons) *popoutRig {
	r := &popoutRig{}
	r.host = newDesktopPopoutHost(func() *mygo.Window { return nil }, nil, func() bool { return r.translucent }, desktop, true)
	r.host.open = func(opts mygo.WindowOptions) popoutNative {
		n := &fakeNative{}
		r.natives = append(r.natives, n)
		r.options = append(r.options, opts)
		return n
	}
	r.host.newRenderer = func(func() *mygo.Window) popoutRenderer {
		rd := &fakeRenderer{}
		r.renderers = append(r.renderers, rd)
		return rd
	}
	return r
}

func (r *popoutRig) openWindow(t *testing.T, opts uimail.PopoutWindowOptions) (uimail.PopoutWindow, uimail.HTMLRenderer) {
	t.Helper()
	win, renderer, err := r.host.OpenWindow(opts)
	if err != nil {
		t.Fatalf("OpenWindow: %v", err)
	}
	return win, renderer
}

func popoutOptions() uimail.PopoutWindowOptions {
	return uimail.PopoutWindowOptions{
		Title: "Synthetic", Width: 960, Height: 760, MinWidth: 560, MinHeight: 480,
		Build: func(uimail.PopoutWindowControls) {},
	}
}

func TestPopoutWindowOptionsMatchTheMainWindowChrome(t *testing.T) {
	rig := newPopoutRig()
	rig.translucent = true
	rig.openWindow(t, popoutOptions())
	got := rig.options[0]
	if got.Title != "Synthetic" || got.Width != 960 || got.Height != 760 || got.MinWidth != 560 || got.MinHeight != 480 {
		t.Errorf("window geometry = %q %dx%d min %dx%d", got.Title, got.Width, got.Height, got.MinWidth, got.MinHeight)
	}
	if got.TitleBarStyle != mygo.TitleBarHidden || !got.HideWindowButtons || got.TitleBarHeight != int(theme.TitleBarHeight) {
		t.Errorf("title bar = %q hide=%v height=%d, want hidden with the app's height", got.TitleBarStyle, got.HideWindowButtons, got.TitleBarHeight)
	}
	if got.Vibrancy != mygo.VibrancyMica {
		t.Errorf("vibrancy = %q, want Mica for the translucent navigation", got.Vibrancy)
	}
	if got.Content == nil {
		t.Error("the window has no content")
	}
	plain := newPopoutRig()
	plain.openWindow(t, popoutOptions())
	if plain.options[0].Vibrancy != mygo.VibrancyNone {
		t.Errorf("opaque vibrancy = %q, want none", plain.options[0].Vibrancy)
	}
}

func TestPopoutWindowsKeepTheirStateKeyOnlyWhenTheHostRemembersState(t *testing.T) {
	keys := []string{"compose", "reader"}
	for _, tc := range []struct {
		name          string
		rememberState bool
		want          []string
	}{
		{"remembered", true, keys},
		{"fixed window size", false, []string{"", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newPopoutRig()
			rig.host.rememberState = tc.rememberState
			for _, key := range keys {
				opts := popoutOptions()
				opts.StateKey = key
				rig.openWindow(t, opts)
			}
			for i, want := range tc.want {
				if got := rig.options[i].StateKey; got != want {
					t.Errorf("window %q: StateKey = %q, want %q", keys[i], got, want)
				}
			}
		})
	}
}

func TestPopoutWindowFollowsTheThemeChosenInSettings(t *testing.T) {
	state := uisettings.NewState(uisettings.NewMemoryStore(uisettings.AppearanceSettings{Theme: uisettings.ThemeLight}))
	rig := newPopoutRig()
	rig.host.appearance = state.Install
	opts := popoutOptions()
	opts.Build = func(uimail.PopoutWindowControls) {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Of().Card)).Children(func() {
			ui.Text(func() string {
				if theme.IsDark() {
					return "Dark window"
				}
				return "Light window"
			})
		})
	}
	rig.openWindow(t, opts)
	tt := newTester(t, rig.contentOf(t, 0), 400, 300)
	surface := func() uint8 { return tt.Image().RGBAAt(395, 295).G }

	if !tt.HasText("Light window") || surface() < 0xC0 {
		t.Fatalf("the window did not start light: surface=%#x texts=%q", surface(), tt.Texts())
	}
	state.ChangeTheme(uisettings.ThemeDark)
	tt.Frame()
	if !tt.HasText("Dark window") || surface() > 0x40 {
		t.Fatalf("the open window did not turn dark: surface=%#x texts=%q", surface(), tt.Texts())
	}
	state.ChangeTheme(uisettings.ThemeLight)
	tt.Frame()
	if !tt.HasText("Light window") || surface() < 0xC0 {
		t.Fatalf("the open window did not turn light again: surface=%#x texts=%q", surface(), tt.Texts())
	}
	if found := tt.Untracked(); len(found) > 0 {
		t.Errorf("untracked reads: %q", found)
	}
	if found := tt.StaticEffects(); len(found) > 0 {
		t.Errorf("effects without inputs: %q", found)
	}
}

func TestEveryPopoutWindowHasItsOwnRenderer(t *testing.T) {
	rig := newPopoutRig()
	_, a := rig.openWindow(t, popoutOptions())
	_, b := rig.openWindow(t, popoutOptions())
	if a == nil || b == nil || a == b {
		t.Fatal("two windows share a renderer or have none")
	}
	if len(rig.renderers) != 2 {
		t.Fatalf("%d renderers were made, want 2", len(rig.renderers))
	}
}

func TestPopoutCaptionCloseAsksTheViewAndHonoursTheVeto(t *testing.T) {
	rig := newPopoutRig()
	allow := false
	asked := 0
	opts := popoutOptions()
	opts.OnCloseRequest = func() bool { asked++; return allow }
	closed := 0
	opts.OnClosed = func() { closed++ }
	controlsOf := captureControls(t, rig, &opts)
	rig.openWindow(t, opts)

	controlsOf().Close()
	if asked != 1 || closed != 0 || rig.renderers[0].closed != 0 || len(rig.host.snapshot()) != 1 {
		t.Fatalf("a vetoed close ended the window: asked=%d closed=%d renderer=%d open=%d", asked, closed, rig.renderers[0].closed, len(rig.host.snapshot()))
	}
	allow = true
	controlsOf().Close()
	if asked != 2 || closed != 1 || rig.renderers[0].closed != 1 || len(rig.host.snapshot()) != 0 {
		t.Fatalf("an allowed close left asked=%d closed=%d renderer=%d open=%d", asked, closed, rig.renderers[0].closed, len(rig.host.snapshot()))
	}
}

// With no buttons, the desktop closes a window with its own close request, which
// the view may still veto, as it may the caption Close.
func TestPopoutOnADesktopWithoutButtonsClosesThroughTheViewsVeto(t *testing.T) {
	rig := newPopoutRigOn(newFakeDesktop(desktopWithNone))
	allow := false
	opts := popoutOptions()
	opts.OnCloseRequest = func() bool { return allow }
	rig.openWindow(t, opts)

	rig.natives[0].Close()
	if len(rig.host.snapshot()) != 1 {
		t.Fatal("a vetoed close from the desktop ended the window")
	}
	allow = true
	rig.natives[0].Close()
	if len(rig.host.snapshot()) != 0 {
		t.Fatal("an allowed close from the desktop left the window open")
	}
}

func captureControls(t *testing.T, rig *popoutRig, opts *uimail.PopoutWindowOptions) func() uimail.PopoutWindowControls {
	t.Helper()
	var controls uimail.PopoutWindowControls
	opts.Build = func(c uimail.PopoutWindowControls) { controls = c }
	return func() uimail.PopoutWindowControls {
		if controls == nil {
			tt := newTester(t, rig.contentOf(t, len(rig.natives)-1), 400, 300)
			tt.Frame()
		}
		if controls == nil {
			t.Fatal("the window content never built")
		}
		return controls
	}
}

func (r *popoutRig) contentOf(t *testing.T, n int) func() {
	t.Helper()
	if n < 0 || n >= len(r.host.snapshot())+len(r.natives) {
		t.Fatalf("no window %d", n)
	}
	for _, p := range r.host.snapshot() {
		if p.win == popoutNative(r.natives[n]) {
			return p.build
		}
	}
	t.Fatalf("window %d is not open", n)
	return nil
}

func TestPopoutProgrammaticCloseSkipsTheVetoAndDestroysTheRenderer(t *testing.T) {
	rig := newPopoutRig()
	opts := popoutOptions()
	asked, closed := 0, 0
	opts.OnCloseRequest = func() bool { asked++; return false }
	opts.OnClosed = func() { closed++ }
	win, _ := rig.openWindow(t, opts)
	win.Close()
	if asked != 0 {
		t.Errorf("the view was asked about a close it started itself %d times", asked)
	}
	if closed != 1 || rig.renderers[0].closed != 1 || len(rig.host.snapshot()) != 0 {
		t.Errorf("close left closed=%d renderer=%d open=%d", closed, rig.renderers[0].closed, len(rig.host.snapshot()))
	}
}

func TestPopoutHandleFocusesTheNativeWindow(t *testing.T) {
	rig := newPopoutRig()
	win, _ := rig.openWindow(t, popoutOptions())
	win.Focus()
	if n := rig.natives[0]; n.focused != 1 {
		t.Errorf("focused=%d, want 1", n.focused)
	}
}

func TestPopoutCaptionControlsDriveTheNativeWindow(t *testing.T) {
	rig := newPopoutRig()
	opts := popoutOptions()
	controlsOf := captureControls(t, rig, &opts)
	rig.openWindow(t, opts)
	c := controlsOf()
	c.Minimize()
	c.ToggleMaximize()
	if n := rig.natives[0]; n.minimized != 1 || n.toggled != 1 || !c.IsMaximized() {
		t.Errorf("minimized=%d toggled=%d maximized=%v", n.minimized, n.toggled, c.IsMaximized())
	}
}

func TestQuitIgnoresTheViewsVeto(t *testing.T) {
	rig := newPopoutRig()
	opts := popoutOptions()
	opts.OnCloseRequest = func() bool { return false }
	opts.OnClosed = func() {}
	controlsOf := captureControls(t, rig, &opts)
	rig.openWindow(t, opts)
	_ = controlsOf()

	rig.host.quit()
	controlsOf().Close()
	if rig.renderers[0].closed != 1 || len(rig.host.snapshot()) != 0 {
		t.Fatalf("a close while quitting was vetoed: renderer=%d open=%d", rig.renderers[0].closed, len(rig.host.snapshot()))
	}
}

func TestCloseAllClosesEveryWindowAndItsRenderer(t *testing.T) {
	rig := newPopoutRig()
	vetoed := popoutOptions()
	vetoed.OnCloseRequest = func() bool { return false }
	rig.openWindow(t, vetoed)
	rig.openWindow(t, popoutOptions())
	rig.host.closeAll()
	if len(rig.host.snapshot()) != 0 {
		t.Fatalf("%d windows survived closeAll", len(rig.host.snapshot()))
	}
	for i, r := range rig.renderers {
		if r.closed != 1 {
			t.Errorf("renderer %d closed %d times, want once", i, r.closed)
		}
	}
}

func TestSetVibrancyReachesEveryOpenPopout(t *testing.T) {
	rig := newPopoutRig()
	rig.openWindow(t, popoutOptions())
	rig.openWindow(t, popoutOptions())
	rig.host.setVibrancy(true)
	for i, n := range rig.natives {
		if n.vibrancy != vibrancyFor(true) {
			t.Errorf("window %d vibrancy = %q after enabling translucency", i, n.vibrancy)
		}
	}
	rig.host.setVibrancy(false)
	for i, n := range rig.natives {
		if n.vibrancy != vibrancyFor(false) {
			t.Errorf("window %d vibrancy = %q after disabling translucency", i, n.vibrancy)
		}
	}
}

func TestClosingTheMainWindowClosesEveryPopoutWithoutAskingTheView(t *testing.T) {
	rig := newPopoutRig()
	main := &fakeNative{}
	rig.host.closeWithMain(main)
	closed := 0
	for range 2 {
		opts := popoutOptions()
		opts.OnCloseRequest = func() bool { return false }
		opts.OnClosed = func() { closed++ }
		rig.openWindow(t, opts)
	}

	main.onClosed()
	if len(rig.host.snapshot()) != 0 || closed != 2 {
		t.Fatalf("closing the main window left %d windows open, %d views told", len(rig.host.snapshot()), closed)
	}
	for i, r := range rig.renderers {
		if r.closed != 1 {
			t.Errorf("renderer %d closed %d times, want once", i, r.closed)
		}
	}
	if !rig.host.isQuitting() {
		t.Error("the host does not know the app is going away, so a pop-out would look for the closed main window")
	}
	if main.focused != 0 {
		t.Error("a pop-out looked for the closed main window to focus")
	}
}

func TestPopoutWindowShowsStatusToasts(t *testing.T) {
	rig := newPopoutRig()
	opts := popoutOptions()
	opts.Build = func(_ uimail.PopoutWindowControls) {
		ui.Button("Report a result").OnClick(func() {
			components.ShowStatusToast(components.StatusToastSpec{Kind: components.StatusSuccess, Message: "Synthetic toast."})
		})
	}
	rig.host.appearance = installTheme
	rig.openWindow(t, opts)
	tt := newTester(t, rig.contentOf(t, 0), 600, 400)
	if err := tt.Click("Report a result"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Dismiss"); !ok || !tt.HasText("Synthetic toast.") {
		t.Errorf("the window has no toast host; texts=%q", tt.Texts())
	}
}

func TestPopoutBuildAppliesTheAppearanceAndMenusAroundTheContent(t *testing.T) {
	rig := newPopoutRig()
	applied, built := 0, 0
	rig.host.appearance = func() { applied++; installTheme() }
	opts := popoutOptions()
	opts.Build = func(_ uimail.PopoutWindowControls) {
		built++
		if applied == 0 {
			t.Error("the content builds before the appearance applies")
		}
		ui.TextInput(ui.NewSignal("")).Label("Subject")
	}
	rig.openWindow(t, opts)
	tt := newTester(t, rig.contentOf(t, 0), 600, 400)
	tt.Frame()
	if applied != 1 || built != 1 {
		t.Errorf("appearance applied %d times, content built %d times, want once each", applied, built)
	}
	field, ok := tt.AccessByRole(ui.RoleTextField, "Subject")
	if !ok {
		t.Fatalf("missing the field; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Frame()
	if !slices.ContainsFunc(tt.AccessAll(), func(info ui.AccessInfo) bool { return info.Role == ui.RoleMenu }) {
		t.Error("the field's editing menu is not drawn in the window, with the app theme")
	}
}

// The desktop can maximize or restore the window too, and it can open maximized.
func TestTheTitleBarFollowsTheMaximizedWindow(t *testing.T) {
	native := &fakeNative{maximized: true}
	state := newMaximizeState()
	tt := newTester(t, func() {
		installTheme()
		components.TitleBar(components.TitleBarSpec{ID: "bar", Title: components.Fixed("Synthetic"), Maximized: state.Get})
	}, 600, 400)
	requireOffer := func(want, when string) {
		t.Helper()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
			t.Fatalf("%s: the title bar does not offer %s; texts=%q", when, want, tt.Texts())
		}
	}
	requireOffer("Maximize", "before the window exists")
	state.follow(native)
	requireOffer("Restore", "opened maximized")
	native.ToggleMaximize()
	requireOffer("Maximize", "unmaximized")
	native.ToggleMaximize()
	requireOffer("Restore", "maximized")
	native.maximized = false
	native.onRestore()
	requireOffer("Maximize", "unminimized at its normal size")
}
