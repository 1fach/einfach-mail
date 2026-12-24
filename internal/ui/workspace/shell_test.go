package workspace

import (
	"slices"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/ui/components"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
)

type shellFixture struct {
	w         *Workspace
	tt        *ui.Tester
	opener    *countingSessionOpener
	mailPanes []*testFeaturePane
	actions   []string
	maximized *ui.Signal[bool]
	buttons   *ui.Signal[components.CaptionButtons]
	folder    string
}

var allCaptionButtons = components.CaptionButtons{Minimize: true, Maximize: true, Close: true}

func newShellFixture(t *testing.T, width, height float32) *shellFixture {
	t.Helper()
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	f := &shellFixture{w: w, opener: opener, folder: "Inbox", maximized: ui.NewSignal(false), buttons: ui.NewSignal(allCaptionButtons)}
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Mail", args: args, folder: f.folder}
		f.mailPanes = append(f.mailPanes, p)
		return p
	}
	w.calendarFactory = func(args FeatureViewArgs) FeaturePane {
		return &testFeaturePane{name: "Calendar", args: args}
	}
	w.controls = WindowControls{
		Buttons:        f.buttons.Get,
		Minimize:       func() { f.actions = append(f.actions, "minimize") },
		ToggleMaximize: func() { f.actions = append(f.actions, "toggle-maximize"); f.maximized.Set(!f.maximized.Peek()) },
		IsMaximized:    f.maximized.Get,
		Close:          func() { f.actions = append(f.actions, "close") },
	}
	f.tt = newTester(t, w.Build, width, height)
	return f
}

func (f *shellFixture) openMail(t *testing.T) {
	t.Helper()
	closeSettingsToMail(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.w.Destination() == DestinationMail && f.w.activePane != nil
	}, "Mail pane open")
}

// title returns the text the title bar shows for the window: the first text
// after the bar's own label that is not a button of the bar. A dialog hides
// the bar from assistive technology, so the texts are read as drawn.
func (f *shellFixture) title(t *testing.T) string {
	t.Helper()
	f.tt.Frame()
	texts := f.tt.Texts()
	start := slices.Index(texts, "Window title bar")
	if start < 0 {
		t.Fatalf("missing the title bar; texts %q", texts)
	}
	buttons := []string{"Hide sidebar", "Show sidebar", "Open navigation"}
	for _, text := range texts[start+1:] {
		if !slices.Contains(buttons, text) {
			return text
		}
	}
	return ""
}

func TestTitleBarNamesTheDestination(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	if got := f.title(t); got != "Settings" {
		t.Fatalf("launch title = %q, want Settings", got)
	}
	f.openMail(t)
	if got := f.title(t); got != "Mail" {
		t.Fatalf("Mail title = %q, want Mail with the sidebar showing", got)
	}
	f.tt.Key(ui.Cmd, ui.Key2)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationCalendar }, "Calendar")
	if got := f.title(t); got != "Calendar" {
		t.Fatalf("Calendar title = %q", got)
	}
	f.tt.Key(ui.Cmd, ui.Key4)
	if got := f.title(t); got != "Calendar" {
		t.Fatalf("title with the Settings dialog open over Calendar = %q, want the pane under it", got)
	}
}

func TestTitleBarAddsTheFolderOnlyWhileTheSidebarIsHidden(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	if got := f.title(t); got != "Mail" {
		t.Fatalf("title with the sidebar shown = %q, want Mail", got)
	}
	if err := f.tt.Click("Hide sidebar"); err != nil {
		t.Fatalf("collapse sidebar: %v", err)
	}
	if got := f.title(t); got != "Mail · Inbox" {
		t.Fatalf("title with the sidebar collapsed = %q, want Mail · Inbox", got)
	}
	f.tt.Resize(640, 720)
	if got := f.title(t); got != "Mail · Inbox" {
		t.Fatalf("title in a compact window = %q, want Mail · Inbox", got)
	}
}

