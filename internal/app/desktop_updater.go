package app

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	appupdates "einfach-mail/internal/application/updates"
	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

type mygoUpdaterAPI interface {
	Version() string
	IsDev() bool
	Enabled() bool
	PackageManaged() bool
	RolledBack() string
	Check(context.Context) (*mygo.Update, error)
	Install(context.Context, *mygo.Update, func(downloaded, total int64)) error
	Relaunch()
	OnBeforeQuit(func(*mygo.QuitEvent)) (off func())
	OnWillQuit(func(*mygo.QuitEvent)) (off func())
	OnQuitCanceled(func()) (off func())
	OnQuit(func()) (off func())
	RunOnMain(func())
}

type desktopUpdater struct {
	api         mygoUpdaterAPI
	version     domainupdates.Version
	eligibility domainupdates.InstallEligibility
	rollback    sync.Once
}

var _ appupdates.Backend = (*desktopUpdater)(nil)

func newDesktopUpdater() *desktopUpdater {
	return newDesktopUpdaterWith(nativeMyGoUpdater{}, builtWithMyGoUpdates)
}

func newDesktopUpdaterWith(api mygoUpdaterAPI, builtWithUpdates bool) *desktopUpdater {
	version, err := domainupdates.ParseVersion(api.Version())
	isDev := api.IsDev()
	packageManaged := !isDev && api.PackageManaged()
	enabled := !isDev && !packageManaged && builtWithUpdates && api.Enabled()
	eligibility := classifyInstallEligibility(isDev, enabled, builtWithUpdates, packageManaged)
	if err != nil && eligibility.CanSelfUpdate() {
		eligibility = domainupdates.EligibilityUnconfigured
	}
	return &desktopUpdater{api: api, version: version, eligibility: eligibility}
}

func classifyInstallEligibility(isDev, updaterEnabled, builtWithUpdates, packageManaged bool) domainupdates.InstallEligibility {
	switch {
	case isDev:
		return domainupdates.EligibilityDevelopmentBuild
	case packageManaged:
		return domainupdates.EligibilityPackageManaged
	case builtWithUpdates && updaterEnabled:
		return domainupdates.EligibilitySelfUpdating
	default:
		return domainupdates.EligibilityUnconfigured
	}
}

func (d *desktopUpdater) CurrentVersion() domainupdates.Version         { return d.version }
func (d *desktopUpdater) Eligibility() domainupdates.InstallEligibility { return d.eligibility }

func (d *desktopUpdater) ConsumeRolledBackVersion() domainshared.Option[domainupdates.Version] {
	var result domainshared.Option[domainupdates.Version]
	d.rollback.Do(func() {
		version, err := domainupdates.ParseVersion(d.api.RolledBack())
		if err == nil {
			result = domainshared.Some(version)
		}
	})
	return result
}

func (d *desktopUpdater) Check(ctx context.Context) (appupdates.PendingRelease, error) {
	if !d.eligibility.CanSelfUpdate() {
		return nil, appupdates.ErrUpdatesDisabled
	}
	up, err := d.api.Check(ctx)
	if err != nil || up == nil {
		return nil, mapMyGoUpdateError(err, appupdates.ErrOfflineOrUnavailable)
	}
	next, err := domainupdates.ParseVersion(up.Version)
	if err != nil {
		return nil, appupdates.ErrInvalidReleaseData
	}
	var builtAt domainshared.Option[time.Time]
	if !up.Date.IsZero() {
		builtAt = domainshared.Some(up.Date.UTC())
	}
	release, err := domainupdates.NewAvailableUpdate(d.version, next, domainupdates.SanitizeReleaseNotes(up.Notes), builtAt)
	if err != nil {
		return nil, appupdates.ErrInvalidReleaseData
	}
	return &desktopPendingRelease{api: d.api, update: up, release: release}, nil
}

func (d *desktopUpdater) Relaunch(onCanceled func()) error {
	var mu sync.Mutex
	var inBeforeQuit, willQuit, canceled, exited, probeRan, settled bool
	var off [4]func()
	settle := func(invokeCancel bool) {
		mu.Lock()
		if settled {
			mu.Unlock()
			return
		}
		settled = true
		mu.Unlock()
		for _, unregister := range off {
			unregister()
		}
		if invokeCancel {
			onCanceled()
		}
	}

	mu.Lock()
	off = [4]func(){
		d.api.OnBeforeQuit(func(*mygo.QuitEvent) {
			mu.Lock()
			inBeforeQuit, canceled = true, false
			mu.Unlock()
		}),
		d.api.OnWillQuit(func(*mygo.QuitEvent) {
			mu.Lock()
			willQuit = true
			mu.Unlock()
		}),
		d.api.OnQuitCanceled(func() {
			mu.Lock()
			inBeforeQuit, willQuit, canceled = false, false, true
			ran := probeRan
			mu.Unlock()
			if ran {
				settle(true)
			}
		}),
		d.api.OnQuit(func() {
			mu.Lock()
			exited = true
			mu.Unlock()
			settle(false)
		}),
	}
	mu.Unlock()

	d.api.Relaunch()
	// A modal quit handler can drain the FIFO before Relaunch finishes.
	go func() {
		ran := false
		d.api.RunOnMain(func() {
			ran = true
			mu.Lock()
			probeRan = true
			quitting := willQuit || exited
			cancel := canceled || !inBeforeQuit
			mu.Unlock()
			if quitting || cancel {
				settle(!quitting)
			}
		})
		if !ran {
			settle(false)
		}
	}()
	return nil
}

