package updates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

type fakeBackend struct {
	current       domainupdates.Version
	eligibility   domainupdates.InstallEligibility
	rollback      domainshared.Option[domainupdates.Version]
	check         func(context.Context) (PendingRelease, error)
	relaunch      func() error
	cancelRestart func()

	checks     atomic.Int32
	relaunches atomic.Int32
	consumes   atomic.Int32
}

func (b *fakeBackend) CurrentVersion() domainupdates.Version         { return b.current }
func (b *fakeBackend) Eligibility() domainupdates.InstallEligibility { return b.eligibility }
func (b *fakeBackend) ConsumeRolledBackVersion() domainshared.Option[domainupdates.Version] {
	b.consumes.Add(1)
	return b.rollback
}

func (b *fakeBackend) Check(ctx context.Context) (PendingRelease, error) {
	b.checks.Add(1)
	if b.check == nil {
		return nil, nil
	}
	return b.check(ctx)
}

func (b *fakeBackend) Relaunch(onCanceled func()) error {
	b.cancelRestart = onCanceled
	b.relaunches.Add(1)
	if b.relaunch == nil {
		return nil
	}
	return b.relaunch()
}

type fakeRelease struct {
	release domainupdates.AvailableUpdate
	install func(context.Context, func(domainupdates.DownloadProgress)) error
}

func (r fakeRelease) Release() domainupdates.AvailableUpdate { return r.release }

func (r fakeRelease) Install(ctx context.Context, progress func(domainupdates.DownloadProgress)) error {
	if r.install == nil {
		return nil
	}
	return r.install(ctx, progress)
}

type fakeStore struct {
	mu         sync.Mutex
	prefs      domainupdates.Preferences
	loadErr    error
	saveErr    error
	saves      int
	beforeSave func(context.Context, domainupdates.Preferences) error
}

func (s *fakeStore) Load(context.Context) (domainupdates.Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prefs, s.loadErr
}

