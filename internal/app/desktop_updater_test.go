package app

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo"

	appupdates "einfach-mail/internal/application/updates"
	domainupdates "einfach-mail/internal/domain/updates"
)

type fakeMyGoUpdater struct {
	version       string
	rolledBack    string
	checkResult   *mygo.Update
	checkErr      error
	install       func(context.Context, *mygo.Update, func(int64, int64)) error
	rollbackCalls atomic.Int32
	beforeQuit    func(*mygo.QuitEvent)
	willQuit      func(*mygo.QuitEvent)
	quitCanceled  func()
	quit          func()
	mainQueue     chan func()
	relaunch      func()
	mainStopped   bool
	relaunches    int
	checks        int
}

func (f *fakeMyGoUpdater) Version() string    { return f.version }
func (*fakeMyGoUpdater) IsDev() bool          { return false }
func (*fakeMyGoUpdater) Enabled() bool        { return true }
func (*fakeMyGoUpdater) PackageManaged() bool { return false }

func (f *fakeMyGoUpdater) RolledBack() string {
	f.rollbackCalls.Add(1)
	return f.rolledBack
}

func (f *fakeMyGoUpdater) Check(context.Context) (*mygo.Update, error) {
	f.checks++
	return f.checkResult, f.checkErr
}

func (f *fakeMyGoUpdater) Install(ctx context.Context, up *mygo.Update, progress func(int64, int64)) error {
	return f.install(ctx, up, progress)
}

func (f *fakeMyGoUpdater) Relaunch() {
	f.relaunches++
	f.mainQueue <- f.relaunch
}

func (f *fakeMyGoUpdater) OnBeforeQuit(fn func(*mygo.QuitEvent)) (off func()) {
	f.beforeQuit = fn
	return func() { f.beforeQuit = nil }
}

func (f *fakeMyGoUpdater) OnWillQuit(fn func(*mygo.QuitEvent)) (off func()) {
	f.willQuit = fn
	return func() { f.willQuit = nil }
}

func (f *fakeMyGoUpdater) OnQuitCanceled(fn func()) (off func()) {
	f.quitCanceled = fn
	return func() { f.quitCanceled = nil }
}

func (f *fakeMyGoUpdater) OnQuit(fn func()) (off func()) {
	f.quit = fn
	return func() { f.quit = nil }
}

func (f *fakeMyGoUpdater) RunOnMain(fn func()) {
	if f.mainStopped {
		return
	}
	done := make(chan struct{})
	f.mainQueue <- func() {
		fn()
		close(done)
	}
	<-done
}

func TestClassifyInstallEligibility(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		dev, enabled, tagged, packaged bool
		want                           domainupdates.InstallEligibility
	}{
		{true, false, false, false, domainupdates.EligibilityDevelopmentBuild},
		{true, false, true, false, domainupdates.EligibilityDevelopmentBuild},
		{false, true, true, false, domainupdates.EligibilitySelfUpdating},
		{false, true, true, true, domainupdates.EligibilityPackageManaged},
		{false, false, false, true, domainupdates.EligibilityPackageManaged},
		{false, false, true, false, domainupdates.EligibilityUnconfigured},
		{false, false, false, false, domainupdates.EligibilityUnconfigured},
	} {
		if got := classifyInstallEligibility(tt.dev, tt.enabled, tt.tagged, tt.packaged); got != tt.want {
			t.Errorf("classifyInstallEligibility(%v, %v, %v, %v) = %v, want %v", tt.dev, tt.enabled, tt.tagged, tt.packaged, got, tt.want)
		}
	}
	for path, want := range map[string]bool{
		"/usr/bin/einfach-mail": true, "/opt/einfach-mail/bin/einfach-mail": true,
		"/home/example/einfach-mail": false, "/opt-local/einfach-mail": false,
	} {
		if got := isPackageInstallPath(path); got != want {
			t.Errorf("package install path %q = %v, want %v", path, got, want)
		}
	}
}

func TestDesktopUpdaterNativeUnconfigured(t *testing.T) {
	t.Parallel()
	want := domainupdates.EligibilityUnconfigured
	if mygo.IsDev() {
		want = domainupdates.EligibilityDevelopmentBuild
	}
	if got := newDesktopUpdater().Eligibility(); got != want {
		t.Fatalf("native build eligibility = %v, want %v", got, want)
	}
}