func TestTitleBarCaptionButtonsRunTheWindowControls(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if err := f.tt.Click(name); err != nil {
			t.Fatalf("click %s: %v", name, err)
		}
	}
	if want := []string{"minimize", "toggle-maximize", "close"}; !slices.Equal(f.actions, want) {
		t.Fatalf("window actions = %v, want %v", f.actions, want)
	}
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Restore"); !ok {
		t.Fatalf("a maximized window must offer Restore; texts %q", f.tt.Texts())
	}
	if err := f.tt.Click("Restore"); err != nil {
		t.Fatal(err)
	}
	if f.maximized.Peek() {
		t.Fatal("Restore did not toggle the window back")
	}
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Maximize"); !ok {
		t.Fatal("a restored window must offer Maximize")
	}
}

// offeredCaptionButtons names the caption buttons the window's title bar shows.
func offeredCaptionButtons(tt *ui.Tester) []string {
	var offered []string
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, name); ok {
			offered = append(offered, name)
		}
	}
	return offered
}

func TestTitleBarDrawsOnlyTheButtonsTheDesktopHasAndFollowsIt(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	steps := []struct {
		name    string
		buttons components.CaptionButtons
		want    []string
	}{
		{"all three", allCaptionButtons, []string{"Minimize", "Maximize", "Close"}},
		{"none", components.CaptionButtons{}, nil},
		{"close alone", components.CaptionButtons{Close: true}, []string{"Close"}},
		{"all three again", allCaptionButtons, []string{"Minimize", "Maximize", "Close"}},
	}
	for _, step := range steps {
		f.buttons.Set(step.buttons)
		f.tt.Frame()
		if got := offeredCaptionButtons(f.tt); !slices.Equal(got, step.want) {
			t.Fatalf("%s: the title bar offers %v, want %v", step.name, got, step.want)
		}
	}
	if err := f.tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"close"}; !slices.Equal(f.actions, want) {
		t.Fatalf("window actions = %v, want %v", f.actions, want)
	}
}

func TestTitleBarWithoutWindowControlsIsSafe(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewFullAccess, InitialDestination: DestinationMail})
	tt := newTester(t, w.Build, 1280, 800)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Mail")
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		if err := tt.Click(name); err != nil {
			t.Fatalf("click %s: %v", name, err)
		}
	}
}

func TestRailHoldsMailAndCalendarAtTheTopAndSettingsAtTheBottom(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	mail, _ := f.tt.AccessByRole(ui.RoleButton, "Mail")
	calendar, _ := f.tt.AccessByRole(ui.RoleButton, "Calendar")
	settings, _ := f.tt.AccessByRole(ui.RoleButton, "Settings")
	rail, _ := f.tt.AccessByRole(ui.RoleNavigation, "Destinations")
	if !(mail.Bounds.Y < calendar.Bounds.Y && calendar.Bounds.Y < 200) {
		t.Fatalf("Mail at y=%v and Calendar at y=%v, want both at the top in that order", mail.Bounds.Y, calendar.Bounds.Y)
	}
	if bottom := rail.Bounds.Y + rail.Bounds.H; settings.Bounds.Y+settings.Bounds.H < bottom-theme.SpaceL-theme.SpaceS {
		t.Fatalf("Settings at %+v is not anchored at the rail's bottom %v", settings.Bounds, bottom)
	}
	if mail.Current != ui.CurrentPage || calendar.Current == ui.CurrentPage || settings.Current == ui.CurrentPage {
		t.Fatalf("current page: Mail %v, Calendar %v, Settings %v; want only Mail", mail.Current, calendar.Current, settings.Current)
	}
}

func TestRailLightsSettingsWhileTheDialogIsOpen(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	if err := f.tt.Click("Settings"); err != nil {
		t.Fatalf("open Settings: %v", err)
	}
	if f.w.Destination() != DestinationSettings {
		t.Fatalf("destination = %v, want Settings", f.w.Destination())
	}
	if !f.w.railItem(DestinationSettings).Selected || f.w.railItem(DestinationMail).Selected {
		t.Fatal("the rail must light Settings, and not Mail, while the dialog is open")
	}
}

func TestRailShowsTheUnreadDotThroughItsName(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.w.SetUnread(DestinationMail, true)
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Mail, unread"); !ok {
		t.Fatalf("missing the unread Mail item; texts %q", f.tt.Texts())
	}
	f.w.SetUnread(DestinationMail, false)
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Mail"); !ok {
		t.Fatal("the unread dot did not clear")
	}
}

