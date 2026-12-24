package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/persistence/crypto"
	msgraphprovider "einfach-mail/internal/providers/msgraph/provider"
	uiaccount "einfach-mail/internal/ui/account"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
	"einfach-mail/internal/ui/workspace"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func waitUntil(t *testing.T, tt *ui.Tester, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
}

// clickWhenReady retries until the click lands. Tester.Click sends no input
// while the control is not the target at its point, as during an async layout
// pass. A disabled control is waited out too, because Click reaches it but its
// handler does nothing, as with New mail while the view syncs.
func clickWhenReady(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tt.Frame()
		var err error
		if info, ok := tt.AccessNamed(text); ok && info.Disabled {
			err = fmt.Errorf("ui: %q is disabled", text)
		} else if err = tt.Click(text); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("click %q: %v; texts=%q", text, err, tt.Texts())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestConfigureGraphProvider(t *testing.T) {
	secrets := crypto.NewFakeSecretStore()
	const validUUID = "11111111-2222-4333-8444-555555555555"

	cases := []struct {
		name      string
		env       map[string]string
		wantIssue uiaccount.SetupIssue
	}{
		{
			name:      "default-built-in-config",
			env:       nil,
			wantIssue: uiaccount.SetupIssueNone,
		},
		{
			name:      "override-client-id-only",
			env:       map[string]string{envEntraClientID: validUUID},
			wantIssue: uiaccount.SetupIssueNone,
		},
		{
			name:      "override-callback-port-only",
			env:       map[string]string{envEntraCallbackPort: "49152"},
			wantIssue: uiaccount.SetupIssueNone,
		},
		{
			name:      "valid-desktop-config",
			env:       map[string]string{envEntraClientID: validUUID, envEntraCallbackPort: "49152"},
			wantIssue: uiaccount.SetupIssueNone,
		},
		{
			name:      "empty-client-id-override",
			env:       map[string]string{envEntraClientID: ""},
			wantIssue: uiaccount.SetupIssueInvalidClientID,
		},
		{
			name:      "invalid-client-id",
			env:       map[string]string{envEntraClientID: "not-a-uuid", envEntraCallbackPort: "49152"},
			wantIssue: uiaccount.SetupIssueInvalidClientID,
		},
		{
			name:      "empty-callback-port-override",
			env:       map[string]string{envEntraCallbackPort: ""},
			wantIssue: uiaccount.SetupIssueInvalidCallbackPort,
		},
		{
			name:      "zero-callback-port",
			env:       map[string]string{envEntraClientID: validUUID, envEntraCallbackPort: "0"},
			wantIssue: uiaccount.SetupIssueInvalidCallbackPort,
		},
		{
			name:      "invalid-callback-port",
			env:       map[string]string{envEntraClientID: validUUID, envEntraCallbackPort: "abc"},
			wantIssue: uiaccount.SetupIssueInvalidCallbackPort,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prov, issue, err := configureGraphProvider(mapLookup(tc.env), msgraphprovider.Dependencies{
				Secrets: secrets,
			})
			if err != nil {
				t.Fatalf("configureGraphProvider unexpected error: %v", err)
			}
			if prov == nil {
				t.Fatal("expected non-nil Microsoft Graph provider")
			}
			if issue != tc.wantIssue {
				t.Fatalf("setup issue = %v, want %v", issue, tc.wantIssue)
			}
		})
	}
}