func (s *fakeStore) Save(ctx context.Context, prefs domainupdates.Preferences) error {
	if s.beforeSave != nil {
		if err := s.beforeSave(ctx, prefs); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr == nil || errors.Is(s.saveErr, ErrPreferencesSyncUncertain) {
		s.prefs = prefs
		s.saves++
	}
	return s.saveErr
}

func (s *fakeStore) failSaves(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveErr = err
}

type fakeRestartGuard struct {
	blocker domainupdates.RestartBlocker
	held    bool
}

type fakeRestartReservation struct{ guard *fakeRestartGuard }

func (r fakeRestartReservation) Release() { r.guard.held = false }

func (g *fakeRestartGuard) ReserveRestart(confirmDiscardDrafts bool) (RestartReservation, domainupdates.RestartBlocker) {
	if g.held {
		return nil, domainupdates.RestartBlockedByActiveWrite
	}
	if g.blocker != domainupdates.RestartAllowed &&
		!(g.blocker == domainupdates.RestartNeedsDraftConfirmation && confirmDiscardDrafts) {
		return nil, g.blocker
	}
	g.held = true
	return fakeRestartReservation{guard: g}, domainupdates.RestartAllowed
}

func versionForTest(t *testing.T, raw string) domainupdates.Version {
	t.Helper()
	v, err := domainupdates.ParseVersion(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func availableForTest(t *testing.T, current domainupdates.Version, raw string) domainupdates.AvailableUpdate {
	t.Helper()
	u, err := domainupdates.NewAvailableUpdate(current, versionForTest(t, raw), domainupdates.ReleaseNotes{}, domainshared.None[time.Time]())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func backendForTest(t *testing.T) *fakeBackend {
	t.Helper()
	return &fakeBackend{current: versionForTest(t, "1.0"), eligibility: domainupdates.EligibilitySelfUpdating}
}

func workflowForTest(t *testing.T, options Options) *Workflow {
	t.Helper()
	w, err := NewWorkflow(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

func requirePhase(t *testing.T, state domainupdates.Snapshot, err, wantErr error, wantPhase domainupdates.Phase) {
	t.Helper()
	if err != wantErr || state.Phase != wantPhase {
		t.Fatalf("phase = %d, error = %v; want phase %d, error %v", state.Phase, err, wantPhase, wantErr)
	}
}

func TestWorkflowInitialState(t *testing.T) {
	t.Parallel()
	if w, err := NewWorkflow(Options{}); err == nil || w != nil {
		t.Fatal("workflow created without a backend")
	}
	b := backendForTest(t)
	b.eligibility = domainupdates.EligibilityPackageManaged
	b.rollback = domainshared.Some(versionForTest(t, "1.1"))
	w := workflowForTest(t, Options{Backend: b})
	got, err := w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, ErrUpdatesDisabled, domainupdates.PhaseDisabled)
	if !got.AutomaticChecks || got.CurrentVersion != b.current || got.Eligibility != b.eligibility ||
		got.RolledBackVersion != b.rollback || w.IsBackgroundCheckDue() {
		t.Fatalf("unexpected initial snapshot: %+v", got)
	}
	got, err = w.CheckIfDue(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseDisabled)
	if w.AcknowledgeRollback().RolledBackVersion.IsSome() || w.AcknowledgeRollback().RolledBackVersion.IsSome() ||
		b.consumes.Load() != 1 || b.checks.Load() != 0 {
		t.Fatal("rollback was not consumed once or disabled workflow checked for updates")
	}

	store := &fakeStore{loadErr: errors.New("private preference error")}
	if w, err := NewWorkflow(Options{Backend: b, PreferencesStore: store}); err != ErrPreferencesUnavailable || w != nil {
		t.Fatalf("failed preference load returned %v", err)
	}
}

func TestWorkflowScheduleAndPreferences(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	store := &fakeStore{prefs: domainupdates.DefaultPreferences()}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	w := workflowForTest(t, Options{Backend: b, PreferencesStore: store, Clock: func() time.Time { return now }})
	if !w.IsBackgroundCheckDue() {
		t.Fatal("initial check is not due")
	}
	got, err := w.CheckIfDue(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if got.LastCheckAt != domainshared.Some(now) || store.saves != 1 {
		t.Fatal("background check timestamp was not persisted")
	}
	now = now.Add(domainupdates.DefaultCheckInterval - time.Nanosecond)
	if w.IsBackgroundCheckDue() {
		t.Fatal("check was due early")
	}
	_, _ = w.CheckIfDue(t.Context())
	if b.checks.Load() != 1 {
		t.Fatal("check ran early")
	}
	now = now.Add(time.Nanosecond)
	if !w.IsBackgroundCheckDue() {
		t.Fatal("check was not due at the interval boundary")
	}

	store.failSaves(errors.New("private save failure"))
	got, err = w.SetAutomaticChecks(t.Context(), false)
	if err != ErrPreferencesUnavailable || !got.AutomaticChecks {
		t.Fatal("failed save changed the setting")
	}
	store.failSaves(nil)
	got, err = w.SetAutomaticChecks(t.Context(), false)
	if err != nil || got.AutomaticChecks || store.prefs.AutomaticChecks || w.IsBackgroundCheckDue() {
		t.Fatal("automatic checks were not disabled")
	}
	_, _ = w.Check(t.Context(), domainupdates.TriggerBackground)
	if b.checks.Load() != 1 {
		t.Fatal("background check ran while disabled by preference")
	}
	got, err = w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, nil, domainupdates.PhaseUpToDate)
	if got.Trigger != domainupdates.TriggerManual || got.LastCheckAt != domainshared.Some(now) || b.checks.Load() != 2 {
		t.Fatal("manual check did not run with the preference disabled")
	}
}

func TestWorkflowCheckFailure(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		backendErr error
		wantErr    error
		category   domainupdates.ErrorCategory
	}{
		{"offline", errors.New("network error with private data"), ErrOfflineOrUnavailable, domainupdates.ErrorOfflineOrUnavailable},
		{"signature", fmt.Errorf("private cause: %w", ErrSignatureRejected), ErrSignatureRejected, domainupdates.ErrorSignatureRejected},
		{"cancelled", fmt.Errorf("private cause: %w", context.Canceled), context.Canceled, domainupdates.ErrorCancelled},
		{"timeout", context.DeadlineExceeded, ErrOfflineOrUnavailable, domainupdates.ErrorOfflineOrUnavailable},
		{"old release", nil, ErrInvalidReleaseData, domainupdates.ErrorInvalidReleaseData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := backendForTest(t)
			older := availableForTest(t, versionForTest(t, "0.1"), "0.2")
			b.check = func(context.Context) (PendingRelease, error) {
				return fakeRelease{release: older}, tt.backendErr
			}
			store := &fakeStore{prefs: domainupdates.DefaultPreferences()}
			w := workflowForTest(t, Options{Backend: b, PreferencesStore: store})
			got, err := w.Check(t.Context(), domainupdates.TriggerBackground)
			requirePhase(t, got, err, tt.wantErr, domainupdates.PhaseIdle)
			if got.Failure != domainupdates.ErrorNone || got.LastCheckAt.IsSome() {
				t.Fatal("background error appeared in state or changed last check")
			}
			got, err = w.Check(t.Context(), domainupdates.TriggerManual)
			if tt.wantErr == context.Canceled {
				requirePhase(t, got, err, tt.wantErr, domainupdates.PhaseIdle)
			} else {
				requirePhase(t, got, err, tt.wantErr, domainupdates.PhaseFailed)
				if got.FailedOperation != domainupdates.OperationCheck || got.Failure != tt.category {
					t.Fatalf("unexpected failure: %+v", got)
				}
			}
			if got.LastCheckAt.IsSome() || store.saves != 0 || !w.IsBackgroundCheckDue() {
				t.Fatal("unsuccessful check changed the schedule")
			}
		})
	}
}

func TestWorkflowFailedRefreshKeepsOffer(t *testing.T) {
	t.Parallel()
	for _, checkErr := range []error{context.DeadlineExceeded, ErrOfflineOrUnavailable, ErrInvalidReleaseData, ErrSignatureRejected} {
		t.Run(checkErr.Error(), func(t *testing.T) {
			t.Parallel()
			b := backendForTest(t)
			release := availableForTest(t, b.current, "2")
			b.check = func(context.Context) (PendingRelease, error) {
				if b.checks.Load() == 1 {
					return fakeRelease{release: release}, nil
				}
				return nil, checkErr
			}
			w := workflowForTest(t, Options{Backend: b})
			offered, err := w.Check(t.Context(), domainupdates.TriggerManual)
			requirePhase(t, offered, err, nil, domainupdates.PhaseAvailable)

			wantErr := checkErr
			if checkErr == context.DeadlineExceeded {
				wantErr = ErrOfflineOrUnavailable
			}
			background, err := w.Check(t.Context(), domainupdates.TriggerBackground)
			requirePhase(t, background, err, wantErr, offered.Phase)
			if background.Available != offered.Available || background.FailedOperation != offered.FailedOperation ||
				background.Failure != offered.Failure {
				t.Fatalf("background refresh changed the standing offer: %+v", background)
			}
			manual, err := w.Check(t.Context(), domainupdates.TriggerManual)
			requirePhase(t, manual, err, wantErr, domainupdates.PhaseAvailable)
			if manual.Available != offered.Available || manual.FailedOperation != domainupdates.OperationCheck ||
				manual.Failure != ClassifyError(wantErr) {
				t.Fatalf("manual refresh did not retain the offer and report the check failure: %+v", manual)
			}
			background, err = w.Check(t.Context(), domainupdates.TriggerBackground)
			requirePhase(t, background, err, wantErr, manual.Phase)
			if background.Available != manual.Available || background.FailedOperation != manual.FailedOperation ||
				background.Failure != manual.Failure {
				t.Fatalf("background refresh changed the prior manual failure: %+v", background)
			}
			installed, err := w.Install(t.Context())
			requirePhase(t, installed, err, nil, domainupdates.PhaseReadyToRestart)
		})
	}
}

func TestWorkflowCheckTimestampSaveFailure(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		storeErr  error
		wantErr   error
		committed bool
	}{
		{"store failure", errors.New("private error"), ErrPreferencesUnavailable, false},
		{"store deadline", context.DeadlineExceeded, ErrPreferencesUnavailable, false},
		{"cancelled save", context.Canceled, context.Canceled, false},
		{"sync uncertain", fmt.Errorf("private cause: %w", ErrPreferencesSyncUncertain), ErrPreferencesSyncUncertain, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := backendForTest(t)
			release := availableForTest(t, b.current, "1.1")
			b.check = func(context.Context) (PendingRelease, error) { return fakeRelease{release: release}, nil }
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			lastCheck := now.Add(-time.Hour)
			prefs := domainupdates.DefaultPreferences()
			prefs.LastCheckAt = domainshared.Some(lastCheck)
			store := &fakeStore{prefs: prefs, saveErr: tt.storeErr}
			w := workflowForTest(t, Options{Backend: b, PreferencesStore: store, Clock: func() time.Time { return now }})
			got, err := w.Check(t.Context(), domainupdates.TriggerManual)
			requirePhase(t, got, err, tt.wantErr, domainupdates.PhaseAvailable)
			if tt.committed {
				lastCheck = now
			}
			if got.LastCheckAt != domainshared.Some(lastCheck) || got.Available != domainshared.Some(release) ||
				got.Failure != domainupdates.ErrorNone {
				t.Fatalf("check snapshot = %+v", got)
			}
			if tt.committed && ClassifyError(err) != domainupdates.ErrorPreferencesUnavailable {
				t.Errorf("sync uncertainty category = %v", ClassifyError(err))
			}
		})
	}
}

func TestWorkflowCancelledRefreshKeepsOffer(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "1.1")
	started := make(chan struct{})
	b.check = func(ctx context.Context) (PendingRelease, error) {
		if b.checks.Load() == 1 {
			return fakeRelease{release: release}, nil
		}
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	w := workflowForTest(t, Options{Backend: b})
	offer, err := w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, offer, err, nil, domainupdates.PhaseAvailable)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := w.Check(cancelled, domainupdates.TriggerManual)
	requirePhase(t, got, err, context.Canceled, domainupdates.PhaseAvailable)
	if got != offer || b.checks.Load() != 1 {
		t.Fatal("pre-cancelled check changed the snapshot or called the backend")
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() {
		got, err := w.Check(ctx, domainupdates.TriggerManual)
		if err != context.Canceled || got.Phase != offer.Phase || got.Available != offer.Available ||
			got.LastCheckAt != offer.LastCheckAt || got.Revision <= offer.Revision {
			t.Errorf("snapshot after cancellation = %+v, %v", got, err)
		}
	})
	<-started
	cancel()
	wg.Wait()
	installed, err := w.Install(t.Context())
	requirePhase(t, installed, err, nil, domainupdates.PhaseReadyToRestart)
}

