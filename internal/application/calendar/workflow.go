package calendar

import (
	"context"
	"errors"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

type SyncReport struct {
	ResponseCount int
	// CalendarListErr is the failed calendar discovery before a primary-view sync.
	// The cached list is unchanged and the view's events synced anyway. It is nil
	// when discovery succeeded or the provider does not list calendars.
	CalendarListErr error
	// SecondaryFailures holds the visible secondary calendars that failed to sync.
	// The other calendars synced.
	SecondaryFailures map[domaincalendar.CalendarID]error
}

func (r SyncReport) String() string {
	return fmt.Sprintf("SyncReport{responses: %d, calendar_list_failed: %t, secondary_failures: %d}",
		r.ResponseCount, r.CalendarListErr != nil, len(r.SecondaryFailures))
}

// Format never prints calendar identifiers.
func (r SyncReport) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, r.String()) }

type Snapshot struct {
	// Events holds the events of the visible calendars.
	Events          []domaincalendar.Occurrence
	SyncState       SyncState
	PendingCreation domainshared.Option[domaincalendar.PendingEventCreation]
	WriteReadiness  appshared.CalendarWriteReadiness
	// Calendars is the cached calendar list, primary first.
	Calendars []domaincalendar.Calendar
	// SyncedCalendars reports, for each secondary calendar, whether this view
	// of it has completed a sync.
	SyncedCalendars map[domaincalendar.CalendarID]bool
}

func (s Snapshot) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf(
		"Snapshot{events: %d, sync_state: %v, pending_creation: %t, write_readiness: %v, calendars: %d, synced_calendars: %d}",
		len(s.Events),
		s.SyncState,
		s.PendingCreation.IsSome(),
		s.WriteReadiness,
		len(s.Calendars),
		len(s.SyncedCalendars),
	))
}

type CreationOutcomeKind int

const (
	CreationCached CreationOutcomeKind = iota + 1
	// CreationConfirmedButNotCached means the provider created the event but
	// the cache could not store it, so the creation marker stays for recovery.
	CreationConfirmedButNotCached
	// CreationRejected means the provider created nothing and the marker was removed.
	CreationRejected
	// CreationRejectedButPending means the provider created nothing but the
	// marker could not be removed.
	CreationRejectedButPending
)

type CreationOutcome struct {
	Kind CreationOutcomeKind
	// Event is set for Cached and ConfirmedButNotCached outcomes.
	Event domaincalendar.Occurrence
	// CacheErr is set for ConfirmedButNotCached and RejectedButPending outcomes.
	CacheErr error
	// RejectionErr is set for Rejected and RejectedButPending outcomes. It matches
	// ErrOnlineMeetingRejected when the server refused a requested online meeting.
	RejectionErr error
	// OnlineMeetingNotEnabled reports that the server created the event without
	// the requested online meeting, as an organization policy can do.
	OnlineMeetingNotEnabled bool
	// SeriesMaster is the confirmed series of a recurring creation. Event is then
	// the zero value, because the provider supplies the occurrences.
	SeriesMaster domainshared.Option[domaincalendar.SeriesMaster]
	// NeedsSync reports that the views must sync to show the created series' occurrences.
	NeedsSync bool
}

type UpdateOutcome struct {
	Event    domaincalendar.Occurrence
	CacheErr error
	// OnlineMeetingNotEnabled reports that the server applied the update
	// without the requested online meeting, as an organization policy can do.
	OnlineMeetingNotEnabled bool
}

type SeriesUpdateOutcome struct {
	Master                  domaincalendar.SeriesMaster
	CacheErr                error
	OnlineMeetingNotEnabled bool
	// NeedsSync reports that the update changed the schedule or recurrence, so
	// the views must sync to show the series' new occurrences.
	NeedsSync bool
}

type DeletionOutcome struct {
	CacheErr error
}

// ResponseOutcome is a provider-accepted meeting response. The server processes
// it after accepting it, so the views must sync to show the event's new state.
type ResponseOutcome struct {
	NeedsSync bool
}

// CalendarWorkflow runs one account's calendar view syncs and guarded event writes.
//
// Every write checks capabilities and sync readiness, reserves the account,
// and commits a durable recovery marker before its single provider request.
// It is safe for concurrent use.
type CalendarWorkflow struct {
	accountID    domainshared.AccountID
	provider     CalendarProvider
	cache        CalendarCache
	reservations *appshared.ReservationRegistry
	recovery     *appshared.AccountRecovery
}

// NewCalendarWorkflow takes the reservations and recovery state shared with the
// account's other workflows.
func NewCalendarWorkflow(
	accountID domainshared.AccountID,
	provider CalendarProvider,
	cache CalendarCache,
	reservations *appshared.ReservationRegistry,
	recovery *appshared.AccountRecovery,
) *CalendarWorkflow {
	return &CalendarWorkflow{
		accountID:    accountID,
		provider:     provider,
		cache:        cache,
		reservations: reservations,
		recovery:     recovery,
	}
}

func (w *CalendarWorkflow) AccountID() domainshared.AccountID { return w.accountID }

