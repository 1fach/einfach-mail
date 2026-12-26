package updates

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

type Options struct {
	Backend          Backend
	PreferencesStore PreferencesStore
	RestartGuard     RestartGuard
	Clock            func() time.Time
	CheckInterval    time.Duration
	// OnChange runs outside the workflow lock. Concurrent operations can notify
	// concurrently. Ignore snapshots with an older Revision than the last one applied.
	OnChange func(domainupdates.Snapshot)
}

type Workflow struct {
	options Options

	prefsMu        sync.Mutex // Serializes saves and their in-memory preference commits.
	mu             sync.Mutex
	state          domainupdates.Snapshot
	pending        PendingRelease
	deferred       []domainupdates.Version
	installAttempt uint64
	skipping       bool
	restartMu      sync.Mutex // Serializes restart dispatch with Close.
	reservation    RestartReservation
	restartAttempt uint64
	closed         bool
}

func NewWorkflow(options Options) (*Workflow, error) {
	if options.Backend == nil {
		return nil, errors.New("an update backend is required")
	}
	if options.Clock == nil {
		options.Clock = time.Now
	}
	if options.CheckInterval <= 0 {
		options.CheckInterval = domainupdates.DefaultCheckInterval
	}
	prefs := domainupdates.DefaultPreferences()
	if options.PreferencesStore != nil {
		var err error
		prefs, err = options.PreferencesStore.Load(context.Background())
		if err != nil {
			return nil, safePreferenceError(err)
		}
	}
	eligibility := options.Backend.Eligibility()
	phase := domainupdates.PhaseDisabled
	if eligibility.CanSelfUpdate() {
		phase = domainupdates.PhaseIdle
	}
	w := &Workflow{
		options: options,
		state: domainupdates.Snapshot{
			Phase:             phase,
			CurrentVersion:    options.Backend.CurrentVersion(),
			Eligibility:       eligibility,
			AutomaticChecks:   prefs.AutomaticChecks,
			LastCheckAt:       prefs.LastCheckAt,
			SkippedVersion:    prefs.SkippedVersion,
			RolledBackVersion: options.Backend.ConsumeRolledBackVersion(),
		},
	}
	return w, nil
}