func TestWorkflowFutureLastCheckIsDue(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	prefs := domainupdates.DefaultPreferences()
	prefs.LastCheckAt = domainshared.Some(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	w := workflowForTest(t, Options{Backend: b, PreferencesStore: &fakeStore{prefs: prefs}})
	got, err := w.CheckIfDue(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if b.checks.Load() != 1 || got.LastCheckAt == prefs.LastCheckAt {
		t.Fatal("future last check prevented a background check")
	}
}

func TestWorkflowSaveLeavesSnapshotsResponsive(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	unblock := make(chan struct{})
	releaseSave := sync.OnceFunc(func() { close(unblock) })
	store := &fakeStore{prefs: domainupdates.DefaultPreferences()}
	store.beforeSave = func(_ context.Context, prefs domainupdates.Preferences) error {
		if !prefs.AutomaticChecks && !prefs.LastCheckAt.IsSome() {
			close(started)
			<-unblock
		}
		return nil
	}
	checking := make(chan struct{})
	b := backendForTest(t)
	b.check = func(context.Context) (PendingRelease, error) {
		close(checking)
		return nil, nil
	}
	w := workflowForTest(t, Options{Backend: b, PreferencesStore: store})
	initial := w.Snapshot()
	var wg sync.WaitGroup
	t.Cleanup(func() {
		releaseSave()
		wg.Wait()
	})
	wg.Go(func() {
		if _, err := w.SetAutomaticChecks(t.Context(), false); err != nil {
			t.Error(err)
		}
	})
	<-started
	snapshot := make(chan domainupdates.Snapshot, 1)
	wg.Go(func() { snapshot <- w.Snapshot() })
	select {
	case got := <-snapshot:
		if got != initial {
			t.Errorf("preferences changed before save completed: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Snapshot waited for the preference save")
	}

	wg.Go(func() {
		if _, err := w.Check(t.Context(), domainupdates.TriggerManual); err != nil {
			t.Error(err)
		}
	})
	select {
	case <-checking:
	case <-time.After(5 * time.Second):
		t.Fatal("check could not call the backend while a preference save was blocked")
	}
	if got := w.Snapshot(); got.Phase != domainupdates.PhaseChecking || got.Revision <= initial.Revision {
		t.Errorf("check did not enter checking during the save: %+v", got)
	}
	releaseSave()
	wg.Wait()
	got := w.Snapshot()
	if got.AutomaticChecks || !got.LastCheckAt.IsSome() || store.prefs.AutomaticChecks || store.prefs.LastCheckAt != got.LastCheckAt {
		t.Fatalf("concurrent saves lost a preference: snapshot %+v, disk %+v", got, store.prefs)
	}
}

func TestWorkflowRevisionsOrderConcurrentNotifications(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		delayed := make(chan struct{})
		notify := make(chan struct{})
		observed := make(chan domainupdates.Snapshot, 2)
		w := workflowForTest(t, Options{Backend: backendForTest(t), OnChange: func(state domainupdates.Snapshot) {
			if !state.AutomaticChecks {
				close(delayed)
				<-notify
			}
			observed <- state
		}})
		initial := w.Snapshot()
		go func() {
			if _, err := w.SetAutomaticChecks(t.Context(), false); err != nil {
				t.Error(err)
			}
		}()
		<-delayed
		current, err := w.SetAutomaticChecks(t.Context(), true)
		close(notify)
		if err != nil {
			t.Fatal(err)
		}
		first, second := <-observed, <-observed
		if current != first || current != w.Snapshot() || second.Revision <= initial.Revision ||
			current.Revision <= second.Revision {
			t.Fatalf("revisions did not identify a delayed notification: initial %d, received %d then %d, current %d",
				initial.Revision, first.Revision, second.Revision, current.Revision)
		}
	})
}

func TestWorkflowPreferencesCommittedWithUncertainSync(t *testing.T) {
	t.Parallel()
	store := &fakeStore{
		prefs:   domainupdates.DefaultPreferences(),
		saveErr: ErrPreferencesSyncUncertain,
	}
	w := workflowForTest(t, Options{Backend: backendForTest(t), PreferencesStore: store})
	got, err := w.SetAutomaticChecks(t.Context(), false)
	if err != ErrPreferencesSyncUncertain || got.AutomaticChecks || store.prefs.AutomaticChecks {
		t.Fatalf("sync uncertainty = %v, snapshot checks = %t, persisted checks = %t", err, got.AutomaticChecks, store.prefs.AutomaticChecks)
	}
}

func TestWorkflowSkipAndRemindLater(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	next := availableForTest(t, b.current, "1.2")
	b.check = func(context.Context) (PendingRelease, error) { return fakeRelease{release: next}, nil }
	store := &fakeStore{prefs: domainupdates.DefaultPreferences()}
	w := workflowForTest(t, Options{Backend: b, PreferencesStore: store})
	got, err := w.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseAvailable)
	if w.IsBackgroundCheckDue() {
		t.Fatal("background check was due while an update was available")
	}

	store.failSaves(errors.New("private error"))
	got, err = w.SkipAvailable(t.Context())
	requirePhase(t, got, err, ErrPreferencesUnavailable, domainupdates.PhaseAvailable)
	if got.SkippedVersion.IsSome() {
		t.Fatal("failed save skipped the release")
	}
	store.failSaves(nil)
	got, err = w.SkipAvailable(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if got.Available.IsSome() || got.SkippedVersion != domainshared.Some(next.Version()) || store.prefs.SkippedVersion != got.SkippedVersion {
		t.Fatal("skip was not persisted")
	}

	next = availableForTest(t, b.current, "1.1")
	got, err = w.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	got, err = w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, nil, domainupdates.PhaseAvailable)

	next = availableForTest(t, b.current, "1.3")
	got, err = w.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseAvailable)
	saves := store.saves
	got, err = w.RemindLater()
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if got.Available.IsSome() || store.saves != saves {
		t.Fatal("remind later persisted a preference or retained the available update")
	}
	got, err = w.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	got, err = w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, nil, domainupdates.PhaseAvailable)

	newSession := workflowForTest(t, Options{Backend: b, PreferencesStore: store})
	got, err = newSession.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseAvailable)
}