// LoadCachedView takes a primary view. Secondary calendars load as part of it,
// so a secondary view is appshared.ErrUnsupportedOperation.
func (w *CalendarWorkflow) LoadCachedView(ctx context.Context, view domaincalendar.ViewReference) (Snapshot, error) {
	if err := w.ensureAccount(view.AccountID()); err != nil {
		return Snapshot{}, err
	}
	if !view.IsPrimaryCalendar() {
		return Snapshot{}, appshared.ErrUnsupportedOperation
	}
	state, err := w.cache.EnsureView(ctx, view)
	if err != nil {
		return Snapshot{}, fmt.Errorf("load calendar view state: %w", err)
	}
	calendars, err := w.cache.ListCalendars(ctx, w.accountID)
	if err != nil {
		return Snapshot{}, fmt.Errorf("list cached calendars: %w", err)
	}
	primaryVisible := true
	for _, cal := range calendars {
		if cal.IsPrimary() {
			primaryVisible = cal.Visible()
		}
	}
	var events []domaincalendar.Occurrence
	if primaryVisible {
		if events, err = w.cache.ListEvents(ctx, view); err != nil {
			return Snapshot{}, fmt.Errorf("list cached events: %w", err)
		}
	}
	synced := make(map[domaincalendar.CalendarID]bool)
	for _, cal := range calendars {
		if cal.IsPrimary() {
			continue
		}
		secondary := view.ForCalendar(cal.ID())
		secondaryState, err := w.cache.EnsureView(ctx, secondary)
		if err != nil {
			return Snapshot{}, fmt.Errorf("load secondary calendar view state: %w", err)
		}
		synced[cal.ID()] = secondaryState.LastSynchronizedAt().IsSome()
		if !cal.Visible() {
			continue
		}
		secondaryEvents, err := w.cache.ListEvents(ctx, secondary)
		if err != nil {
			return Snapshot{}, fmt.Errorf("list cached secondary calendar events: %w", err)
		}
		events = append(events, secondaryEvents...)
	}
	pending, found, err := w.cache.PendingEventCreation(ctx, w.accountID)
	if err != nil {
		return Snapshot{}, fmt.Errorf("load pending event creation: %w", err)
	}
	readiness, err := w.writeReadiness(ctx, view)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{
		Events: events, SyncState: state, WriteReadiness: readiness,
		Calendars: calendars, SyncedCalendars: synced,
	}
	if found {
		snapshot.PendingCreation = domainshared.Some(pending)
	}
	return snapshot, nil
}

// HasUnresolvedCreation reports whether an event creation of unknown outcome is
// pending. It only reads the marker, so a caller can ask before it stops using
// the cache. A rejected creation is resolved.
func (w *CalendarWorkflow) HasUnresolvedCreation(ctx context.Context) (bool, error) {
	pending, found, err := w.cache.PendingEventCreation(ctx, w.accountID)
	if err != nil {
		return false, fmt.Errorf("load pending event creation: %w", err)
	}
	return found && !pending.IsRejected(), nil
}

// SetCalendarVisible does not sync. The caller loads the cached view again and
// syncs a calendar that has not synced yet.
func (w *CalendarWorkflow) SetCalendarVisible(
	ctx context.Context,
	calendarID domaincalendar.CalendarID,
	visible bool,
) error {
	reservation, err := w.reservations.ReserveLocalWrite()
	if err != nil {
		return err
	}
	defer reservation.Release()
	if err := w.cache.SetCalendarVisible(ctx, w.accountID, calendarID, visible); err != nil {
		return fmt.Errorf("set calendar visibility: %w", err)
	}
	return nil
}

// SyncView synchronizes a view with the provider's strategy.
//
// For the primary view it discovers the account's calendars, then syncs the
// primary calendar and, on success, allows event writes from the view in this
// process. It then syncs each visible secondary calendar under its own view
// reservation. A failed discovery or secondary calendar is reported in
// SyncReport and does not fail the sync. Sign-in, account, and cancellation
// failures stop it. A secondary view syncs alone and never makes writes ready.
func (w *CalendarWorkflow) SyncView(ctx context.Context, view domaincalendar.ViewReference) (SyncReport, error) {
	return w.refreshView(ctx, view, false)
}

func (w *CalendarWorkflow) SyncCalendarView(ctx context.Context, view domaincalendar.ViewReference) (SyncReport, error) {
	if err := w.ensureAccount(view.AccountID()); err != nil {
		return SyncReport{}, err
	}
	if view.IsPrimaryCalendar() {
		return SyncReport{}, appshared.ErrUnsupportedOperation
	}
	return w.refreshView(ctx, view, false)
}

func (w *CalendarWorkflow) refreshView(
	ctx context.Context,
	view domaincalendar.ViewReference,
	rebuild bool,
) (SyncReport, error) {
	if err := w.ensureAccount(view.AccountID()); err != nil {
		return SyncReport{}, err
	}
	reservation, err := w.reservations.ReserveCalendarView(view)
	if err != nil {
		return SyncReport{}, err
	}
	defer reservation.Release()
	if !view.IsPrimaryCalendar() {
		return w.syncReservedView(ctx, view, rebuild)
	}
	listErr, err := w.discoverCalendars(ctx)
	if err != nil {
		return SyncReport{}, err
	}
	report, err := w.syncReservedView(ctx, view, rebuild)
	if err != nil {
		return SyncReport{}, err
	}
	w.recovery.MarkCalendarViewSynchronized(view)
	report.CalendarListErr = listErr
	calendars, err := w.cache.ListCalendars(ctx, w.accountID)
	if err != nil {
		report.CalendarListErr = fmt.Errorf("list cached calendars: %w", err)
		return report, nil
	}
	for _, cal := range calendars {
		if cal.IsPrimary() || !cal.Visible() {
			continue
		}
		secondaryReport, secondaryErr := w.syncSecondary(ctx, view.ForCalendar(cal.ID()), rebuild)
		switch {
		case secondaryErr == nil:
			report.ResponseCount += secondaryReport.ResponseCount
		case stopsSync(secondaryErr):
			return SyncReport{}, secondaryErr
		default:
			if report.SecondaryFailures == nil {
				report.SecondaryFailures = make(map[domaincalendar.CalendarID]error)
			}
			report.SecondaryFailures[cal.ID()] = secondaryErr
		}
	}
	return report, nil
}