func TestSidebarToggleCollapsesAndRestoresTheSidebarInAWideWindow(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	content, _ := f.tt.AccessByRole(ui.RoleMain, "")
	if _, ok := f.tt.AccessByRole(ui.RoleNavigation, "Navigation"); !ok || !f.tt.HasText("Mail sidebar") {
		t.Fatalf("the sidebar must show at 1280; texts %q", f.tt.Texts())
	}
	args := f.mailPanes[0].args
	if args.SidebarCollapsed == nil || args.ToggleSidebar == nil || args.SidebarCollapsed() {
		t.Fatal("the pane must be able to read and toggle the sidebar, which starts shown")
	}

	if err := f.tt.Click("Hide sidebar"); err != nil {
		t.Fatalf("collapse: %v", err)
	}
	if !f.w.SidebarCollapsed() || !args.SidebarCollapsed() {
		t.Fatal("the workspace and the pane must both see the collapsed sidebar")
	}
	if _, ok := f.tt.AccessByRole(ui.RoleNavigation, "Navigation"); ok || f.tt.HasText("Mail sidebar") {
		t.Fatal("a collapsed sidebar must not be built")
	}
	wider, _ := f.tt.AccessByRole(ui.RoleMain, "")
	if wider.Bounds.W != content.Bounds.W+components.ExpandedPaneWidth {
		t.Fatalf("content width %v after collapsing, want %v", wider.Bounds.W, content.Bounds.W+components.ExpandedPaneWidth)
	}
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Show sidebar"); !ok {
		t.Fatal("the toggle must offer Show sidebar")
	}

	args.ToggleSidebar()
	f.tt.Frame()
	if f.w.SidebarCollapsed() || !f.tt.HasText("Mail sidebar") {
		t.Fatal("the pane's own toggle must bring the sidebar back")
	}
}

func TestSidebarToggleOpensTheDrawerInACompactWindow(t *testing.T) {
	f := newShellFixture(t, 640, 720)
	f.openMail(t)
	args := f.mailPanes[0].args
	if !args.SidebarCollapsed() {
		t.Fatal("a compact window has no sidebar beside the content")
	}
	args.ToggleSidebar()
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); !ok {
		t.Fatal("ToggleSidebar must open the drawer in a compact window")
	}
	if f.w.SidebarCollapsed() {
		t.Fatal("opening the drawer must not change the user's collapse choice")
	}
	f.tt.Key(0, ui.KeyEscape)
	if _, ok := f.tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); ok {
		t.Fatal("Escape must close the drawer")
	}
}

func TestSettingsDialogLeavesThePaneUnderItAloneWhenItCloses(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	pane := f.mailPanes[0]

	for _, closeIt := range []struct {
		name string
		do   func() error
	}{
		{"close button", func() error { return f.tt.Click("Close settings") }},
		{"Escape", func() error { f.tt.Key(0, ui.KeyEscape); return nil }},
		{"scrim", func() error { f.tt.ClickAt(ui.Point{X: 5, Y: 400}); return nil }},
	} {
		if err := f.tt.Click("Settings"); err != nil {
			t.Fatalf("%s: open Settings: %v", closeIt.name, err)
		}
		if f.w.Destination() != DestinationSettings {
			t.Fatalf("%s: destination = %v while the dialog is open, want Settings", closeIt.name, f.w.Destination())
		}
		if err := closeIt.do(); err != nil {
			t.Fatalf("%s: %v", closeIt.name, err)
		}
		if f.w.Destination() != DestinationMail {
			t.Fatalf("%s: destination = %v after closing, want Mail", closeIt.name, f.w.Destination())
		}
		if len(f.mailPanes) != 1 || f.w.activePane != FeaturePane(pane) || pane.closed.Load() {
			t.Fatalf("%s: closing the dialog reloaded or closed the pane under it (%d panes built)", closeIt.name, len(f.mailPanes))
		}
		if f.opener.openCalls.Load() != 1 {
			t.Fatalf("%s: sessions opened = %d, want the one session reused", closeIt.name, f.opener.openCalls.Load())
		}
	}
}