func TestParsePreviewConfig(t *testing.T) {
	cfg, err := parsePreviewConfig(mapLookup(nil))
	if err != nil || cfg.Enabled {
		t.Fatalf("expected disabled preview config by default, got cfg=%+v err=%v", cfg, err)
	}

	cfg, err = parsePreviewConfig(mapLookup(map[string]string{
		envPreviewScenario:    "full-access",
		envPreviewDestination: "calendar",
		envPreviewAppearance:  "dark",
		envPreviewNavSurface:  "translucent",
		envPreviewWindowSize:  "1280x760",
	}))
	if err != nil {
		t.Fatalf("parsePreviewConfig valid input error: %v", err)
	}
	if !cfg.Enabled ||
		cfg.Scenario != workspace.PreviewFullAccess ||
		cfg.InitialDestination != workspace.DestinationCalendar ||
		cfg.InitialSettings.Theme != uisettings.ThemeDark ||
		!cfg.InitialSettings.TranslucentNav ||
		!cfg.HasWindowSize ||
		cfg.WindowWidth != 1280 ||
		cfg.WindowHeight != 760 {
		t.Fatalf("unexpected parsed preview config: %+v", cfg)
	}

	for _, raw := range []string{"", "settings"} {
		dest, err := parsePreviewDestination(raw)
		if err != nil || dest != workspace.DestinationSettings {
			t.Fatalf("parsePreviewDestination(%q) = %v, %v; want Settings", raw, dest, err)
		}
	}

	for _, raw := range []string{"address-book", "contacts"} {
		dest, err := parsePreviewDestination(raw)
		if err != nil || dest != workspace.DestinationAddressBook {
			t.Fatalf("parsePreviewDestination(%q) = %v, %v; want Address Book", raw, dest, err)
		}
	}

	for _, badEnv := range []map[string]string{
		{envPreviewScenario: "unknown-scenario"},
		{envPreviewScenario: "standard", envPreviewDestination: "bogus"},
		{envPreviewScenario: "standard", envPreviewDestination: "accounts"},
		{envPreviewScenario: "standard", envPreviewAppearance: "sepia"},
		{envPreviewScenario: "standard", envPreviewNavSurface: "glassy"},
		{envPreviewScenario: "standard", envPreviewWindowSize: "0x800"},
	} {
		if _, err := parsePreviewConfig(mapLookup(badEnv)); err == nil {
			t.Fatalf("expected error for invalid preview env %v", badEnv)
		}
	}
}

func TestAppearanceSettingsAdapterRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "einfach-mail", "preferences.json")
	adapter := newAppearanceSettingsAdapter(path)

	initial, err := adapter.Load()
	if err != nil {
		t.Fatalf("initial Load error: %v", err)
	}
	if initial != (uisettings.AppearanceSettings{Theme: uisettings.ThemeSystem, TranslucentNav: false}) {
		t.Fatalf("unexpected initial settings: %+v", initial)
	}

	want := uisettings.AppearanceSettings{
		Theme:          uisettings.ThemeDark,
		TranslucentNav: true,
		Notifications:  uisettings.NotificationSenderAndSubject,
	}
	if err := adapter.Save(want); err != nil {
		t.Fatalf("Save error: %v", err)
	}

	reloaded, err := newAppearanceSettingsAdapter(path).Load()
	if err != nil {
		t.Fatalf("reloaded Load error: %v", err)
	}
	if reloaded != want {
		t.Fatalf("reloaded settings = %+v, want %+v", reloaded, want)
	}
}

// A non-empty override that cannot name a file must fail, not fall back to the
// default preferences location.
func TestAppearanceSettingsAdapterRejectsUnusableOverridePath(t *testing.T) {
	adapter := newAppearanceSettingsAdapter("   ")
	if _, err := adapter.Load(); err == nil {
		t.Fatal("Load with an unusable override path succeeded")
	}
	if err := adapter.Save(uisettings.AppearanceSettings{}); err == nil {
		t.Fatal("Save with an unusable override path succeeded")
	}
}

func TestOpenEwsSettingsStoreRejectsUnusableOverridePath(t *testing.T) {
	if store, err := openEwsSettingsStore("   "); err == nil {
		t.Fatalf("openEwsSettingsStore with an unusable override path = %v, want error", store)
	}
}

func TestAppearanceSettingsAdapterMapsEveryNotificationPreference(t *testing.T) {
	t.Parallel()
	for _, pref := range []uisettings.NotificationPreference{
		uisettings.NotificationPrivate, uisettings.NotificationSenderAndSubject, uisettings.NotificationOff,
	} {
		path := filepath.Join(t.TempDir(), "einfach-mail", "preferences.json")
		want := uisettings.AppearanceSettings{Theme: uisettings.ThemeLight, Notifications: pref}
		if err := newAppearanceSettingsAdapter(path).Save(want); err != nil {
			t.Fatalf("Save(%v) error: %v", pref, err)
		}
		got, err := newAppearanceSettingsAdapter(path).Load()
		if err != nil || got != want {
			t.Fatalf("Load() = %+v, %v; want %+v", got, err, want)
		}
	}
}