// stopsSync reports failures that make every further request pointless.
func stopsSync(err error) bool {
	return errors.Is(err, appshared.ErrSignInRequired) || errors.Is(err, appshared.ErrAccountMismatch) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// discoverCalendars returns a failure that does not stop the sync as listErr and
// leaves the cached list intact. A provider without calendar discovery is not a
// failure.
func (w *CalendarWorkflow) discoverCalendars(ctx context.Context) (listErr, err error) {
	found, err := w.provider.ListCalendars(ctx, w.accountID)
	switch {
	case err == nil:
	case stopsSync(err):
		return nil, fmt.Errorf("list calendars: %w", err)
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return nil, nil
	default:
		return fmt.Errorf("list calendars: %w", err), nil
	}
	if err := domaincalendar.ValidateCalendarList(w.accountID, found); err != nil {
		return fmt.Errorf("validate calendars: %w", err), nil
	}
	if err := w.cache.ReplaceCalendars(ctx, w.accountID, found); err != nil {
		if stopsSync(err) {
			return nil, fmt.Errorf("store calendars: %w", err)
		}
		return fmt.Errorf("store calendars: %w", err), nil
	}
	return nil, nil
}

func (w *CalendarWorkflow) syncSecondary(
	ctx context.Context,
	view domaincalendar.ViewReference,
	rebuild bool,
) (SyncReport, error) {
	reservation, err := w.reservations.ReserveCalendarView(view)
	if err != nil {
		return SyncReport{}, err
	}
	defer reservation.Release()
	return w.syncReservedView(ctx, view, rebuild)
}

// syncReservedView needs the caller to hold the view's reservation.
func (w *CalendarWorkflow) syncReservedView(
	ctx context.Context,
	view domaincalendar.ViewReference,
	rebuild bool,
) (SyncReport, error) {
	strategy, err := w.provider.CalendarSyncStrategy(ctx)
	if err != nil {
		return SyncReport{}, fmt.Errorf("read calendar sync strategy: %w", err)
	}
	if rebuild {
		if strategy != SyncByDelta {
			return SyncReport{}, appshared.ErrUnsupportedOperation
		}
		if _, err := w.cache.BeginCalendarFullResync(ctx, view, domainshared.None[domaincalendar.DeltaLink]()); err != nil {
			return SyncReport{}, fmt.Errorf("begin calendar rebuild: %w", err)
		}
		return w.syncDelta(ctx, view)
	}
	switch strategy {
	case SyncByDelta:
		return w.syncDelta(ctx, view)
	case SyncBySnapshot:
		return w.syncSnapshot(ctx, view)
	default:
		return SyncReport{}, appshared.ErrUnsupportedOperation
	}
}

// SyncWriteRequiredViews syncs current, then every other view still marked after
// an event write, so one call clears the account-wide write marker. It stops at
// the first failing view and leaves that view and the remaining ones marked.
func (w *CalendarWorkflow) SyncWriteRequiredViews(
	ctx context.Context,
	current domaincalendar.ViewReference,
) (SyncReport, error) {
	if err := w.ensureAccount(current.AccountID()); err != nil {
		return SyncReport{}, err
	}
	report, err := w.SyncView(ctx, current)
	if err != nil {
		return SyncReport{}, err
	}
	dirty, err := w.cache.CalendarWriteSyncRequiredViews(ctx, w.accountID)
	if err != nil {
		return SyncReport{}, fmt.Errorf("list calendar views needing a sync: %w", err)
	}
	for _, view := range dirty {
		if view.Equal(current) {
			continue
		}
		other, err := w.SyncView(ctx, view)
		if err != nil {
			return SyncReport{}, err
		}
		report.ResponseCount += other.ResponseCount
	}
	return report, nil
}

// RebuildView replaces a delta-backed view from a fresh initial request, for a
// saved cursor the provider rejected. Cached events stay visible until the final
// page commits. It never retries: each call is one user-requested attempt. For
// the primary view it also rebuilds each visible secondary calendar's view.
func (w *CalendarWorkflow) RebuildView(ctx context.Context, view domaincalendar.ViewReference) (SyncReport, error) {
	return w.refreshView(ctx, view, true)
}

// OnlineMeetingSupport is a read-only query that reserves nothing. It returns
// appshared.ErrUnsupportedOperation when the account cannot write online
// meetings.
func (w *CalendarWorkflow) OnlineMeetingSupport(ctx context.Context) (domaincalendar.OnlineMeetingSupport, error) {
	err := w.ensureCalendarActions(ctx, []domainaccount.CalendarAction{domainaccount.CalendarActionWriteOnlineMeetings})
	if err != nil {
		return domaincalendar.OnlineMeetingSupport{}, err
	}
	support, err := w.provider.CalendarOnlineMeetingSupport(ctx, w.accountID)
	if err != nil {
		return domaincalendar.OnlineMeetingSupport{}, fmt.Errorf("read online meeting support: %w", err)
	}
	return support, nil
}

// CreateEvent stages a creation marker and sends it once. An existing
// unresolved marker for the same creation is recovered instead of resent.
func (w *CalendarWorkflow) CreateEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (CreationOutcome, error) {
	reservation, err := w.reserveWrite(ctx, creation.View(), RequiredCreateActions(creation)...)
	if err != nil {
		return CreationOutcome{}, err
	}
	defer reservation.Release()
	stage, err := w.cache.StageEventCreation(ctx, creation)
	if err != nil {
		return CreationOutcome{}, fmt.Errorf("stage event creation: %w", err)
	}
	if creation.Draft().IsRecurring() {
		return w.dispatchRecurringCreation(ctx, creation, stage)
	}
	var event domaincalendar.Occurrence
	if stage == CreationNewlyStaged {
		event, err = w.provider.CreateEvent(ctx, creation)
	} else {
		event, err = w.provider.RecoverEventCreation(ctx, creation)
	}
	return w.finishCreation(ctx, creation, event, err)
}

func (w *CalendarWorkflow) dispatchRecurringCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	stage CreationStage,
) (CreationOutcome, error) {
	var (
		master domaincalendar.SeriesMaster
		err    error
	)
	if stage == CreationNewlyStaged {
		master, err = w.provider.CreateRecurringEvent(ctx, creation)
	} else {
		master, err = w.provider.RecoverRecurringEventCreation(ctx, creation)
	}
	return w.finishRecurringCreation(ctx, creation, master, err)
}