func TestWorkflowSingleFlightCheck(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.check = func(ctx context.Context) (PendingRelease, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	w := workflowForTest(t, Options{Backend: b})
	done := make(chan error, 1)
	go func() {
		_, err := w.CheckIfDue(ctx)
		done <- err
	}()
	<-started
	got, err := w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, ErrOperationInProgress, domainupdates.PhaseChecking)
	got, err = w.CheckIfDue(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseChecking)
	got, err = w.Install(t.Context())
	requirePhase(t, got, err, ErrOperationInProgress, domainupdates.PhaseChecking)
	if b.checks.Load() != 1 || w.IsBackgroundCheckDue() {
		t.Fatal("concurrent check was not excluded")
	}
	cancel()
	if err := <-done; err != context.Canceled || w.Snapshot().Phase != domainupdates.PhaseIdle {
		t.Fatalf("cancelled check error = %v, state = %+v", err, w.Snapshot())
	}
}

func TestWorkflowInstallRetryAndProgress(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "1.1")
	var installs int
	var staleProgress func(domainupdates.DownloadProgress)
	b.check = func(context.Context) (PendingRelease, error) {
		return fakeRelease{release: release, install: func(_ context.Context, progress func(domainupdates.DownloadProgress)) error {
			installs++
			switch installs {
			case 1:
				staleProgress = progress
				return context.Canceled
			case 2:
				staleProgress(domainupdates.NewDownloadProgress(1, 1))
				return ErrSignatureRejected
			default:
				progress(domainupdates.NewDownloadProgress(80, 100))
				progress(domainupdates.NewDownloadProgress(0, 500))
				progress(domainupdates.NewDownloadProgress(250, 500))
				return nil
			}
		}}, nil
	}
	var w *Workflow
	var seen []domainupdates.DownloadProgress
	w = workflowForTest(t, Options{Backend: b, OnChange: func(got domainupdates.Snapshot) {
		if got != w.Snapshot() {
			t.Fatal("OnChange did not observe the updated snapshot")
		}
		if got.Phase == domainupdates.PhaseDownloading && got.Progress != (domainupdates.DownloadProgress{}) {
			seen = append(seen, got.Progress)
		}
	}})
	got, err := w.Install(t.Context())
	requirePhase(t, got, err, ErrNoAvailableUpdate, domainupdates.PhaseIdle)
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	got, err = w.Install(t.Context())
	requirePhase(t, got, err, context.Canceled, domainupdates.PhaseAvailable)
	got, err = w.Install(t.Context())
	requirePhase(t, got, err, ErrSignatureRejected, domainupdates.PhaseFailed)
	if installs != 2 || !got.Available.IsSome() || got.FailedOperation != domainupdates.OperationInstall ||
		got.Failure != domainupdates.ErrorSignatureRejected {
		t.Fatalf("failed install snapshot = %+v, calls = %d", got, installs)
	}
	got, err = w.Install(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseReadyToRestart)
	if got.InstalledVersion != domainshared.Some(release.Version()) || got.Available.IsSome() ||
		got.FailedOperation != domainupdates.OperationNone || b.relaunches.Load() != 0 {
		t.Fatalf("successful install snapshot = %+v, relaunches = %d", got, b.relaunches.Load())
	}
	want := []domainupdates.DownloadProgress{
		domainupdates.NewDownloadProgress(80, 100),
		domainupdates.NewDownloadProgress(0, 500),
		domainupdates.NewDownloadProgress(250, 500),
	}
	if !slices.Equal(seen, want) || got.Progress != (domainupdates.DownloadProgress{}) {
		t.Fatalf("progress = %+v, want %+v followed by a reset", seen, want)
	}

	got, err = w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, ErrOperationInProgress, domainupdates.PhaseReadyToRestart)
}