func TestSettingsDialogClosesToTheCalendarPaneThatWasUnderIt(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.Key2)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationCalendar }, "Calendar")
	f.tt.Key(ui.Cmd, ui.KeyComma)
	if f.w.Destination() != DestinationSettings {
		t.Fatalf("Cmd+, destination = %v, want Settings", f.w.Destination())
	}
	if err := f.tt.Click("Close settings"); err != nil {
		t.Fatal(err)
	}
	if f.w.Destination() != DestinationCalendar {
		t.Fatalf("closing returned to %v, want the Calendar that was under the dialog", f.w.Destination())
	}
}

func TestSettingsDialogWithNoPaneUnderItClosesToMail(t *testing.T) {
	for name, closeIt := range map[string]func(f *shellFixture){
		"Escape":       func(f *shellFixture) { f.tt.Key(0, ui.KeyEscape) },
		"scrim":        func(f *shellFixture) { f.tt.ClickAt(ui.Point{X: 5, Y: 400}) },
		"close button": func(f *shellFixture) { closeSettingsToMail(t, f.tt) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newShellFixture(t, 1280, 800)
			if f.w.activePane != nil || f.w.Destination() != DestinationSettings {
				t.Fatal("the launch state has the dialog and no pane")
			}
			waitLaunchSession(t, f.tt)
			closeIt(f)
			waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && f.w.activePane != nil }, "Mail after closing")
		})
	}
}

func TestSettingsDialogCannotBeClosedWithoutAnAccount(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewDisconnected})
	tt := newTester(t, w.Build, 1280, 800)
	btn, ok := tt.AccessByRole(ui.RoleButton, "Close settings")
	if !ok || !btn.Disabled {
		t.Fatalf("close button = %+v (ok=%t), want disabled with no account", btn, ok)
	}
	tt.Key(0, ui.KeyEscape)
	tt.ClickAt(ui.Point{X: 5, Y: 400})
	tt.Key(ui.Cmd, ui.KeyComma)
	w.CloseSettings()
	if w.Destination() != DestinationSettings {
		t.Fatalf("destination = %v, want the dialog to stay on Settings", w.Destination())
	}
	if !tt.HasText("Microsoft 365") {
		t.Fatalf("Accounts must stay reachable and offer a provider; texts %q", tt.Texts())
	}
}

func TestSettingsDialogCannotBeClosedWhileASessionIsOpening(t *testing.T) {
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	opener.mu.Lock()
	opener.openStarted = make(chan struct{}, 1)
	opener.openGate = make(chan struct{})
	opener.mu.Unlock()
	tt := newTester(t, w.Build, 1280, 800)
	<-opener.openStarted
	if !w.opening {
		t.Fatal("expected the launch session open to be in flight")
	}
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, "Close settings"); !ok || !btn.Disabled {
		t.Fatalf("close button = %+v (ok=%t), want disabled while the session opens", btn, ok)
	}
	tt.Key(0, ui.KeyEscape)
	w.CloseSettings()
	if w.Destination() != DestinationSettings {
		t.Fatalf("destination = %v while opening, want the dialog to stay", w.Destination())
	}
	close(opener.openGate)
	waitWorkspaceUntil(t, tt, func() bool { return !w.opening && w.Session() != nil }, "session open")
	tt.Key(0, ui.KeyEscape)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Escape closes to Mail once the open ends")
}

func TestSettingsShortcutsWorkOverTheOpenDialog(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.KeyComma)
	if f.w.Destination() != DestinationSettings {
		t.Fatalf("Cmd+, did not open Settings: %v", f.w.Destination())
	}
	f.tt.Key(ui.Cmd, ui.KeyComma)
	if f.w.Destination() != DestinationMail {
		t.Fatalf("Cmd+, again did not close Settings: %v", f.w.Destination())
	}
	if len(f.mailPanes) != 1 {
		t.Fatalf("toggling Settings rebuilt the Mail pane (%d built)", len(f.mailPanes))
	}
	f.tt.Key(ui.Cmd, ui.Key4)
	if f.w.Destination() != DestinationSettings {
		t.Fatal("Cmd+4 did not open Settings")
	}
	f.tt.Key(ui.Cmd, ui.Key1)
	if f.w.Destination() != DestinationMail || len(f.mailPanes) != 1 || f.opener.openCalls.Load() != 1 {
		t.Fatalf("Cmd+1 over the dialog: destination %v, panes %d, opens %d; want Mail reused without a reload",
			f.w.Destination(), len(f.mailPanes), f.opener.openCalls.Load())
	}
}