// RecoverEventCreation asks the provider for the outcome of the account's
// unresolved creation. It performs no new creation request.
func (w *CalendarWorkflow) RecoverEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (CreationOutcome, error) {
	reservation, err := w.reserveWrite(ctx, creation.View())
	if err != nil {
		return CreationOutcome{}, err
	}
	defer reservation.Release()
	pending, found, err := w.cache.PendingEventCreation(ctx, w.accountID)
	if err != nil {
		return CreationOutcome{}, fmt.Errorf("load pending event creation: %w", err)
	}
	if !found || pending.IsRejected() || !sameCreation(pending.Creation(), creation) {
		return CreationOutcome{}, ErrPendingCreationNotFound
	}
	if creation.Draft().IsRecurring() {
		master, err := w.provider.RecoverRecurringEventCreation(ctx, creation)
		return w.finishRecurringCreation(ctx, creation, master, err)
	}
	event, err := w.provider.RecoverEventCreation(ctx, creation)
	return w.finishCreation(ctx, creation, event, err)
}

// DiscardRejectedEventCreation removes a creation marker after the user
// accepted that the provider rejected it.
func (w *CalendarWorkflow) DiscardRejectedEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) error {
	if err := w.ensureAccount(creation.View().AccountID()); err != nil {
		return err
	}
	if !creation.View().IsPrimaryCalendar() {
		return appshared.ErrUnsupportedOperation
	}
	reservation, err := w.reservations.ReserveCalendarView(creation.View())
	if err != nil {
		return err
	}
	defer reservation.Release()
	if err := w.cache.MarkEventCreationRejected(ctx, creation); err != nil {
		return fmt.Errorf("mark event creation rejected: %w", err)
	}
	if err := w.cache.DiscardEventCreation(ctx, creation); err != nil {
		return fmt.Errorf("discard event creation: %w", err)
	}
	return nil
}

func (w *CalendarWorkflow) LoadVersionedEvent(
	ctx context.Context,
	event domaincalendar.Occurrence,
) (domaincalendar.VersionedEvent, error) {
	reservation, err := w.reserveWrite(ctx, event.Reference(), recurringAction(event.IsRecurring())...)
	if err != nil {
		return domaincalendar.VersionedEvent{}, err
	}
	defer reservation.Release()
	versioned, err := w.provider.LoadVersionedEvent(ctx, event)
	if err != nil {
		return domaincalendar.VersionedEvent{}, fmt.Errorf("load versioned event: %w", err)
	}
	loaded := versioned.Occurrence()
	if !loaded.Reference().Equal(event.Reference()) || loaded.ID() != event.ID() ||
		loaded.IsRecurring() != event.IsRecurring() || loaded.SeriesMasterID() != event.SeriesMasterID() {
		return domaincalendar.VersionedEvent{}, ErrInvalidVersionedEvent
	}
	return versioned, nil
}

func (w *CalendarWorkflow) LoadVersionedSeriesMaster(
	ctx context.Context,
	view domaincalendar.ViewReference,
	masterID domainshared.EventID,
) (domaincalendar.VersionedSeriesMaster, error) {
	reservation, err := w.reserveWrite(ctx, view, domainaccount.CalendarActionWriteRecurringEvents)
	if err != nil {
		return domaincalendar.VersionedSeriesMaster{}, err
	}
	defer reservation.Release()
	versioned, err := w.provider.LoadVersionedSeriesMaster(ctx, view, masterID)
	if err != nil {
		return domaincalendar.VersionedSeriesMaster{}, fmt.Errorf("load versioned series master: %w", err)
	}
	if loaded := versioned.Master(); !loaded.Reference().Equal(view) || loaded.ID() != masterID {
		return domaincalendar.VersionedSeriesMaster{}, ErrInvalidVersionedEvent
	}
	return versioned, nil
}