func TestAppearanceSettingsAdapterKeepsPrivateNotificationsForLegacyFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark","translucent_nav_pane":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := newAppearanceSettingsAdapter(path).Load()
	if err != nil {
		t.Fatalf("Load legacy error: %v", err)
	}
	if got.Notifications != uisettings.NotificationPrivate || got.Theme != uisettings.ThemeDark || !got.TranslucentNav {
		t.Fatalf("legacy settings = %+v, want Dark + translucent + Private", got)
	}
}

func TestBuildProductionWorkspaceClearsNotificationsOnClose(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	backend := &fakeNotificationBackend{supported: true}
	notifier := newDesktopNotifierWith(backend, func() {})
	notifier.markReady()
	ws, cleanup, err := buildProductionWorkspace(productionOptions{
		LookupEnv:              mapLookup(nil),
		Secrets:                crypto.NewFakeSecretStore(),
		DataRoot:               filepath.Join(tmp, "data"),
		EwsSettingsPath:        filepath.Join(tmp, "config", "ews.json"),
		AppearanceSettingsPath: filepath.Join(tmp, "config", "preferences.json"),
		SkipInitialRestore:     true,
		Notifier:               notifier,
	})
	if err != nil {
		t.Fatalf("buildProductionWorkspace error: %v", err)
	}
	defer cleanup()
	ws.Close()
	if backend.cleared != 1 {
		t.Fatalf("closing the workspace cleared notifications %d times, want 1", backend.cleared)
	}
}

func TestBuildProductionWorkspace(t *testing.T) {
	tmp := t.TempDir()
	ws, cleanup, err := buildProductionWorkspace(productionOptions{
		LookupEnv:              mapLookup(nil),
		Secrets:                crypto.NewFakeSecretStore(),
		DataRoot:               filepath.Join(tmp, "data"),
		EwsSettingsPath:        filepath.Join(tmp, "config", "ews.json"),
		AppearanceSettingsPath: filepath.Join(tmp, "config", "preferences.json"),
		SkipInitialRestore:     true,
	})
	if err != nil {
		t.Fatalf("buildProductionWorkspace error: %v", err)
	}
	defer cleanup()

	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight)
	if ws.Destination() != workspace.DestinationSettings {
		t.Fatalf("initial destination = %v, want Settings", ws.Destination())
	}
	if got := ws.Settings().State().Section(); got != uisettings.SectionAccounts {
		t.Fatalf("initial settings section = %v, want Accounts", got)
	}
	if !tt.HasText("Connect Microsoft 365 account") {
		t.Fatalf("expected Microsoft 365 sign-in button with built-in defaults on Accounts page; texts=%q", tt.Texts())
	}
	if !tt.HasText("Exchange Server") {
		t.Fatalf("expected Exchange Server sign-in option alongside Microsoft 365; texts=%q", tt.Texts())
	}

	t.Run("invalid-client-id-override", func(t *testing.T) {
		overrideTmp := t.TempDir()
		overrideWS, overrideCleanup, err := buildProductionWorkspace(productionOptions{
			LookupEnv:              mapLookup(map[string]string{envEntraClientID: "not-a-uuid"}),
			Secrets:                crypto.NewFakeSecretStore(),
			DataRoot:               filepath.Join(overrideTmp, "data"),
			EwsSettingsPath:        filepath.Join(overrideTmp, "config", "ews.json"),
			AppearanceSettingsPath: filepath.Join(overrideTmp, "config", "preferences.json"),
			SkipInitialRestore:     true,
		})
		if err != nil {
			t.Fatalf("buildProductionWorkspace override error: %v", err)
		}
		defer overrideCleanup()

		overrideTester := newTester(t, overrideWS.Build, defaultWindowWidth, defaultWindowHeight)
		if !overrideTester.HasText(uiaccount.SetupIssueInvalidClientID.Message()) {
			t.Fatalf("expected InvalidClientID setup notice on Accounts page; texts=%q", overrideTester.Texts())
		}
		if !overrideTester.HasText("Exchange Server") {
			t.Fatalf("expected Exchange Server sign-in option alongside setup notice; texts=%q", overrideTester.Texts())
		}
	})
}

