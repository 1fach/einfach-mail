package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appupdates "einfach-mail/internal/application/updates"
	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
	uisettings "einfach-mail/internal/ui/settings"
	uiupdates "einfach-mail/internal/ui/updates"
)

type syntheticUpdateBackend struct {
	eligibility domainupdates.InstallEligibility
	rollback    domainshared.Option[domainupdates.Version]
	pending     appupdates.PendingRelease
	checkErr    error
	checkCalls  atomic.Int32
	relaunch    func(func())
}

func (*syntheticUpdateBackend) CurrentVersion() domainupdates.Version {
	version, _ := domainupdates.ParseVersion("1.0.0")
	return version
}

func (b *syntheticUpdateBackend) Eligibility() domainupdates.InstallEligibility { return b.eligibility }
func (b *syntheticUpdateBackend) ConsumeRolledBackVersion() domainshared.Option[domainupdates.Version] {
	return b.rollback
}

func (b *syntheticUpdateBackend) Check(context.Context) (appupdates.PendingRelease, error) {
	b.checkCalls.Add(1)
	return b.pending, b.checkErr
}

func (b *syntheticUpdateBackend) Relaunch(canceled func()) error {
	b.relaunch(canceled)
	return nil
}

type syntheticRelease struct {
	release domainupdates.AvailableUpdate
	install func(context.Context, func(domainupdates.DownloadProgress)) error
}

func (p syntheticRelease) Release() domainupdates.AvailableUpdate { return p.release }
func (p syntheticRelease) Install(ctx context.Context, progress func(domainupdates.DownloadProgress)) error {
	return p.install(ctx, progress)
}

type updateTestWindow struct {
	shows, closes int
	busy          bool
}

func (w *updateTestWindow) actions() uiupdates.WindowActions {
	return uiupdates.WindowActions{
		Show: func() { w.shows++ }, Close: func() { w.closes++ }, BusyForRestart: func() bool { return w.busy },
	}
}

func updateSettingsTester(t *testing.T, controller *uiupdates.Controller) *ui.Tester {
	t.Helper()
	view := uisettings.NewView(nil)
	view.SetUpdates(controller)
	tester := newTester(t, func() {
		installTheme()
		controller.Attach()
		view.BuildDialog(uisettings.DialogSpec{CanClose: components.Fixed(true)})
	}, 1100, 750)
	t.Cleanup(tester.Close)
	clickWhenReady(t, tester, "Updates")
	return tester
}

func TestUpdatesSettingsEligibilityAndRollback(t *testing.T) {
	version, _ := domainupdates.ParseVersion("2.0.0")
	for _, eligibility := range []domainupdates.InstallEligibility{
		domainupdates.EligibilityPackageManaged, domainupdates.EligibilityDevelopmentBuild, domainupdates.EligibilityUnconfigured,
	} {
		t.Run(eligibility.String(), func(t *testing.T) {
			backend := &syntheticUpdateBackend{eligibility: eligibility, rollback: domainshared.Some(version)}
			controller, err := uiupdates.New(appupdates.Options{Backend: backend}, (&updateTestWindow{}).actions())
			if err != nil {
				t.Fatal(err)
			}
			tt := updateSettingsTester(t, controller)
			if !tt.HasText("Einfach Mail 1.0.0") || tt.HasText("Check for updates") || tt.HasText("Check for updates automatically") {
				t.Fatalf("unexpected ineligible Settings content: %v", tt.Texts())
			}
			if !tt.HasText("Einfach Mail 2.0.0 could not start, so version 1.0.0 was restored.") {
				t.Fatal("missing rollback notice")
			}
			clickWhenReady(t, tt, "Dismiss")
			clickWhenReady(t, tt, "Appearance")
			clickWhenReady(t, tt, "Updates")
			if tt.HasText("Einfach Mail 2.0.0 could not start, so version 1.0.0 was restored.") || backend.checkCalls.Load() != 0 {
				t.Fatal("rollback notice returned or disabled build checked for updates")
			}
		})
	}
}

type updateTestPreferences struct {
	saved chan domainupdates.Preferences
}

func (p *updateTestPreferences) Load(context.Context) (domainupdates.Preferences, error) {
	return domainupdates.Preferences{LastCheckAt: domainshared.Some(time.Now())}, nil
}

func (p *updateTestPreferences) Save(_ context.Context, prefs domainupdates.Preferences) error {
	p.saved <- prefs
	return nil
}

func TestUpdatesSettingsReportsManualCheckErrorAndSavesAutomaticPreference(t *testing.T) {
	backend := &syntheticUpdateBackend{
		eligibility: domainupdates.EligibilitySelfUpdating,
		checkErr:    errors.New("private upstream error https://example.test"),
	}
	prefs := &updateTestPreferences{saved: make(chan domainupdates.Preferences, 1)}
	controller, err := uiupdates.New(appupdates.Options{Backend: backend, PreferencesStore: prefs}, (&updateTestWindow{}).actions())
	if err != nil {
		t.Fatal(err)
	}
	tt := updateSettingsTester(t, controller)
	clickWhenReady(t, tt, "Check for updates")
	const notice = "Could not check for updates. Check your connection and try again."
	waitUntil(t, tt, func() bool { return tt.HasText(notice) }, notice)
	if strings.Contains(strings.Join(tt.Texts(), " "), "example.test") || backend.checkCalls.Load() != 1 {
		t.Fatalf("unexpected check result: %v", tt.Texts())
	}
	clickWhenReady(t, tt, "Check for updates automatically")
	waitUntil(t, tt, func() bool { return len(prefs.saved) == 1 }, "automatic preference saved")
	if saved := <-prefs.saved; !saved.AutomaticChecks {
		t.Fatal("automatic preference was not enabled")
	}
}

