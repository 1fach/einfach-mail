package settings

import (
	"errors"
	"fmt"
	"image/color"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type settingsHarness struct {
	view     *View
	vibrancy []bool
	closes   int
	// blocked keeps the dialog from closing.
	blocked bool
	// titleBar draws a window title bar above the dialog, which then starts
	// below it. noDialog leaves the dialog out, to read the bar's layout.
	titleBar, noDialog bool
	titleClicks        []string
}

func newSettingsHarness(store SettingsStore) *settingsHarness {
	state := NewState(store)
	h := &settingsHarness{view: NewView(state)}
	state.SetVibrancyHandler(func(enabled bool) {
		h.vibrancy = append(h.vibrancy, enabled)
	})
	return h
}

// build is a shell of a sidebar and a content pane under the Settings dialog.
func (h *settingsHarness) build() {
	h.view.State().Apply()
	spec := components.ShellSpec{
		TranslucentNav: h.view.State().Settings().TranslucentNav,
		Navigation:     func(components.NavigationMode) { ui.Text("Workspace sidebar") },
		Content:        func(components.NavigationMode) { ui.Text("Workspace content") },
	}
	var inset float32
	if h.titleBar {
		inset = theme.Scaled(theme.TitleBarHeight)
		spec.TitleBar = func(components.NavigationMode) {
			components.TitleBar(components.TitleBarSpec{
				ID:         "test-title-bar",
				Title:      "Einfach Mail",
				OnMinimize: func() { h.titleClicks = append(h.titleClicks, "minimize") },
				OnMaximize: func() { h.titleClicks = append(h.titleClicks, "maximize") },
				OnClose:    func() { h.titleClicks = append(h.titleClicks, "close") },
			})
		}
	}
	components.Shell(spec)
	if h.noDialog {
		return
	}
	h.view.BuildDialog(DialogSpec{
		CanClose: !h.blocked,
		OnClose:  func() { h.closes++ },
		TopInset: inset,
	})
}

// cardPixel is a point inside the dialog's panel that no control covers at
// 1280x800, below the last section's content.
const cardPixelX, cardPixelY = 1040, 700

func TestAppearanceStateDefaultsAndLoadFallback(t *testing.T) {
	t.Parallel()

	s := NewState(NewMemoryStore(AppearanceSettings{}))
	if got := s.Settings(); got != (AppearanceSettings{Theme: ThemeSystem, TranslucentNav: false}) {
		t.Fatalf("default settings = %+v, want System + opaque", got)
	}
	if s.Notice() != NoticeNone {
		t.Fatalf("default notice = %v, want NoticeNone", s.Notice())
	}

	failing := NewMemoryStore(AppearanceSettings{Theme: ThemeDark, TranslucentNav: true})
	failing.SetLoadError(errors.New("unreadable"))
	loaded := NewState(failing)
	if loaded.Settings() != (AppearanceSettings{}) {
		t.Fatalf("load failure settings = %+v, want defaults", loaded.Settings())
	}
	if loaded.Notice() != NoticeLoadFailed {
		t.Fatalf("load failure notice = %v, want NoticeLoadFailed", loaded.Notice())
	}
	if failing.Saves() != 0 {
		t.Fatalf("load failure must not overwrite stored settings, saves=%d", failing.Saves())
	}

	nilStore := NewState(nil)
	if nilStore.Notice() != NoticeLoadFailed {
		t.Fatalf("nil store notice = %v, want NoticeLoadFailed", nilStore.Notice())
	}
}

func TestAppearanceStateChangeAndSaveFailureRetention(t *testing.T) {
	t.Parallel()

	store := NewMemoryStore(AppearanceSettings{})
	state := NewState(store)

	if state.Change(AppearanceSettings{}) {
		t.Fatal("unchanged settings without notice should return false")
	}
	if store.Saves() != 0 {
		t.Fatalf("unchanged settings saved %d times", store.Saves())
	}

	store.SetSaveError(errors.New("disk full"))
	if !state.ChangeTheme(ThemeDark) {
		t.Fatal("theme change should report state changed")
	}
	if state.Settings().Theme != ThemeDark {
		t.Fatalf("session theme = %v, want Dark", state.Settings().Theme)
	}
	if state.Notice() != NoticeSaveFailed {
		t.Fatalf("save failure notice = %v, want NoticeSaveFailed", state.Notice())
	}

	// Clearing the error and changing again clears the notice and persists.
	store.SetSaveError(nil)
	if !state.ChangeTranslucentNav(true) {
		t.Fatal("translucent change should report state changed")
	}
	if state.Notice() != NoticeNone {
		t.Fatalf("notice after recovery = %v, want NoticeNone", state.Notice())
	}
	saved, err := store.Load()
	if err != nil {
		t.Fatalf("reload saved settings: %v", err)
	}
	if saved != (AppearanceSettings{Theme: ThemeDark, TranslucentNav: true}) {
		t.Fatalf("saved settings = %+v, want Dark + TranslucentNav", saved)
	}
}

func TestThemeSelectorSwitchesLiveAndFollowsSystemWhenSelected(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	h := newSettingsHarness(store)
	tt := ui.NewTester(h.build, 1280, 800)

	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click Dark: %v", err)
	}
	if h.view.State().Settings().Theme != ThemeDark {
		t.Fatalf("theme = %v, want Dark", h.view.State().Settings().Theme)
	}
	if got := tt.Image().RGBAAt(cardPixelX, cardPixelY); !sameRGB(got, theme.Dark().Card) {
		t.Fatalf("dialog pixel in Dark = %+v, want %+v", got, theme.Dark().Card)
	}

	if err := tt.Click("Light"); err != nil {
		t.Fatalf("click Light: %v", err)
	}
	if h.view.State().Settings().Theme != ThemeLight {
		t.Fatalf("theme = %v, want Light", h.view.State().Settings().Theme)
	}
	if got := tt.Image().RGBAAt(cardPixelX, cardPixelY); !sameRGB(got, theme.Light().Card) {
		t.Fatalf("dialog pixel in Light = %+v, want %+v", got, theme.Light().Card)
	}

	if err := tt.Click("System"); err != nil {
		t.Fatalf("click System: %v", err)
	}
	tt.SetDark(true)
	if got := tt.Image().RGBAAt(cardPixelX, cardPixelY); !sameRGB(got, theme.Dark().Card) {
		t.Fatalf("System theme did not follow SetDark(true): %+v", got)
	}
	tt.SetDark(false)
	if got := tt.Image().RGBAAt(cardPixelX, cardPixelY); !sameRGB(got, theme.Light().Card) {
		t.Fatalf("System theme did not follow SetDark(false): %+v", got)
	}
}