func TestDesktopUpdaterRelaunchOutcome(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		earlierVeto bool
		modal       bool
		veto        bool
		exited      bool
		mainStopped bool
		wantCalls   int
	}{
		{name: "earlier veto then restart", earlierVeto: true},
		{name: "later OnWillQuit listener vetoes", veto: true, wantCalls: 1},
		{name: "exit", exited: true},
		{name: "modal probe then exit", modal: true, exited: true},
		{name: "modal probe then veto", modal: true, veto: true, wantCalls: 1},
		{name: "loop shut down", mainStopped: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				api := &fakeMyGoUpdater{
					version: "1.0", mainQueue: make(chan func(), 3), mainStopped: tt.mainStopped,
				}
				if tt.earlierVeto {
					api.mainQueue <- func() {
						api.beforeQuit(&mygo.QuitEvent{})
						api.quitCanceled()
					}
				}
				calls := 0
				api.relaunch = func() {
					api.beforeQuit(&mygo.QuitEvent{})
					if tt.modal {
						// A modal OnBeforeQuit or OnClose listener drains the queue.
						(<-api.mainQueue)()
						if calls != 0 || api.beforeQuit == nil || api.willQuit == nil ||
							api.quitCanceled == nil || api.quit == nil {
							t.Fatal("probe settled the relaunch during the modal loop")
						}
						if tt.veto {
							api.quitCanceled()
							if calls != 1 {
								t.Fatalf("modal veto called onCanceled %d times, want 1", calls)
							}
							return
						}
					}
					will := &mygo.QuitEvent{}
					api.willQuit(will)
					if tt.exited {
						api.quit()
					}
					if tt.veto {
						will.PreventDefault()
						api.quitCanceled()
					}
				}
				adapter := newDesktopUpdaterWith(api, true)
				if err := adapter.Relaunch(func() { calls++ }); err != nil || api.relaunches != 1 {
					t.Fatalf("Relaunch error = %v, calls = %d", err, api.relaunches)
				}
				if tt.earlierVeto {
					(<-api.mainQueue)()
					if calls != 0 {
						t.Fatal("earlier veto canceled the queued updater restart")
					}
				}
				if !tt.mainStopped {
					(<-api.mainQueue)()
					if !tt.modal {
						(<-api.mainQueue)()
					}
				}
				synctest.Wait()
				if calls != tt.wantCalls || api.beforeQuit != nil || api.willQuit != nil || api.quitCanceled != nil || api.quit != nil {
					t.Fatalf("cancellation calls = %d, want %d, or quit hooks still registered", calls, tt.wantCalls)
				}
			})
		})
	}
}

func TestDesktopUpdaterReleaseAndProgress(t *testing.T) {
	t.Parallel()
	date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("test", 3600))
	raw := &mygo.Update{Version: "v1.1.0", Notes: "Notes\r\n<img src=x>!\u202e[a](x)fixed", Date: date}
	api := &fakeMyGoUpdater{
		version:     "v1.0.0",
		checkResult: raw,
		install: func(_ context.Context, got *mygo.Update, notify func(int64, int64)) error {
			if got != raw {
				t.Fatal("Install did not receive the exact update checked by MyGo")
			}
			if notify != nil {
				notify(3, 5)
				notify(0, 10)
				notify(11, 10)
			}
			return nil
		},
	}
	adapter := newDesktopUpdaterWith(api, true)
	if adapter.CurrentVersion().String() != "1.0.0" || !adapter.Eligibility().CanSelfUpdate() {
		t.Fatal("adapter did not parse current version or classify the installation")
	}
	update, err := adapter.Check(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := update.Release()
	builtAt, ok := got.BuiltAt().Get()
	if got.Version().String() != "1.1.0" || got.Notes().Text() != "Notes\nfixed" || !ok || builtAt != date.UTC() {
		t.Fatalf("unexpected release metadata: %+v", got)
	}
	var progress []domainupdates.DownloadProgress
	if err := update.Install(t.Context(), func(p domainupdates.DownloadProgress) { progress = append(progress, p) }); err != nil {
		t.Fatal(err)
	}
	want := []domainupdates.DownloadProgress{
		domainupdates.NewDownloadProgress(3, 5), domainupdates.NewDownloadProgress(0, 10), domainupdates.NewDownloadProgress(10, 10),
	}
	if len(progress) != len(want) {
		t.Fatalf("progress = %+v, want %+v", progress, want)
	}
	for i := range want {
		if progress[i] != want[i] {
			t.Errorf("progress %d = %+v, want %+v", i, progress[i], want[i])
		}
	}
	if err := update.Install(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if api.relaunches != 0 {
		t.Fatal("install relaunched the app")
	}
}

func TestDesktopUpdaterInvalidVersions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, current, version string
		tagged                 bool
		wantErr                error
	}{
		{"unconfigured", "1.0", "2.0", false, appupdates.ErrUpdatesDisabled},
		{"invalid current", "private/path", "2.0", true, appupdates.ErrUpdatesDisabled},
		{"invalid release", "1.0", "private/path", true, appupdates.ErrInvalidReleaseData},
		{"older release", "1.0", "0.9", true, appupdates.ErrInvalidReleaseData},
		{"identical release", "1.0", "1.0+build", true, appupdates.ErrInvalidReleaseData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			api := &fakeMyGoUpdater{version: tt.current, checkResult: &mygo.Update{Version: tt.version}}
			adapter := newDesktopUpdaterWith(api, tt.tagged)
			if pending, err := adapter.Check(t.Context()); pending != nil || err != tt.wantErr {
				t.Fatalf("Check = %v, %v", pending, err)
			}
			if tt.wantErr == appupdates.ErrUpdatesDisabled && api.checks != 0 {
				t.Fatal("disabled adapter called MyGo")
			}
		})
	}
	adapter := newDesktopUpdaterWith(&fakeMyGoUpdater{version: "1.0"}, true)
	if pending, err := adapter.Check(t.Context()); pending != nil || err != nil {
		t.Fatalf("up-to-date check = %v, %v", pending, err)
	}
}

func TestDesktopUpdaterRedactsErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want error
	}{
		{"disabled", fmt.Errorf("private path: %w", mygo.ErrUpdatesDisabled), appupdates.ErrUpdatesDisabled},
		{"cancelled", fmt.Errorf("private path: %w", context.Canceled), context.Canceled},
		{"timeout", context.DeadlineExceeded, appupdates.ErrOfflineOrUnavailable},
		{"network", &url.Error{Op: "Get", URL: "https://example.invalid", Err: errors.New("connection failed")}, appupdates.ErrOfflineOrUnavailable},
		{"HTTP", errors.New("mygo: checking for updates: GET https://example.invalid: 503"), appupdates.ErrOfflineOrUnavailable},
		{"HTTP signature in URL", errors.New("GET https://example.invalid/signature.tar.gz: 503"), appupdates.ErrOfflineOrUnavailable},
		{"transport EOF", &url.Error{Op: "Get", URL: "https://example.invalid", Err: io.EOF}, appupdates.ErrOfflineOrUnavailable},
		{"transport redirect policy", &url.Error{Op: "Get", URL: "https://example.invalid", Err: errors.New("refusing the redirect")}, appupdates.ErrOfflineOrUnavailable},
		{"empty manifest", fmt.Errorf("mygo: checking for updates: %w", io.EOF), appupdates.ErrInvalidReleaseData},
		{"invalid manifest", errors.New("mygo: checking for updates: incomplete manifest"), appupdates.ErrInvalidReleaseData},
		{"JSON syntax", &jsontext.SyntacticError{}, appupdates.ErrInvalidReleaseData},
		{"JSON schema", &jsonv2.SemanticError{}, appupdates.ErrInvalidReleaseData},
		{"absent signature", errors.New("mygo: checking for updates: the manifest of 2.0 has no signature2: build it with this MyGo"), appupdates.ErrSignatureRejected},
		{"unexpected check error", errors.New("private error from /example/path"), appupdates.ErrOfflineOrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			api := &fakeMyGoUpdater{version: "1.0", checkErr: tt.err}
			if pending, err := newDesktopUpdaterWith(api, true).Check(t.Context()); pending != nil || err != tt.want {
				t.Fatalf("Check = %v, %v; want safe error %v", pending, err, tt.want)
			}
		})
	}
	_, malformedURL := url.Parse("https://example.invalid/%zz")
	for _, tt := range []struct{ err, want error }{
		{malformedURL, appupdates.ErrInvalidReleaseData},
		{errors.New("mygo: installing the update: the update is not signed with the app's key"), appupdates.ErrSignatureRejected},
		{fmt.Errorf("private path: %w", context.Canceled), context.Canceled},
		{errors.New("GET https://example.invalid/archive: 404 Not Found"), appupdates.ErrOfflineOrUnavailable},
		{errors.New("invalid size 0"), appupdates.ErrInvalidReleaseData},
		{errors.New("downloaded 10 bytes, want 20"), appupdates.ErrInstallFailed},
		{errors.New("cannot write next to the app: /example/path"), appupdates.ErrInstallFailed},
	} {
		api := &fakeMyGoUpdater{
			version:     "1.0",
			checkResult: &mygo.Update{Version: "2.0"},
			install:     func(context.Context, *mygo.Update, func(int64, int64)) error { return tt.err },
		}
		pending, err := newDesktopUpdaterWith(api, true).Check(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := pending.Install(t.Context(), nil); err != tt.want {
			t.Errorf("Install error = %v; want safe error %v", err, tt.want)
		}
	}
}

func TestDesktopUpdaterConsumesRollbackOnce(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"v1.1.0", "", "private/path"} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			api := &fakeMyGoUpdater{version: "1.0", rolledBack: raw}
			adapter := newDesktopUpdaterWith(api, true)
			var wg sync.WaitGroup
			var notices atomic.Int32
			for range 8 {
				wg.Go(func() {
					if version, ok := adapter.ConsumeRolledBackVersion().Get(); ok {
						if version.String() != "1.1.0" {
							t.Errorf("unexpected rollback version %q", version)
						}
						notices.Add(1)
					}
				})
			}
			wg.Wait()
			want := int32(0)
			if raw == "v1.1.0" {
				want = 1
			}
			if notices.Load() != want || api.rollbackCalls.Load() != 1 {
				t.Errorf("notices = %d, backend calls = %d", notices.Load(), api.rollbackCalls.Load())
			}
		})
	}
}