// UpdateEvent updates a versioned event once.
//
// Every synced view is marked before dispatch. A definite rejection clears
// the markers. A changed event or an uncertain outcome keeps them until the
// views sync.
func (w *CalendarWorkflow) UpdateEvent(ctx context.Context, update domaincalendar.EventUpdate) (UpdateOutcome, error) {
	view := update.Source().Occurrence().Reference()
	reservation, err := w.reserveMarkedWrite(ctx, view, RequiredUpdateActions(update)...)
	if err != nil {
		return UpdateOutcome{}, err
	}
	defer reservation.Release()
	event, err := w.provider.UpdateEvent(ctx, update)
	if err != nil {
		return UpdateOutcome{}, w.finishFailedWrite(ctx, fmt.Errorf("update event: %w", err), ErrUpdateOutcomeUnknown)
	}
	declined := !update.Confirms(event)
	if declined && !update.ConfirmsWithoutOnlineMeeting(event) {
		return UpdateOutcome{}, ErrInvalidUpdateConfirmation
	}
	return UpdateOutcome{
		Event:                   event,
		CacheErr:                w.cache.CommitEventUpdate(ctx, update, event),
		OnlineMeetingNotEnabled: declined,
	}, nil
}

// DeleteEvent follows the marker rules of UpdateEvent.
func (w *CalendarWorkflow) DeleteEvent(ctx context.Context, event domaincalendar.VersionedEvent) (DeletionOutcome, error) {
	view := event.Occurrence().Reference()
	reservation, err := w.reserveMarkedWrite(ctx, view, RequiredDeleteActions(event.Occurrence())...)
	if err != nil {
		return DeletionOutcome{}, err
	}
	defer reservation.Release()
	if err := w.provider.DeleteEvent(ctx, event); err != nil {
		return DeletionOutcome{}, w.finishFailedWrite(ctx, fmt.Errorf("delete event: %w", err), ErrDeleteOutcomeUnknown)
	}
	return DeletionOutcome{CacheErr: w.cache.CommitEventDeletion(ctx, event)}, nil
}

// UpdateSeriesMaster follows the marker rules of UpdateEvent.
func (w *CalendarWorkflow) UpdateSeriesMaster(
	ctx context.Context,
	update domaincalendar.SeriesMasterUpdate,
) (SeriesUpdateOutcome, error) {
	view := update.Source().Master().Reference()
	reservation, err := w.reserveMarkedWrite(ctx, view, RequiredSeriesMasterUpdateActions(update)...)
	if err != nil {
		return SeriesUpdateOutcome{}, err
	}
	defer reservation.Release()
	master, err := w.provider.UpdateSeriesMaster(ctx, update)
	if err != nil {
		return SeriesUpdateOutcome{}, w.finishFailedWrite(ctx, fmt.Errorf("update series master: %w", err), ErrUpdateOutcomeUnknown)
	}
	declined := !update.Confirms(master)
	if declined && !update.ConfirmsWithoutOnlineMeeting(master) {
		return SeriesUpdateOutcome{}, ErrInvalidUpdateConfirmation
	}
	return SeriesUpdateOutcome{
		Master:                  master,
		CacheErr:                w.cache.CommitSeriesMasterUpdate(ctx, update, master),
		OnlineMeetingNotEnabled: declined,
		NeedsSync:               update.ChangesSchedule(),
	}, nil
}

// DeleteSeriesMaster follows the marker rules of UpdateEvent.
func (w *CalendarWorkflow) DeleteSeriesMaster(
	ctx context.Context,
	master domaincalendar.VersionedSeriesMaster,
) (DeletionOutcome, error) {
	view := master.Master().Reference()
	reservation, err := w.reserveMarkedWrite(ctx, view, RequiredDeleteSeriesMasterActions(master.Master())...)
	if err != nil {
		return DeletionOutcome{}, err
	}
	defer reservation.Release()
	if err := w.provider.DeleteSeriesMaster(ctx, master); err != nil {
		return DeletionOutcome{}, w.finishFailedWrite(ctx, fmt.Errorf("delete series master: %w", err), ErrDeleteOutcomeUnknown)
	}
	return DeletionOutcome{CacheErr: w.cache.CommitSeriesMasterDeletion(ctx, master)}, nil
}

// LoadVersionedInvitation returns ErrEventNotRespondable for an event that is
// not an invitation or is cancelled, and for a whole-series load of a one-off
// event.
func (w *CalendarWorkflow) LoadVersionedInvitation(
	ctx context.Context,
	event domaincalendar.Occurrence,
	wholeSeries bool,
) (domaincalendar.VersionedInvitation, error) {
	if !event.CanRespond() {
		return domaincalendar.VersionedInvitation{}, ErrEventNotRespondable
	}
	eventID := event.ID()
	if wholeSeries {
		masterID, recurring := event.SeriesMasterID().Get()
		if !recurring {
			return domaincalendar.VersionedInvitation{}, ErrEventNotRespondable
		}
		eventID = masterID
	}
	view := event.Reference()
	reservation, err := w.reserveWrite(ctx, view, domainaccount.CalendarActionWriteMeetingInvites)
	if err != nil {
		return domaincalendar.VersionedInvitation{}, err
	}
	defer reservation.Release()
	invitation, err := w.provider.LoadVersionedInvitation(ctx, view, eventID, wholeSeries)
	if err != nil {
		return domaincalendar.VersionedInvitation{}, fmt.Errorf("load versioned invitation: %w", err)
	}
	if !invitation.View().Equal(view) || invitation.EventID() != eventID || invitation.IsSeriesMaster() != wholeSeries {
		return domaincalendar.VersionedInvitation{}, ErrInvalidVersionedEvent
	}
	return invitation, nil
}