func TestTranslucentNavToggleIsOffByDefaultAndAppliesLive(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	h := newSettingsHarness(store)
	tt := ui.NewTester(h.build, 1280, 800)
	tt.SetVibrancy(true)
	tt.Frame()

	if err := tt.Click("Experimental"); err != nil {
		t.Fatalf("open Experimental section: %v", err)
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	if !ok {
		t.Fatalf("missing translucent navigation switch; texts %q", tt.Texts())
	}
	if sw.Checked {
		t.Fatal("translucent navigation switch must be off by default")
	}
	if alpha := tt.Image().RGBAAt(10, 600).A; alpha != 255 {
		t.Fatalf("nav pixel alpha when off = %d, want 255", alpha)
	}

	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	sw, _ = tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	if !sw.Checked {
		t.Fatal("translucent navigation switch did not turn on")
	}
	if len(h.vibrancy) != 1 || !h.vibrancy[0] {
		t.Fatalf("vibrancy callback history = %v, want [true]", h.vibrancy)
	}
	if navAlpha := tt.Image().RGBAAt(10, 600).A; navAlpha >= 255 {
		t.Fatalf("nav pixel alpha when translucent = %d, want < 255", navAlpha)
	}
	if contentAlpha := tt.Image().RGBAAt(1250, 600).A; contentAlpha != 255 {
		t.Fatalf("content pixel alpha = %d, want opaque 255", contentAlpha)
	}

	// Space toggles the focused switch back off.
	tt.Key(0, ui.KeySpace)
	sw, _ = tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	if sw.Checked {
		t.Fatal("Space did not toggle translucent navigation switch off")
	}
	if len(h.vibrancy) != 2 || h.vibrancy[1] {
		t.Fatalf("vibrancy callback history = %v, want [true, false]", h.vibrancy)
	}
	if navAlpha := tt.Image().RGBAAt(10, 600).A; navAlpha != 255 {
		t.Fatalf("nav pixel alpha after turning off = %d, want 255", navAlpha)
	}
}

func TestSaveFailureBannerContrastAndRetentionInLightAndDark(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		pick string
	}{
		{name: "light", dark: false, pick: "Light"},
		{name: "dark", dark: true, pick: "Dark"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore(AppearanceSettings{Theme: ThemeSystem})
			store.SetSaveError(errors.New("read-only filesystem"))
			h := newSettingsHarness(store)
			tt := ui.NewTesterWith(h.build, 1280, 800, ui.TesterOptions{Dark: tc.dark})

			if err := tt.Click(tc.pick); err != nil {
				t.Fatalf("click %s: %v", tc.pick, err)
			}
			tt.Frame() // extra frame verifies the banner is retained across builds

			alert, ok := tt.AccessByRole(ui.RoleAlert, NoticeSaveFailed.Message())
			if !ok {
				t.Fatalf("missing save-failure alert InfoBar; texts %q", tt.Texts())
			}

			p := theme.For(tc.dark)
			colors := p.StatusColors(theme.ToneError)
			fill := colors.Background.Over(p.Content)

			borderPx := tt.Image().RGBAAt(int(alert.Bounds.X+alert.Bounds.W/2), int(alert.Bounds.Y))
			if !sameRGB(borderPx, colors.Border) {
				t.Errorf("alert border pixel = %+v, want destructive border %+v", borderPx, colors.Border)
			}
			if got := theme.ContrastRatio(colors.Text, fill); got < 4.5 {
				t.Errorf("save-failure text contrast = %.2f:1, want >= 4.5", got)
			}
			if got := theme.ContrastRatio(colors.Border, fill); got < 3.0 {
				t.Errorf("save-failure border contrast = %.2f:1, want >= 3.0", got)
			}
		})
	}
}