type desktopPendingRelease struct {
	api     mygoUpdaterAPI
	update  *mygo.Update
	release domainupdates.AvailableUpdate
}

func (p *desktopPendingRelease) Release() domainupdates.AvailableUpdate { return p.release }

func (p *desktopPendingRelease) Install(ctx context.Context, onProgress func(domainupdates.DownloadProgress)) error {
	var progress func(int64, int64)
	if onProgress != nil {
		progress = func(downloaded, total int64) {
			onProgress(domainupdates.NewDownloadProgress(downloaded, total))
		}
	}
	return mapMyGoUpdateError(p.api.Install(ctx, p.update, progress), appupdates.ErrInstallFailed)
}

func mapMyGoUpdateError(err, fallback error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mygo.ErrUpdatesDisabled):
		return appupdates.ErrUpdatesDisabled
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return appupdates.ErrOfflineOrUnavailable
	}

	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		// MyGo returns url.Parse failures directly. The HTTP client uses a
		// request method as Op instead, including for EOF and redirect errors.
		if urlErr.Op == "parse" {
			return appupdates.ErrInvalidReleaseData
		}
		return appupdates.ErrOfflineOrUnavailable
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return appupdates.ErrOfflineOrUnavailable
	}
	if _, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		return appupdates.ErrInvalidReleaseData
	}
	if _, ok := errors.AsType[*jsonv2.SemanticError](err); ok {
		return appupdates.ErrInvalidReleaseData
	}

	// MyGo beta.15 leaves these errors untyped. Match HTTP errors before
	// interpreting the diagnostic text, since they include the request URL.
	message := strings.ToLower(err.Error())
	switch {
	case strings.HasPrefix(message, "get "), strings.Contains(message, ": get "),
		strings.Contains(message, "the download stalled"), strings.Contains(message, "refusing the redirect"):
		return appupdates.ErrOfflineOrUnavailable
	case errors.Is(err, io.EOF) && fallback == appupdates.ErrOfflineOrUnavailable:
		return appupdates.ErrInvalidReleaseData
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return appupdates.ErrOfflineOrUnavailable
	case strings.Contains(message, "invalid size "), strings.HasSuffix(message, "updates need https"),
		strings.Contains(message, "incomplete manifest"), strings.Contains(message, "invalid manifest"),
		strings.Contains(message, "has no appimage"):
		return appupdates.ErrInvalidReleaseData
	case strings.Contains(message, "not signed with the app's"), strings.Contains(message, "has no signature2"),
		strings.Contains(message, "verification failed"), strings.Contains(message, "invalid update public key"),
		strings.Contains(message, "cannot check the post-quantum signatures"),
		strings.Contains(message, "has no ") && strings.Contains(message, " signature"):
		return appupdates.ErrSignatureRejected
	case strings.Contains(message, "downloaded ") && strings.Contains(message, " bytes, want "):
		return appupdates.ErrInstallFailed
	default:
		return fallback
	}
}

type nativeMyGoUpdater struct{}

func (nativeMyGoUpdater) Version() string    { return mygo.App.Version() }
func (nativeMyGoUpdater) IsDev() bool        { return mygo.IsDev() }
func (nativeMyGoUpdater) Enabled() bool      { return mygo.Updater.Enabled() }
func (nativeMyGoUpdater) RolledBack() string { return mygo.Updater.RolledBack() }

func (nativeMyGoUpdater) Check(ctx context.Context) (*mygo.Update, error) {
	return mygo.Updater.Check(ctx)
}

func (nativeMyGoUpdater) Install(ctx context.Context, up *mygo.Update, progress func(int64, int64)) error {
	return up.Install(ctx, progress)
}

func (nativeMyGoUpdater) Relaunch() { mygo.App.Relaunch() }

func (nativeMyGoUpdater) OnBeforeQuit(fn func(*mygo.QuitEvent)) (off func()) {
	return mygo.App.OnBeforeQuit(fn)
}

func (nativeMyGoUpdater) OnWillQuit(fn func(*mygo.QuitEvent)) (off func()) {
	return mygo.App.OnWillQuit(fn)
}

func (nativeMyGoUpdater) OnQuit(fn func()) (off func()) { return mygo.App.OnQuit(fn) }
func (nativeMyGoUpdater) RunOnMain(fn func())           { mygo.RunOnMain(fn) }

func (nativeMyGoUpdater) OnQuitCanceled(fn func()) (off func()) {
	return mygo.App.OnQuitCanceled(fn)
}

func (nativeMyGoUpdater) PackageManaged() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return isPackageInstallPath(exe) && !runningFromAppImage(exe)
}

func isPackageInstallPath(exe string) bool {
	return strings.HasPrefix(exe, "/usr/") || strings.HasPrefix(exe, "/opt/")
}

func runningFromAppImage(exe string) bool {
	image, mount := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
	if !filepath.IsAbs(image) || !filepath.IsAbs(mount) {
		return false
	}
	info, err := os.Stat(image)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	// The runtime variables can be inherited by unrelated child processes.
	mount, err = filepath.EvalSymlinks(mount)
	return err == nil && strings.HasPrefix(exe, mount+string(filepath.Separator))
}