// RespondToInvitation answers a versioned invitation once.
//
// Every synced view is marked before dispatch. A definite rejection clears the
// markers. A changed invitation or an uncertain outcome keeps them until the
// views sync. An accepted response keeps them too, because the server applies
// it afterwards and an invitation that was declined may leave the calendar:
// the caller syncs the views, which clears them. The response is never retried.
func (w *CalendarWorkflow) RespondToInvitation(
	ctx context.Context,
	request domaincalendar.MeetingResponseRequest,
) (ResponseOutcome, error) {
	view := request.Invitation().View()
	reservation, err := w.reserveMarkedWrite(ctx, view, domainaccount.CalendarActionWriteMeetingInvites)
	if err != nil {
		return ResponseOutcome{}, err
	}
	defer reservation.Release()
	if err := w.provider.RespondToInvitation(ctx, request); err != nil {
		return ResponseOutcome{}, w.finishFailedWrite(
			ctx, fmt.Errorf("respond to invitation: %w", err), ErrResponseOutcomeUnknown)
	}
	return ResponseOutcome{NeedsSync: true}, nil
}

func RequiredLoadActions(event domaincalendar.Occurrence) []domainaccount.CalendarAction {
	return append([]domainaccount.CalendarAction{domainaccount.CalendarActionViewEvents},
		recurringAction(event.IsRecurring())...)
}

// RequiredDeleteActions includes the meeting action for an event with attendees,
// who are told it is cancelled.
func RequiredDeleteActions(event domaincalendar.Occurrence) []domainaccount.CalendarAction {
	return append(append([]domainaccount.CalendarAction{domainaccount.CalendarActionDeleteEvent},
		recurringAction(event.IsRecurring())...), meetingAction(event.HasAttendees())...)
}

func RequiredDeleteSeriesMasterActions(master domaincalendar.SeriesMaster) []domainaccount.CalendarAction {
	return append([]domainaccount.CalendarAction{
		domainaccount.CalendarActionDeleteEvent,
		domainaccount.CalendarActionWriteRecurringEvents,
	}, meetingAction(len(master.Attendees()) > 0)...)
}

func RequiredCreateActions(creation domaincalendar.EventCreation) []domainaccount.CalendarAction {
	draft := creation.Draft()
	return append(append(requiredWriteActions(
		domainaccount.CalendarActionCreateEvent,
		draft.Time().IsAllDay(),
		draft.Reminder(),
		draft.OnlineMeeting(),
	), recurringAction(draft.IsRecurring())...), meetingAction(len(draft.Attendees()) > 0)...)
}

// RequiredUpdateActions includes the meeting action when the event has or will
// have attendees, who are emailed every change.
func RequiredUpdateActions(update domaincalendar.EventUpdate) []domainaccount.CalendarAction {
	draft := update.Draft()
	source := update.Source().Occurrence()
	involvesAllDay := source.Time().IsAllDay() || draft.Time().IsAllDay()
	involvesAttendees := source.HasAttendees() || len(draft.Attendees()) > 0
	return append(append(requiredWriteActions(
		domainaccount.CalendarActionUpdateEvent,
		involvesAllDay,
		draft.Reminder(),
		draft.OnlineMeeting(),
	), recurringAction(source.IsRecurring())...), meetingAction(involvesAttendees)...)
}

func RequiredSeriesMasterUpdateActions(update domaincalendar.SeriesMasterUpdate) []domainaccount.CalendarAction {
	draft := update.Draft()
	source := update.Source().Master()
	involvesAllDay := source.Time().IsAllDay() || draft.Time().IsAllDay()
	involvesAttendees := len(source.Attendees()) > 0 || len(draft.Attendees()) > 0
	return append(append(requiredWriteActions(
		domainaccount.CalendarActionUpdateEvent,
		involvesAllDay,
		draft.Reminder(),
		draft.OnlineMeeting(),
	), domainaccount.CalendarActionWriteRecurringEvents), meetingAction(involvesAttendees)...)
}

func meetingAction(attendees bool) []domainaccount.CalendarAction {
	if !attendees {
		return nil
	}
	return []domainaccount.CalendarAction{domainaccount.CalendarActionWriteMeetingInvites}
}

func recurringAction(recurring bool) []domainaccount.CalendarAction {
	if !recurring {
		return nil
	}
	return []domainaccount.CalendarAction{domainaccount.CalendarActionWriteRecurringEvents}
}

func requiredWriteActions(
	action domainaccount.CalendarAction,
	allDay bool,
	reminder domaincalendar.ReminderSetting,
	onlineMeeting domaincalendar.OnlineMeetingSetting,
) []domainaccount.CalendarAction {
	actions := []domainaccount.CalendarAction{action}
	if allDay {
		actions = append(actions, domainaccount.CalendarActionWriteAllDayEvents)
	}
	if reminder.IsSpecified() {
		actions = append(actions, domainaccount.CalendarActionWriteEventReminders)
	}
	if onlineMeeting.IsSpecified() {
		actions = append(actions, domainaccount.CalendarActionWriteOnlineMeetings)
	}
	return actions
}