func TestPreviewWorkspaceEndToEndFlow(t *testing.T) {
	var vibrancyEvents []bool
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationSettings,
		Now:                testNow,
	}, func(enabled bool) {
		vibrancyEvents = append(vibrancyEvents, enabled)
	}, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)

	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight, ui.TesterOptions{Now: testNow})
	if !tt.HasText("Einfach Mail Preview") {
		t.Fatalf("expected connected preview account on Settings > Accounts; texts=%q", tt.Texts())
	}

	clickWhenReady(t, tt, "Close settings")
	waitUntil(t, tt, func() bool {
		return ws.Destination() == workspace.DestinationMail && tt.HasText("Q4 release checklist")
	}, "Mail preview messages rendered")

	clickWhenReady(t, tt, "Q4 release checklist")
	// The list row shows the same preview text, so only Load HTML proves the reader
	// opened.
	waitUntil(t, tt, func() bool {
		return tt.HasText("Please review the pure-Go Linux build checklist before Friday.") && tt.HasText("Load HTML")
	}, "Mail reader opened message body")

	clickWhenReady(t, tt, "Load HTML")
	waitUntil(t, tt, func() bool {
		return tt.HasText("Showing sanitized HTML. Scripts and remote images are blocked.")
	}, "Mail reader rendered sanitized HTML")
	clickWhenReady(t, tt, "Show text")
	waitUntil(t, tt, func() bool {
		return tt.HasText("Please review the pure-Go Linux build checklist before Friday.")
	}, "Mail reader returned to text")

	clickWhenReady(t, tt, "Calendar")
	waitUntil(t, tt, func() bool {
		return ws.Destination() == workspace.DestinationCalendar && tt.HasText("Weekly Team Standup")
	}, "Calendar preview week events rendered")

	clickWhenReady(t, tt, "Agenda")
	if !tt.HasText("Design Review") {
		t.Fatalf("expected Design Review in Calendar Agenda; texts=%q", tt.Texts())
	}

	clickWhenReady(t, tt, "Settings")
	if ws.Destination() != workspace.DestinationSettings {
		t.Fatalf("destination = %v, want Settings", ws.Destination())
	}
	if got := ws.Settings().State().Section(); got != uisettings.SectionAccounts {
		t.Fatalf("settings section = %v, want Accounts to be retained", got)
	}
	if !tt.HasText("Einfach Mail Preview") {
		t.Fatalf("expected connected preview account in Settings > Accounts; texts=%q", tt.Texts())
	}
	clickWhenReady(t, tt, "Appearance")
	clickWhenReady(t, tt, "Dark")
	if ws.Settings().State().Settings().Theme != uisettings.ThemeDark {
		t.Fatalf("expected Dark theme active, got %v", ws.Settings().State().Settings().Theme)
	}

	clickWhenReady(t, tt, "Experimental")
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	if !ok {
		t.Fatalf("missing Translucent navigation pane switch; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	if !ws.Settings().State().Settings().TranslucentNav {
		t.Fatal("expected TranslucentNav enabled after clicking switch")
	}
	if len(vibrancyEvents) == 0 || !vibrancyEvents[len(vibrancyEvents)-1] {
		t.Fatalf("expected vibrancy callback with true, got %v", vibrancyEvents)
	}

	clickWhenReady(t, tt, "Accounts")
	if got := ws.Settings().State().Section(); got != uisettings.SectionAccounts {
		t.Fatalf("settings section = %v, want Accounts", got)
	}
	if !tt.HasText("Einfach Mail Preview") {
		t.Fatalf("expected connected preview account after returning to Accounts; texts=%q", tt.Texts())
	}
}

func TestAddressBookNewMailOpensMailComposerWithRecipient(t *testing.T) {
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationAddressBook,
		Now:                testNow,
	}, func(bool) {}, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)

	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight, ui.TesterOptions{Now: testNow})
	waitUntil(t, tt, func() bool { return tt.HasText("Elena Example") }, "Address Book contacts rendered")
	clickWhenReady(t, tt, "Elena Example")
	clickWhenReady(t, tt, "New mail")
	waitUntil(t, tt, func() bool {
		return ws.Destination() == workspace.DestinationMail && tt.HasText("New message")
	}, "Mail composer opened")

	if _, ok := tt.AccessByRole(ui.RoleComboBox, "To"); !ok {
		t.Fatalf("missing To field; texts=%q", tt.Texts())
	}
	// The contact's address shows as a chip in the To row.
	if _, ok := tt.AccessByRole(ui.RoleButton, "Remove elena@example.test"); !ok {
		t.Errorf("To has no chip for the contact's primary address; texts=%q", tt.Texts())
	}
	// That one address is the whole of it: no other recipient, no text left over.
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "Remove ") && info.Name != "Remove elena@example.test" {
			t.Errorf("an extra recipient %q came with the contact", info.Name)
		}
	}
	if to, _ := tt.AccessByRole(ui.RoleComboBox, "To"); to.Value != "" {
		t.Errorf("To holds the text %q beside the chip", to.Value)
	}
	waitUntil(t, tt, func() bool { return tt.Focused("Subject") }, "Subject focused")
}