func TestSettingsResponsiveLayoutsAndKeyboardNavigation(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	h := newSettingsHarness(store)
	tt := ui.NewTester(h.build, 1280, 800)

	// Switch to compact width and switch to Experimental via compact tab bar.
	tt.SetSize(640, 720)
	if err := tt.Click("Experimental"); err != nil {
		t.Fatalf("click compact Experimental tab: %v", err)
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	if !ok {
		t.Fatalf("missing switch in compact mode; texts %q", tt.Texts())
	}
	if sw.Bounds.X+sw.Bounds.W > 640 {
		t.Fatalf("switch overflows 640px viewport: %+v", sw.Bounds)
	}

	// Keyboard Space toggles the focused switch.
	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("click compact Appearance tab: %v", err)
	}
	tt.SetSize(1280, 800)

	// Tab to the radio group and change selection with Right arrow.
	reached := false
	for range 12 {
		tt.Key(0, ui.KeyTab)
		if tt.Focused("System") {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatal("Tab did not reach System appearance radio")
	}
	tt.Key(0, ui.KeyRight)
	if h.view.State().Settings().Theme != ThemeLight {
		t.Fatalf("Right arrow in radio group selected %v, want Light", h.view.State().Settings().Theme)
	}
}

func newAccountsHarness(store SettingsStore) *settingsHarness {
	h := newSettingsHarness(store)
	clicks := 0
	h.view.SetAccountsSection(AccountsSection{
		BuildBody: func() {
			ui.Text("Embedded accounts body")
			// TODO(mygo 1.0): this handler changes clicks, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Count click").Key("accounts-test-action").OnClick(func() {
				clicks++
			})
			ui.Textf("Accounts clicks %d", clicks)
		},
	})
	return h
}