func (w *CalendarWorkflow) reserveWrite(
	ctx context.Context,
	view domaincalendar.ViewReference,
	actions ...domainaccount.CalendarAction,
) (*appshared.Reservation, error) {
	if err := w.ensureAccount(view.AccountID()); err != nil {
		return nil, err
	}
	if !view.IsPrimaryCalendar() {
		return nil, appshared.ErrUnsupportedOperation
	}
	if err := w.ensureCalendarActions(ctx, actions); err != nil {
		return nil, err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return nil, err
	}
	readiness, err := w.writeReadiness(ctx, view)
	if err == nil && readiness != appshared.CalendarWriteReady {
		err = ErrCalendarWriteSyncRequired
	}
	if err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

func (w *CalendarWorkflow) reserveMarkedWrite(
	ctx context.Context,
	view domaincalendar.ViewReference,
	actions ...domainaccount.CalendarAction,
) (*appshared.Reservation, error) {
	reservation, err := w.reserveWrite(ctx, view, actions...)
	if err != nil {
		return nil, err
	}
	if err := w.cache.MarkCalendarWriteSyncRequired(ctx, view); err != nil {
		reservation.Release()
		return nil, fmt.Errorf("commit calendar write marker: %w", err)
	}
	return reservation, nil
}

func (w *CalendarWorkflow) ensureCalendarActions(
	ctx context.Context,
	actions []domainaccount.CalendarAction,
) error {
	if len(actions) == 0 {
		return nil
	}
	capabilities, err := w.provider.CalendarCapabilities(ctx)
	if err != nil {
		return fmt.Errorf("read calendar capabilities: %w", err)
	}
	for _, action := range actions {
		if !capabilities.Supports(action) {
			return appshared.ErrUnsupportedOperation
		}
	}
	return nil
}

func (w *CalendarWorkflow) writeReadiness(
	ctx context.Context,
	view domaincalendar.ViewReference,
) (appshared.CalendarWriteReadiness, error) {
	replacing, err := w.cache.AccountHasActiveReplacement(ctx, w.accountID)
	if err != nil {
		return 0, fmt.Errorf("read calendar replacement state: %w", err)
	}
	marked, err := w.cache.AccountHasCalendarWriteSyncRequired(ctx, w.accountID)
	if err != nil {
		return 0, fmt.Errorf("read calendar write markers: %w", err)
	}
	if replacing || marked {
		return appshared.CalendarAccountSyncRequired, nil
	}
	return w.recovery.CalendarWriteReadiness(view), nil
}

// finishFailedWrite clears the account's write markers after a definite
// provider failure. A changed event or an uncertain outcome keeps them.
func (w *CalendarWorkflow) finishFailedWrite(ctx context.Context, cause, unknown error) error {
	if errors.Is(cause, ErrEventChanged) || appshared.OutcomeUnknown(cause, unknown) {
		return cause
	}
	if err := w.cache.ClearCalendarWriteSyncRequired(ctx, w.accountID); err != nil {
		return errors.Join(cause, fmt.Errorf("clear calendar write markers: %w", err))
	}
	return cause
}

func (w *CalendarWorkflow) finishCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	event domaincalendar.Occurrence,
	providerErr error,
) (CreationOutcome, error) {
	switch {
	case errors.Is(providerErr, ErrEventCreationRejected):
		return w.clearRejectedCreation(ctx, creation, providerErr), nil
	case providerErr != nil:
		return CreationOutcome{}, fmt.Errorf("create event: %w", providerErr)
	}
	declined := !confirmsCreation(creation, event)
	if declined && !confirmsCreationWithoutOnlineMeeting(creation, event) {
		return CreationOutcome{}, ErrInvalidConfirmation
	}
	outcome := CreationOutcome{Kind: CreationCached, Event: event, OnlineMeetingNotEnabled: declined}
	if err := w.cache.CommitEventCreation(ctx, creation, event); err != nil {
		outcome.Kind, outcome.CacheErr = CreationConfirmedButNotCached, err
	}
	return outcome, nil
}

func (w *CalendarWorkflow) finishRecurringCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	master domaincalendar.SeriesMaster,
	providerErr error,
) (CreationOutcome, error) {
	switch {
	case errors.Is(providerErr, ErrEventCreationRejected):
		return w.clearRejectedCreation(ctx, creation, providerErr), nil
	case providerErr != nil:
		return CreationOutcome{}, fmt.Errorf("create recurring event: %w", providerErr)
	}
	declined := !confirmsRecurringCreation(creation, master)
	if declined && !confirmsRecurringCreationWithoutOnlineMeeting(creation, master) {
		return CreationOutcome{}, ErrInvalidConfirmation
	}
	outcome := CreationOutcome{
		Kind:                    CreationCached,
		SeriesMaster:            domainshared.Some(master),
		OnlineMeetingNotEnabled: declined,
		NeedsSync:               true,
	}
	if err := w.cache.CommitRecurringEventCreation(ctx, creation, master); err != nil {
		outcome.Kind, outcome.CacheErr = CreationConfirmedButNotCached, err
	}
	return outcome, nil
}

func (w *CalendarWorkflow) clearRejectedCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	rejection error,
) CreationOutcome {
	err := w.cache.MarkEventCreationRejected(ctx, creation)
	if err == nil {
		err = w.cache.DiscardEventCreation(ctx, creation)
	}
	if err != nil {
		return CreationOutcome{Kind: CreationRejectedButPending, CacheErr: err, RejectionErr: rejection}
	}
	return CreationOutcome{Kind: CreationRejected, RejectionErr: rejection}
}

func (w *CalendarWorkflow) syncSnapshot(ctx context.Context, view domaincalendar.ViewReference) (SyncReport, error) {
	response, err := w.provider.CalendarViewSnapshot(ctx, view)
	if err != nil {
		return SyncReport{}, fmt.Errorf("load calendar snapshot: %w", err)
	}
	if err := appshared.NewSyncAttempt().AddResponseBytes(response.ResponseBytes); err != nil {
		return SyncReport{}, err
	}
	if _, err := w.cache.ReplaceCalendarSnapshot(ctx, view, response.Occurrences, time.Now().UTC()); err != nil {
		return SyncReport{}, fmt.Errorf("replace calendar snapshot: %w", err)
	}
	return SyncReport{ResponseCount: 1}, nil
}