func TestWorkflowSingleFlightInstall(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "2")
	started, finish := make(chan struct{}), make(chan struct{})
	b.check = func(context.Context) (PendingRelease, error) {
		return fakeRelease{release: release, install: func(ctx context.Context, _ func(domainupdates.DownloadProgress)) error {
			close(started)
			select {
			case <-finish:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}, nil
	}
	w := workflowForTest(t, Options{Backend: b})
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	done := make(chan error, 1)
	go func() {
		_, err := w.Install(t.Context())
		done <- err
	}()
	<-started
	got, err := w.Install(t.Context())
	requirePhase(t, got, err, ErrOperationInProgress, domainupdates.PhaseDownloading)
	got, err = w.Check(t.Context(), domainupdates.TriggerManual)
	requirePhase(t, got, err, ErrOperationInProgress, domainupdates.PhaseDownloading)
	got, err = w.CheckIfDue(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseDownloading)
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowSkipAfterInstallFailure(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "1.1")
	b.check = func(context.Context) (PendingRelease, error) {
		return fakeRelease{release: release, install: func(context.Context, func(domainupdates.DownloadProgress)) error {
			return errors.New("private installation path")
		}}, nil
	}
	store := &fakeStore{prefs: domainupdates.DefaultPreferences()}
	w := workflowForTest(t, Options{Backend: b, PreferencesStore: store})
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	got, err := w.Install(t.Context())
	requirePhase(t, got, err, ErrInstallFailed, domainupdates.PhaseFailed)
	got, err = w.SkipAvailable(t.Context())
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if got.SkippedVersion != domainshared.Some(release.Version()) || got.SkippedVersion != store.prefs.SkippedVersion {
		t.Fatalf("skipped version was not saved: %+v", got)
	}
	got, err = w.Check(t.Context(), domainupdates.TriggerBackground)
	requirePhase(t, got, err, nil, domainupdates.PhaseIdle)
	if got.Available.IsSome() {
		t.Fatal("background check offered the skipped release")
	}
}

func TestWorkflowRestart(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "2")
	b.check = func(context.Context) (PendingRelease, error) { return fakeRelease{release: release}, nil }
	guard := &fakeRestartGuard{}
	w := workflowForTest(t, Options{Backend: b, RestartGuard: guard})
	blocker, err := w.RequestRestart(true)
	if blocker != domainupdates.RestartBlockedByNoInstalledUpdate || err != ErrNoInstalledUpdate {
		t.Fatalf("restart with no update = %d, %v", blocker, err)
	}
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	_, _ = w.Install(t.Context())
	for _, tt := range []struct {
		blocker domainupdates.RestartBlocker
		confirm bool
		wantErr error
	}{
		{domainupdates.RestartBlockedByActiveWrite, false, ErrRestartBlockedByActiveWrite},
		{domainupdates.RestartBlockedByActiveWrite, true, ErrRestartBlockedByActiveWrite},
		{domainupdates.RestartNeedsDraftConfirmation, false, ErrRestartNeedsDraftConfirmation},
	} {
		guard.blocker = tt.blocker
		blocker, err := w.RequestRestart(tt.confirm)
		if blocker != tt.blocker || err != tt.wantErr || b.relaunches.Load() != 0 || guard.held {
			t.Fatalf("blocked restart = %d, %v, relaunches = %d", blocker, err, b.relaunches.Load())
		}
	}
	blocker, err = w.RequestRestart(true)
	if blocker != domainupdates.RestartAllowed || err != nil || b.relaunches.Load() != 1 || !guard.held {
		t.Fatalf("confirmed restart = %d, %v, relaunches = %d", blocker, err, b.relaunches.Load())
	}
	if _, err := w.RequestRestart(true); err != ErrOperationInProgress || b.relaunches.Load() != 1 {
		t.Fatal("duplicate restart was dispatched")
	}
	cancelFirst := b.cancelRestart
	cancelFirst()
	if guard.held {
		t.Fatal("quit veto did not release the restart reservation")
	}
	blocker, err = w.RequestRestart(true)
	if blocker != domainupdates.RestartAllowed || err != nil || !guard.held || b.relaunches.Load() != 2 {
		t.Fatalf("restart after quit veto = %d, %v", blocker, err)
	}
	cancelFirst()
	if !guard.held {
		t.Fatal("stale cancellation released the second reservation")
	}
	w.Close()
	if !guard.held {
		t.Fatal("Close released the queued restart reservation")
	}
	if blocker, err := w.RequestRestart(true); blocker != domainupdates.RestartFailed || err != ErrRestartFailed {
		t.Fatalf("restart after Close = %d, %v", blocker, err)
	}
	b.cancelRestart()
	if guard.held || b.relaunches.Load() != 2 {
		t.Fatal("queued restart veto after Close did not release its own reservation")
	}
	if _, err := w.RequestRestart(true); err != ErrRestartFailed {
		t.Fatalf("restart after the closed workflow's cancellation = %v", err)
	}
}