// Close prevents new restart requests. A queued restart retains its reservation
// until its own cancellation callback runs or the process exits.
func (w *Workflow) Close() {
	w.restartMu.Lock()
	defer w.restartMu.Unlock()
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

func (w *Workflow) Snapshot() domainupdates.Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

func (w *Workflow) IsBackgroundCheckDue() bool {
	return w.backgroundCheckDue(w.Snapshot(), w.options.Clock())
}

func (w *Workflow) backgroundCheckDue(state domainupdates.Snapshot, now time.Time) bool {
	if !state.Eligibility.CanSelfUpdate() || !state.AutomaticChecks {
		return false
	}
	switch state.Phase {
	case domainupdates.PhaseIdle, domainupdates.PhaseUpToDate, domainupdates.PhaseFailed:
		last, ok := state.LastCheckAt.Get()
		return !ok || last.After(now) || now.Sub(last) >= w.options.CheckInterval
	default:
		return false
	}
}

func (w *Workflow) CheckIfDue(ctx context.Context) (domainupdates.Snapshot, error) {
	return w.check(ctx, domainupdates.TriggerBackground, true)
}

func (w *Workflow) Check(ctx context.Context, trigger domainupdates.CheckTrigger) (domainupdates.Snapshot, error) {
	return w.check(ctx, trigger, false)
}

func (w *Workflow) check(ctx context.Context, trigger domainupdates.CheckTrigger, dueOnly bool) (domainupdates.Snapshot, error) {
	now := w.options.Clock()
	w.mu.Lock()
	state := w.state
	switch {
	case dueOnly && !w.backgroundCheckDue(state, now):
		w.mu.Unlock()
		return state, nil
	case !state.Eligibility.CanSelfUpdate():
		w.mu.Unlock()
		return state, ErrUpdatesDisabled
	case trigger == domainupdates.TriggerBackground && !state.AutomaticChecks:
		w.mu.Unlock()
		return state, nil
	case w.busyLocked():
		w.mu.Unlock()
		return state, ErrOperationInProgress
	case ctx.Err() != nil:
		w.mu.Unlock()
		return state, safeOperationError(ctx.Err(), ErrOfflineOrUnavailable)
	}
	previousPending := w.pending
	w.pending = nil
	w.state.Available = domainshared.None[domainupdates.AvailableUpdate]()
	w.state.Trigger = trigger
	w.setPhaseLocked(domainupdates.PhaseChecking)
	w.notifyAndUnlock()

	var pending PendingRelease
	var release domainupdates.AvailableUpdate
	err := ctx.Err()
	if err == nil {
		pending, err = w.options.Backend.Check(ctx)
	}
	if err == nil && errors.Is(ctx.Err(), context.Canceled) {
		err = context.Canceled
	}
	if err == nil && pending != nil {
		release = pending.Release()
		if !release.Version().NewerThan(state.CurrentVersion) {
			err = ErrInvalidReleaseData
		}
	}
	err = safeOperationError(err, ErrOfflineOrUnavailable)

	if err != nil {
		w.mu.Lock()
		w.restoreAfterCheckFailureLocked(state, previousPending, trigger, err)
		return w.notifyAndUnlock(), err
	}

	now = w.options.Clock().UTC()
	w.prefsMu.Lock()
	w.mu.Lock()
	prefs := w.preferencesLocked()
	w.mu.Unlock()
	prefs.LastCheckAt = domainshared.Some(now)
	prefErr := w.savePreferences(ctx, prefs)
	w.mu.Lock()
	w.prefsMu.Unlock()
	if preferencesCommitted(prefErr) {
		w.state.LastCheckAt = prefs.LastCheckAt
	}
	switch {
	case pending == nil && trigger == domainupdates.TriggerManual:
		w.setPhaseLocked(domainupdates.PhaseUpToDate)
	case pending == nil, trigger == domainupdates.TriggerBackground && w.suppressedLocked(release.Version()):
		w.setPhaseLocked(domainupdates.PhaseIdle)
	default:
		w.pending = pending
		w.state.Available = domainshared.Some(release)
		w.setPhaseLocked(domainupdates.PhaseAvailable)
	}
	return w.notifyAndUnlock(), prefErr
}

func (w *Workflow) restoreAfterCheckFailureLocked(prior domainupdates.Snapshot, pending PendingRelease, trigger domainupdates.CheckTrigger, err error) {
	if pending != nil {
		w.pending = pending
		w.state.Available = prior.Available
	}
	switch {
	case errors.Is(err, context.Canceled):
		w.state.Trigger = prior.Trigger
		fallthrough
	case pending != nil && trigger == domainupdates.TriggerBackground:
		w.state.Phase = prior.Phase
		w.state.FailedOperation = prior.FailedOperation
		w.state.Failure = prior.Failure
	case pending != nil:
		w.state.Phase = domainupdates.PhaseAvailable
		w.state.FailedOperation = domainupdates.OperationCheck
		w.state.Failure = ClassifyError(err)
	case trigger == domainupdates.TriggerManual:
		w.failLocked(domainupdates.OperationCheck, err)
	default:
		w.setPhaseLocked(domainupdates.PhaseIdle)
	}
}

func (w *Workflow) suppressedLocked(version domainupdates.Version) bool {
	skipped, ok := w.state.SkippedVersion.Get()
	return (ok && !version.NewerThan(skipped)) || slices.ContainsFunc(w.deferred, version.Equal)
}

func (w *Workflow) Install(ctx context.Context) (domainupdates.Snapshot, error) {
	w.mu.Lock()
	state := w.state
	switch {
	case w.busyLocked():
		w.mu.Unlock()
		return state, ErrOperationInProgress
	case !w.installableLocked():
		w.mu.Unlock()
		return state, ErrNoAvailableUpdate
	}
	pending := w.pending
	w.installAttempt++
	attempt := w.installAttempt
	w.setPhaseLocked(domainupdates.PhaseDownloading)
	w.notifyAndUnlock()

	err := ctx.Err()
	if err == nil {
		err = pending.Install(ctx, func(progress domainupdates.DownloadProgress) {
			w.mu.Lock()
			if w.state.Phase != domainupdates.PhaseDownloading || w.installAttempt != attempt {
				w.mu.Unlock()
				return
			}
			w.state.Progress = progress
			w.notifyAndUnlock()
		})
	}
	err = safeOperationError(err, ErrInstallFailed)

	w.mu.Lock()
	switch {
	case err == nil:
		release, _ := state.Available.Get()
		w.state.InstalledVersion = domainshared.Some(release.Version())
		w.state.Available = domainshared.None[domainupdates.AvailableUpdate]()
		w.pending = nil
		w.setPhaseLocked(domainupdates.PhaseReadyToRestart)
	case errors.Is(err, context.Canceled):
		w.setPhaseLocked(domainupdates.PhaseAvailable)
	default:
		w.failLocked(domainupdates.OperationInstall, err)
	}
	return w.notifyAndUnlock(), err
}

func (w *Workflow) RemindLater() (domainupdates.Snapshot, error) {
	w.mu.Lock()
	if !w.installableLocked() {
		state := w.state
		w.mu.Unlock()
		return state, ErrNoAvailableUpdate
	}
	release, _ := w.state.Available.Get()
	if !slices.ContainsFunc(w.deferred, release.Version().Equal) {
		w.deferred = append(w.deferred, release.Version())
	}
	w.clearAvailableLocked()
	return w.notifyAndUnlock(), nil
}

func (w *Workflow) SkipAvailable(ctx context.Context) (domainupdates.Snapshot, error) {
	w.prefsMu.Lock()
	w.mu.Lock()
	if !w.installableLocked() {
		state := w.state
		w.mu.Unlock()
		w.prefsMu.Unlock()
		return state, ErrNoAvailableUpdate
	}
	w.skipping = true
	release, _ := w.state.Available.Get()
	prefs := w.preferencesLocked()
	w.mu.Unlock()

	prefs.SkippedVersion = domainshared.Some(release.Version())
	err := w.savePreferences(ctx, prefs)

	w.mu.Lock()
	w.skipping = false
	w.prefsMu.Unlock()
	if !preferencesCommitted(err) {
		state := w.state
		w.mu.Unlock()
		return state, err
	}
	w.state.SkippedVersion = prefs.SkippedVersion
	w.clearAvailableLocked()
	return w.notifyAndUnlock(), err
}

func (w *Workflow) SetAutomaticChecks(ctx context.Context, enabled bool) (domainupdates.Snapshot, error) {
	w.prefsMu.Lock()
	w.mu.Lock()
	prefs := w.preferencesLocked()
	w.mu.Unlock()

	prefs.AutomaticChecks = enabled
	err := w.savePreferences(ctx, prefs)

	w.mu.Lock()
	w.prefsMu.Unlock()
	if !preferencesCommitted(err) {
		state := w.state
		w.mu.Unlock()
		return state, err
	}
	w.state.AutomaticChecks = enabled
	return w.notifyAndUnlock(), err
}

func (w *Workflow) AcknowledgeRollback() domainupdates.Snapshot {
	w.mu.Lock()
	if !w.state.RolledBackVersion.IsSome() {
		state := w.state
		w.mu.Unlock()
		return state
	}
	w.state.RolledBackVersion = domainshared.None[domainupdates.Version]()
	return w.notifyAndUnlock()
}

func (w *Workflow) RequestRestart(confirmDiscardDrafts bool) (domainupdates.RestartBlocker, error) {
	if !w.restartMu.TryLock() {
		return domainupdates.RestartFailed, ErrOperationInProgress
	}
	defer w.restartMu.Unlock()

	w.mu.Lock()
	phase, requested, closed := w.state.Phase, w.state.RestartRequested, w.closed
	w.mu.Unlock()
	guard := w.options.RestartGuard
	switch {
	case closed:
		return domainupdates.RestartFailed, ErrRestartFailed
	case phase != domainupdates.PhaseReadyToRestart:
		return domainupdates.RestartBlockedByNoInstalledUpdate, ErrNoInstalledUpdate
	case requested:
		return domainupdates.RestartFailed, ErrOperationInProgress
	case guard == nil:
		return domainupdates.RestartFailed, ErrRestartFailed
	}

	reservation, blocker := guard.ReserveRestart(confirmDiscardDrafts)
	if blocker != domainupdates.RestartAllowed || reservation == nil {
		if reservation != nil {
			reservation.Release()
		}
		return restartBlockError(blocker)
	}
	w.mu.Lock()
	w.state.RestartRequested = true
	w.reservation = reservation
	w.restartAttempt++
	attempt := w.restartAttempt
	w.state.Failure = domainupdates.ErrorNone
	w.state.FailedOperation = domainupdates.OperationNone
	w.notifyAndUnlock()

	if err := w.options.Backend.Relaunch(func() { w.cancelRestartAttempt(attempt) }); err != nil {
		w.cancelRestartAttempt(attempt)
		return domainupdates.RestartFailed, ErrRestartFailed
	}
	return domainupdates.RestartAllowed, nil
}

func restartBlockError(blocker domainupdates.RestartBlocker) (domainupdates.RestartBlocker, error) {
	switch blocker {
	case domainupdates.RestartBlockedByActiveWrite:
		return blocker, ErrRestartBlockedByActiveWrite
	case domainupdates.RestartNeedsDraftConfirmation:
		return blocker, ErrRestartNeedsDraftConfirmation
	case domainupdates.RestartBlockedByNoInstalledUpdate:
		return blocker, ErrNoInstalledUpdate
	default:
		return domainupdates.RestartFailed, ErrRestartFailed
	}
}

func (w *Workflow) cancelRestartAttempt(attempt uint64) {
	w.mu.Lock()
	if w.restartAttempt != attempt || w.reservation == nil {
		w.mu.Unlock()
		return
	}
	reservation := w.reservation
	w.reservation = nil
	w.mu.Unlock()
	reservation.Release()
	w.mu.Lock()
	w.state.RestartRequested = false
	w.state.Failure = domainupdates.ErrorRestartBlocked
	w.state.FailedOperation = domainupdates.OperationRestart
	w.notifyAndUnlock()
}

func (w *Workflow) busyLocked() bool {
	if w.skipping {
		return true
	}
	switch w.state.Phase {
	case domainupdates.PhaseChecking, domainupdates.PhaseDownloading, domainupdates.PhaseReadyToRestart:
		return true
	default:
		return false
	}
}

func (w *Workflow) installableLocked() bool {
	return !w.skipping && w.pending != nil && (w.state.Phase == domainupdates.PhaseAvailable ||
		(w.state.Phase == domainupdates.PhaseFailed && w.state.FailedOperation == domainupdates.OperationInstall))
}

func (w *Workflow) clearAvailableLocked() {
	w.pending = nil
	w.state.Available = domainshared.None[domainupdates.AvailableUpdate]()
	w.setPhaseLocked(domainupdates.PhaseIdle)
}

func (w *Workflow) setPhaseLocked(phase domainupdates.Phase) {
	w.state.Phase = phase
	w.state.Progress = domainupdates.DownloadProgress{}
	w.state.Failure = domainupdates.ErrorNone
	w.state.FailedOperation = domainupdates.OperationNone
}

func (w *Workflow) failLocked(operation domainupdates.OperationKind, err error) {
	w.setPhaseLocked(domainupdates.PhaseFailed)
	w.state.FailedOperation = operation
	w.state.Failure = ClassifyError(err)
}

func (w *Workflow) preferencesLocked() domainupdates.Preferences {
	return domainupdates.Preferences{
		AutomaticChecks: w.state.AutomaticChecks,
		SkippedVersion:  w.state.SkippedVersion,
		LastCheckAt:     w.state.LastCheckAt,
	}
}

func (w *Workflow) savePreferences(ctx context.Context, prefs domainupdates.Preferences) error {
	if err := ctx.Err(); err != nil {
		return safePreferenceError(err)
	}
	if store := w.options.PreferencesStore; store != nil {
		return safePreferenceError(store.Save(ctx, prefs))
	}
	return nil
}

func preferencesCommitted(err error) bool {
	return err == nil || errors.Is(err, ErrPreferencesSyncUncertain)
}

func (w *Workflow) notifyAndUnlock() domainupdates.Snapshot {
	w.state.Revision++
	state := w.state
	w.mu.Unlock()
	if w.options.OnChange != nil {
		w.options.OnChange(state)
	}
	return state
}