func TestSettingsDialogKeepsTheMailPaneBlockedWhileItCannotNavigateAway(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	busy := &busyPane{testFeaturePane: f.mailPanes[0]}
	f.w.activePane = busy
	f.tt.Key(ui.Cmd, ui.KeyComma)
	if f.w.Destination() != DestinationMail {
		t.Fatalf("Settings opened over a pane that cannot be left: %v", f.w.Destination())
	}
	if reason := f.w.NavigationDisabledReason(DestinationSettings); reason == "" {
		t.Fatal("the rail's Settings item must say why it is unavailable")
	}
}

type busyPane struct{ *testFeaturePane }

func (busyPane) CanNavigateAway() bool { return false }

func TestStatusToastsShowOverTheWorkspace(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		return &testFeaturePane{name: "Mail", args: args, extra: func() {
			ui.Button("Report a result").OnClick(func() {
				components.ShowStatusToast(components.StatusToastSpec{Kind: components.StatusSuccess, Message: "Synthetic result"})
			})
		}}
	}
	f.openMail(t)
	if err := f.tt.Click("Report a result"); err != nil {
		t.Fatal(err)
	}
	f.tt.Frame()
	if !f.tt.HasText("Synthetic result") {
		t.Fatalf("the feedback host did not show the toast; texts %q", f.tt.Texts())
	}
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Dismiss"); !ok {
		t.Fatal("the toast is not drawn by the workspace's feedback host, which owns its Dismiss button")
	}
}

// captionCenters reads the caption buttons with no dialog over them.
func captionCenters(t *testing.T, width, height float32) map[string]ui.Point {
	t.Helper()
	f := newShellFixture(t, width, height)
	f.openMail(t)
	f.tt.Frame()
	centers := map[string]ui.Point{}
	for _, name := range []string{"Minimize", "Maximize", "Close", "Hide sidebar", "Open navigation"} {
		if btn, ok := f.tt.AccessByRole(ui.RoleButton, name); ok {
			centers[name] = center(btn.Bounds)
		}
	}
	return centers
}

func center(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

func clickCaptionButtons(t *testing.T, tt *ui.Tester, centers map[string]ui.Point, actions *[]string) []string {
	t.Helper()
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		at, ok := centers[name]
		if !ok {
			t.Fatalf("no %s button in the reference title bar", name)
		}
		tt.ClickAt(at)
	}
	return *actions
}

func TestTitleBarCaptionButtonsStayReachableOverADialogThatCannotClose(t *testing.T) {
	want := []string{"minimize", "toggle-maximize", "close"}
	centers := captionCenters(t, 1280, 800)

	t.Run("no account", func(t *testing.T) {
		var actions []string
		w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewDisconnected, WindowControls: WindowControls{
			Minimize:       func() { actions = append(actions, "minimize") },
			ToggleMaximize: func() { actions = append(actions, "toggle-maximize") },
			Close:          func() { actions = append(actions, "close") },
		}})
		tt := newTester(t, w.Build, 1280, 800)
		if btn, ok := tt.AccessByRole(ui.RoleButton, "Close settings"); !ok || !btn.Disabled {
			t.Fatalf("close button = %+v (ok=%t), want the dialog unable to close", btn, ok)
		}
		if got := clickCaptionButtons(t, tt, centers, &actions); !slices.Equal(got, want) {
			t.Fatalf("window actions = %v, want one click each to run %v", got, want)
		}
		if w.Destination() != DestinationSettings {
			t.Fatalf("destination = %v, want Settings to stay", w.Destination())
		}
	})

	t.Run("session opening", func(t *testing.T) {
		w, opener, _, _ := newConnectedTestWorkspace(t, false)
		opener.mu.Lock()
		opener.openStarted = make(chan struct{}, 1)
		opener.openGate = make(chan struct{})
		opener.mu.Unlock()
		var actions []string
		w.controls = WindowControls{
			Minimize:       func() { actions = append(actions, "minimize") },
			ToggleMaximize: func() { actions = append(actions, "toggle-maximize") },
			Close:          func() { actions = append(actions, "close") },
		}
		tt := newTester(t, w.Build, 1280, 800)
		<-opener.openStarted
		tt.Frame()
		if got := clickCaptionButtons(t, tt, centers, &actions); !slices.Equal(got, want) {
			t.Fatalf("window actions = %v, want one click each to run %v", got, want)
		}
		close(opener.openGate)
		waitWorkspaceUntil(t, tt, func() bool { return !w.opening && w.Session() != nil }, "session open")
	})
}