func (w *CalendarWorkflow) syncDelta(ctx context.Context, view domaincalendar.ViewReference) (SyncReport, error) {
	state, err := w.cache.EnsureView(ctx, view)
	if err != nil {
		return SyncReport{}, fmt.Errorf("load calendar view state: %w", err)
	}
	attempt := appshared.NewSyncAttempt()
	for {
		request := state.Request()
		link, resuming := request.Get()
		if err := attempt.StartRequest(link.Value(), !resuming); err != nil {
			return SyncReport{}, err
		}
		response, err := w.provider.CalendarDeltaPage(ctx, view, request)
		if err != nil {
			return SyncReport{}, fmt.Errorf("load calendar delta page: %w", err)
		}
		if resetLink, responseBytes, isReset := response.Reset(); isReset {
			if !resuming {
				return SyncReport{}, appshared.ErrInvalidResponse
			}
			if err := attempt.AddResponseBytes(responseBytes); err != nil {
				return SyncReport{}, err
			}
			if state, err = w.cache.BeginCalendarFullResync(ctx, view, resetLink); err != nil {
				return SyncReport{}, fmt.Errorf("begin calendar replacement: %w", err)
			}
			if err := attempt.RestartAfterReset(); err != nil {
				return SyncReport{}, err
			}
			continue
		}
		page, responseBytes, _ := response.Page()
		next := page.Progress()
		if err := attempt.AcceptPage(responseBytes, next.Link().Value(), !next.IsComplete()); err != nil {
			return SyncReport{}, err
		}
		if state, err = w.cache.CommitCalendarDeltaPage(ctx, view, page, time.Now().UTC()); err != nil {
			return SyncReport{}, fmt.Errorf("commit calendar delta page: %w", err)
		}
		complete := !state.NextLink().IsSome()
		if err := attempt.PageCommitted(complete); err != nil {
			return SyncReport{}, err
		}
		if complete {
			return SyncReport{ResponseCount: attempt.Pages()}, nil
		}
	}
}

func (w *CalendarWorkflow) ensureAccount(accountID domainshared.AccountID) error {
	if accountID != w.accountID {
		return appshared.ErrAccountMismatch
	}
	return nil
}

func confirmsCreation(creation domaincalendar.EventCreation, event domaincalendar.Occurrence) bool {
	return confirmsCreationExceptOnlineMeeting(creation, event) &&
		creation.Draft().OnlineMeeting().Matches(event.IsOnlineMeeting())
}

func confirmsCreationWithoutOnlineMeeting(
	creation domaincalendar.EventCreation,
	event domaincalendar.Occurrence,
) bool {
	return confirmsCreationExceptOnlineMeeting(creation, event) &&
		creation.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn &&
		!event.IsOnlineMeeting()
}

func confirmsCreationExceptOnlineMeeting(
	creation domaincalendar.EventCreation,
	event domaincalendar.Occurrence,
) bool {
	subject, hasSubject := event.Subject().Get()
	return event.Reference().Equal(creation.View()) &&
		hasSubject && subject == creation.Draft().Subject() &&
		event.Time().Equal(creation.Draft().Time()) &&
		creation.Draft().Reminder().Matches(event.Reminder()) &&
		domaincalendar.AttendeesMatch(creation.Draft().Attendees(), event.Attendees()) &&
		event.OverlapsView()
}

func confirmsRecurringCreation(creation domaincalendar.EventCreation, master domaincalendar.SeriesMaster) bool {
	return confirmsRecurringCreationExceptOnlineMeeting(creation, master) &&
		creation.Draft().OnlineMeeting().Matches(master.IsOnlineMeeting())
}

func confirmsRecurringCreationWithoutOnlineMeeting(
	creation domaincalendar.EventCreation,
	master domaincalendar.SeriesMaster,
) bool {
	return confirmsRecurringCreationExceptOnlineMeeting(creation, master) &&
		creation.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn &&
		!master.IsOnlineMeeting()
}

func confirmsRecurringCreationExceptOnlineMeeting(
	creation domaincalendar.EventCreation,
	master domaincalendar.SeriesMaster,
) bool {
	draft := creation.Draft()
	recurrence, recurring := draft.Recurrence().Get()
	return recurring &&
		master.Reference().Equal(creation.View()) &&
		master.Subject() == draft.Subject() &&
		master.Time().Equal(draft.Time()) &&
		master.Time().Overlaps(creation.View().Range()) &&
		master.Recurrence().MatchesConfirmed(recurrence) &&
		draft.Reminder().Matches(master.Reminder()) &&
		domaincalendar.AttendeesMatch(draft.Attendees(), master.Attendees())
}

func sameCreation(a, b domaincalendar.EventCreation) bool {
	return a.ID() == b.ID() &&
		a.View().Equal(b.View()) &&
		a.Draft().Subject() == b.Draft().Subject() &&
		a.Draft().Time().Equal(b.Draft().Time()) &&
		a.Draft().Reminder() == b.Draft().Reminder() &&
		a.Draft().OnlineMeeting() == b.Draft().OnlineMeeting() &&
		a.Draft().Recurrence() == b.Draft().Recurrence() &&
		domaincalendar.AttendeesEqualTarget(a.Draft().Attendees(), b.Draft().Attendees())
}