func TestWorkflowRestartWithoutGuard(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "2")
	b.check = func(context.Context) (PendingRelease, error) { return fakeRelease{release: release}, nil }
	w := workflowForTest(t, Options{Backend: b})
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	_, _ = w.Install(t.Context())
	blocker, err := w.RequestRestart(true)
	if blocker != domainupdates.RestartFailed || err != ErrRestartFailed || b.relaunches.Load() != 0 {
		t.Fatalf("restart without a guard = %d, %v, relaunches = %d", blocker, err, b.relaunches.Load())
	}
}

func TestWorkflowRestartFailure(t *testing.T) {
	t.Parallel()
	b := backendForTest(t)
	release := availableForTest(t, b.current, "2")
	b.check = func(context.Context) (PendingRelease, error) { return fakeRelease{release: release}, nil }
	b.relaunch = func() error {
		if b.relaunches.Load() == 1 {
			return errors.New("private executable path")
		}
		return nil
	}
	guard := &fakeRestartGuard{}
	w := workflowForTest(t, Options{Backend: b, RestartGuard: guard})
	_, _ = w.Check(t.Context(), domainupdates.TriggerManual)
	_, _ = w.Install(t.Context())
	blocker, err := w.RequestRestart(false)
	if blocker != domainupdates.RestartFailed || err != ErrRestartFailed || guard.held ||
		w.Snapshot().Phase != domainupdates.PhaseReadyToRestart {
		t.Fatalf("failed restart = %d, %v", blocker, err)
	}
	blocker, err = w.RequestRestart(false)
	if blocker != domainupdates.RestartAllowed || err != nil || b.relaunches.Load() != 2 {
		t.Fatalf("explicit restart retry = %d, %v", blocker, err)
	}
}