func makeSyntheticRelease(t *testing.T, backend *syntheticUpdateBackend) domainupdates.AvailableUpdate {
	t.Helper()
	next, _ := domainupdates.ParseVersion("2.0.0")
	notes := domainupdates.SanitizeReleaseNotes("[Read more](https://example.test)\n![image](https://example.test/image.png)")
	release, err := domainupdates.NewAvailableUpdate(backend.CurrentVersion(), next, notes, domainshared.None[time.Time]())
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestUpdatesDownloadCancelAndExplicitRestart(t *testing.T) {
	backend := &syntheticUpdateBackend{eligibility: domainupdates.EligibilitySelfUpdating}
	var attempts atomic.Int32
	backend.pending = syntheticRelease{
		release: makeSyntheticRelease(t, backend),
		install: func(ctx context.Context, progress func(domainupdates.DownloadProgress)) error {
			if attempts.Add(1) == 1 {
				progress(domainupdates.NewDownloadProgress(1_000_000, 2_000_000))
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		},
	}
	var cancelRelaunch func()
	backend.relaunch = func(canceled func()) { cancelRelaunch = canceled }
	host := &updateTestWindow{}
	sessions := newRestartTestSessions()
	controller, err := uiupdates.New(appupdates.Options{
		Backend: backend, RestartGuard: &desktopUpdates{sessions: sessions, workspace: newMainWindowCloseRig(t).ws},
	}, host.actions())
	if err != nil {
		t.Fatal(err)
	}
	settings := updateSettingsTester(t, controller)
	waitUntil(t, settings, func() bool { return host.shows == 1 }, "background check opened the update window")
	window := newTester(t, func() {
		installTheme()
		controller.BuildWindow(components.TitleBarSpec{})
	}, 520, 440)
	t.Cleanup(window.Close)
	if !window.HasText("Einfach Mail 2.0.0 is available") {
		t.Fatalf("missing release heading: %v", window.Texts())
	}
	if !window.HasText("Read more") || strings.Contains(strings.Join(window.Texts(), " "), "image.png") {
		t.Fatalf("release notes lost their link text or showed an image: %v", window.Texts())
	}
	clickWhenReady(t, window, "Install update")
	pumpUpdateWindows(t, settings, window, func() bool { return window.HasText("1.0 MB of 2.0 MB") }, "download progress")
	clickWhenReady(t, window, "Cancel")
	pumpUpdateWindows(t, settings, window, func() bool { return window.HasText("Install update") }, "cancelled download")
	clickWhenReady(t, window, "Install update")
	pumpUpdateWindows(t, settings, window, func() bool { return window.HasText("Einfach Mail 2.0.0 is ready") }, "install completed")
	if cancelRelaunch != nil {
		t.Fatal("installation restarted the app without an explicit request")
	}
	host.busy = true
	window.Advance(time.Second)
	if restart, ok := window.AccessByRole(ui.RoleButton, "Restart now"); !ok || !restart.Disabled {
		t.Fatal("Restart now was available while a write was active")
	}
	host.busy = false
	window.Advance(time.Second)
	clickWhenReady(t, window, "Restart now")
	if cancelRelaunch == nil || !sessions.BusyForRestart() {
		t.Fatal("explicit restart did not hold the reservation")
	}
	cancelRelaunch()
	pumpUpdateWindows(t, settings, window, func() bool { return window.HasText("Einfach Mail could not restart.") }, "restart cancellation")
	if sessions.BusyForRestart() {
		t.Fatal("a cancelled restart blocked subsequent writes")
	}
}

func pumpUpdateWindows(t *testing.T, settings, window *ui.Tester, done func() bool, message string) {
	t.Helper()
	waitUntil(t, settings, func() bool {
		window.Frame()
		return done()
	}, message)
}

func TestUpdatesLaterAndSkipReturnToSettings(t *testing.T) {
	backend := &syntheticUpdateBackend{eligibility: domainupdates.EligibilitySelfUpdating}
	backend.pending = syntheticRelease{release: makeSyntheticRelease(t, backend)}
	prefs := &updateTestPreferences{saved: make(chan domainupdates.Preferences, 3)}
	host := &updateTestWindow{}
	controller, err := uiupdates.New(appupdates.Options{Backend: backend, PreferencesStore: prefs}, host.actions())
	if err != nil {
		t.Fatal(err)
	}
	settings := updateSettingsTester(t, controller)
	clickWhenReady(t, settings, "Check for updates")
	waitUntil(t, settings, func() bool { return host.shows == 1 }, "manual check opened the update window")
	window := newTester(t, func() {
		installTheme()
		controller.BuildWindow(components.TitleBarSpec{})
	}, 520, 440)
	t.Cleanup(window.Close)

	clickWhenReady(t, window, "Remind me later")
	pumpUpdateWindows(t, settings, window, func() bool { return host.closes == 1 && settings.HasText("Check for updates") }, "later")
	clickWhenReady(t, settings, "Check for updates")
	pumpUpdateWindows(t, settings, window, func() bool { return host.shows == 2 && window.HasText("Skip this version") }, "manual check after deferral")
	clickWhenReady(t, window, "Skip this version")
	pumpUpdateWindows(t, settings, window, func() bool { return host.closes == 2 && settings.HasText("Version 2.0.0 skipped.") }, "version skipped")
	var saved domainupdates.Preferences
	for len(prefs.saved) > 0 {
		saved = <-prefs.saved
	}
	if version, ok := saved.SkippedVersion.Get(); !ok || version.String() != "2.0.0" {
		t.Fatalf("skip preference = %q", version)
	}
}