func TestAccountsSectionIsHiddenUntilMounted(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	h.view.State().SetSection(SectionAccounts)
	tt := ui.NewTester(h.build, 1280, 800)

	if _, ok := tt.AccessByRole(ui.RoleButton, "Accounts"); ok {
		t.Fatal("Accounts section must not be listed before SetAccountsSection")
	}
	if _, ok := tt.AccessByRole(ui.RoleHeading, "Appearance"); !ok {
		t.Fatalf("unmounted Accounts selection should fall back to Appearance; texts %q", tt.Texts())
	}
}

func TestAccountsSectionEmbedsTheHostBody(t *testing.T) {
	h := newAccountsHarness(NewMemoryStore(AppearanceSettings{}))
	h.view.State().SetSection(SectionAccounts)
	tt := ui.NewTester(h.build, 1280, 800)

	var order []string
	for _, node := range tt.AccessAll() {
		switch node.Name {
		case "Accounts", "Appearance", "Notifications", "Experimental":
			if node.Role == ui.RoleButton {
				order = append(order, node.Name)
			}
		}
	}
	if got := fmt.Sprint(order); got != "[Accounts Appearance Notifications Experimental]" {
		t.Fatalf("sidebar order = %v, want [Accounts Appearance Notifications Experimental]", order)
	}
	if !tt.HasText("Embedded accounts body") || !tt.HasText("Accounts clicks 0") {
		t.Fatalf("missing embedded body; texts %q", tt.Texts())
	}
	if tt.HasText(NoticeLoadFailed.Message()) || tt.HasText(NoticeSaveFailed.Message()) {
		t.Fatalf("appearance notices must not appear in Accounts; texts %q", tt.Texts())
	}

	if err := tt.Click("Count click"); err != nil {
		t.Fatalf("click embedded action: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Accounts clicks 1") {
		t.Fatalf("embedded body did not follow its own state; texts %q", tt.Texts())
	}
}

func TestAccountsSectionKeepsAppearanceNoticeOutOfAccountsPage(t *testing.T) {
	h := newAccountsHarness(nil)
	h.view.State().SetSection(SectionAccounts)
	tt := ui.NewTester(h.build, 1280, 800)
	if tt.HasText(NoticeLoadFailed.Message()) {
		t.Fatalf("load-failed notice leaked into Accounts; texts %q", tt.Texts())
	}
	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("open Appearance: %v", err)
	}
	if !tt.HasText(NoticeLoadFailed.Message()) {
		t.Fatalf("load-failed notice missing on Appearance; texts %q", tt.Texts())
	}
}

func TestNarrowDialogSwitchesAcrossAllSectionsWithTheSectionStrip(t *testing.T) {
	h := newAccountsHarness(NewMemoryStore(AppearanceSettings{}))
	h.view.State().SetSection(SectionAccounts)
	tt := ui.NewTester(h.build, 640, 720)

	for _, tc := range []struct {
		tab  string
		want Section
		text string
	}{
		{"Appearance", SectionAppearance, "Light"},
		{"Experimental", SectionExperimental, "Translucent navigation pane"},
		{"Accounts", SectionAccounts, "Embedded accounts body"},
	} {
		tab, ok := tt.AccessByRole(ui.RoleTab, tc.tab)
		if !ok {
			t.Fatalf("missing compact %s tab; texts %q", tc.tab, tt.Texts())
		}
		if tab.Bounds.X+tab.Bounds.W > 640 {
			t.Fatalf("%s tab overflows 640px viewport: %+v", tc.tab, tab.Bounds)
		}
		if err := tt.Click(tc.tab); err != nil {
			t.Fatalf("click compact %s tab: %v", tc.tab, err)
		}
		if got := h.view.State().Section(); got != tc.want {
			t.Fatalf("after %s tab section = %v, want %v", tc.tab, got, tc.want)
		}
		if !tt.HasText(tc.text) {
			t.Fatalf("after %s tab missing %q; texts %q", tc.tab, tc.text, tt.Texts())
		}
	}
}

func sameRGB(got color.RGBA, want style.Color) bool {
	return absDiff(got.R, want.R) <= 2 && absDiff(got.G, want.G) <= 2 && absDiff(got.B, want.B) <= 2
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