func TestTitleBarCloseQuitsTheWindowInOneClickOverADialogThatCanClose(t *testing.T) {
	centers := captionCenters(t, 1280, 800)
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.KeyComma)
	f.tt.Frame()
	if f.w.Destination() != DestinationSettings || !f.w.canCloseSettings() {
		t.Fatalf("want a closable Settings dialog, destination = %v", f.w.Destination())
	}
	at := centers["Close"]
	f.tt.ClickAt(at)
	if !slices.Equal(f.actions, []string{"close"}) {
		t.Fatalf("window actions = %v, want the window's Close in one click", f.actions)
	}
	if f.w.Destination() != DestinationSettings {
		t.Fatalf("destination = %v, the click must not merely dismiss Settings", f.w.Destination())
	}
}

func TestSidebarToggleDoesNothingWhileSettingsIsOpen(t *testing.T) {
	centers := captionCenters(t, 1280, 800)
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.KeyComma)
	f.tt.Frame()
	// The title names the pane under the dialog, so the bar is checked for the
	// toggle itself and not by pixels.
	if info, ok := f.tt.AccessByRole(ui.RoleButton, "Hide sidebar"); ok {
		t.Fatalf("the toggle is shown over the Settings dialog: %+v", info)
	}
	if at, ok := centers["Hide sidebar"]; ok {
		f.tt.ClickAt(at)
	} else {
		t.Fatal("no sidebar toggle in the reference title bar")
	}
	f.w.ToggleSidebar()
	if f.w.SidebarCollapsed() {
		t.Fatal("the sidebar toggled behind the Settings dialog")
	}

	compact := newShellFixture(t, 800, 700)
	compact.openMail(t)
	compact.tt.Key(ui.Cmd, ui.KeyComma)
	compact.tt.Frame()
	compact.w.ToggleSidebar()
	if compact.w.drawerOpen {
		t.Fatal("the navigation drawer opened behind the Settings dialog")
	}
}

func TestPermissionReviewStillSurfacesAccountsInTheDialog(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.w.reviewPermission(appaccount.PermissionMailReadWrite)
	f.tt.Frame()
	if f.w.Destination() != DestinationSettings || f.w.Settings().State().Section() != uisettings.SectionAccounts {
		t.Fatalf("permission review shows %v / %v, want Settings > Accounts", f.w.Destination(), f.w.Settings().State().Section())
	}
	if f.w.activePane != nil {
		t.Fatal("the permission review must close the pane under the dialog")
	}
	var closed atomic.Bool
	closed.Store(f.mailPanes[0].closed.Load())
	if !closed.Load() {
		t.Fatal("the pane under the dialog was left open")
	}
}

// The title bar behind the Settings dialog keeps naming the page under it,
// whichever page that is. Only with no page behind it does it say Settings.
func TestTitleBarKeepsThePageUnderTheSettingsDialog(t *testing.T) {
	for _, tc := range []struct {
		key  ui.Key
		dest Destination
		want string
	}{
		{ui.Key1, DestinationMail, "Mail"},
		{ui.Key2, DestinationCalendar, "Calendar"},
		{ui.Key3, DestinationAddressBook, "Address Book"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			f := newShellFixture(t, 1280, 800)
			f.w.contactsFactory = func(args FeatureViewArgs) FeaturePane {
				return &testFeaturePane{name: "Address Book", args: args}
			}
			f.openMail(t)
			f.tt.Key(ui.Cmd, tc.key)
			waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == tc.dest && f.w.activePane != nil }, tc.want)
			f.tt.Key(ui.Cmd, ui.Key4)
			if f.w.Destination() != DestinationSettings {
				t.Fatalf("destination = %v, want Settings", f.w.Destination())
			}
			if got := f.title(t); got != tc.want {
				t.Errorf("title with Settings opened from %s = %q, want %q", tc.want, got, tc.want)
			}
		})
	}
}