func TestMainWindowDrawsItsOwnTitleBar(t *testing.T) {
	opts := mainWindowOptions(1200, 800, "main", true, nil)
	if opts.TitleBarStyle != mygo.TitleBarHidden || !opts.HideWindowButtons {
		t.Fatalf("title bar style %q, hide buttons %v; want a hidden title bar with no system caption buttons", opts.TitleBarStyle, opts.HideWindowButtons)
	}
	if opts.TitleBarHeight != int(theme.TitleBarHeight) {
		t.Fatalf("title bar height = %d, want %d", opts.TitleBarHeight, int(theme.TitleBarHeight))
	}
	if opts.Vibrancy != mygo.VibrancyMica || opts.StateKey != "main" || opts.Width != 1200 || opts.Height != 800 {
		t.Fatalf("window options = %+v", opts)
	}
}

func TestWindowControlsDoNothingBeforeTheWindowExists(t *testing.T) {
	controls := windowControls(func() *mygo.Window { return nil }, newMaximizeState(), newWindowButtonsState())
	controls.Minimize()
	controls.ToggleMaximize()
	controls.Close()
	if controls.IsMaximized() {
		t.Fatal("no window is maximized")
	}
}

func TestVibrancyFor(t *testing.T) {
	tests := []struct {
		name        string
		translucent bool
		want        mygo.Vibrancy
	}{
		{"translucent uses Mica", true, mygo.VibrancyMica},
		{"opaque uses none", false, mygo.VibrancyNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := vibrancyFor(tc.translucent); got != tc.want {
				t.Fatalf("vibrancyFor(%v) = %v, want %v", tc.translucent, got, tc.want)
			}
		})
	}
}

func TestWindowDimensions(t *testing.T) {
	tests := []struct {
		name         string
		cfg          previewConfig
		wantW, wantH int
		wantStateKey string
	}{
		{
			name:         "default keeps persisted main geometry",
			cfg:          previewConfig{},
			wantW:        defaultWindowWidth,
			wantH:        defaultWindowHeight,
			wantStateKey: "main",
		},
		{
			name:         "explicit preview size is not persisted",
			cfg:          previewConfig{HasWindowSize: true, WindowWidth: 640, WindowHeight: 480},
			wantW:        640,
			wantH:        480,
			wantStateKey: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, h, key := windowDimensions(tc.cfg)
			if w != tc.wantW || h != tc.wantH || key != tc.wantStateKey {
				t.Fatalf("windowDimensions = (%d, %d, %q), want (%d, %d, %q)", w, h, key, tc.wantW, tc.wantH, tc.wantStateKey)
			}
		})
	}
}

func TestOpenMailIgnoresMissingWindow(t *testing.T) {
	openMail(nil, nil)
}

type previewHTMLRenderer struct{}

func (*previewHTMLRenderer) Available() bool              { return true }
func (*previewHTMLRenderer) LoadHTML(string, bool) error  { return nil }
func (*previewHTMLRenderer) Clear()                       {}
func (*previewHTMLRenderer) NativeView() ui.NativeWebView { return nil }

func TestWorkspaceFollowsTheDesktopsDarkMode(t *testing.T) {
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationMail,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)
	tt := newTester(t, ws.Build, defaultWindowWidth, defaultWindowHeight, ui.TesterOptions{Now: testNow})
	content := func() uint8 { return tt.Image().RGBAAt(defaultWindowWidth-5, defaultWindowHeight-5).G }
	if light := content(); light < 0xC0 {
		t.Fatalf("content is %#x bright on a light desktop, want a light surface", light)
	}
	tt.SetDark(true)
	if dark := content(); dark > 0x40 {
		t.Fatalf("content is %#x bright after the desktop turned dark, want a dark surface", dark)
	}
	ws.Settings().State().ChangeTheme(uisettings.ThemeLight)
	tt.Frame()
	if chosen := content(); chosen < 0xC0 {
		t.Fatalf("content is %#x bright with Light chosen on a dark desktop, want a light surface", chosen)
	}
}
