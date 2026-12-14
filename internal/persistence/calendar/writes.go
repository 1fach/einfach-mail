package calendar

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

const synchronizedViewPredicate = `(
	last_sync_seconds IS NOT NULL
	OR EXISTS (
		SELECT 1 FROM calendar_view_snapshot_state AS snap
		WHERE snap.account_id = calendar_view_sync_state.account_id
		  AND snap.range_start_seconds = calendar_view_sync_state.range_start_seconds
		  AND snap.range_start_nanoseconds = calendar_view_sync_state.range_start_nanoseconds
		  AND snap.range_end_seconds = calendar_view_sync_state.range_end_seconds
		  AND snap.range_end_nanoseconds = calendar_view_sync_state.range_end_nanoseconds
		  AND snap.local_start_julian_day = calendar_view_sync_state.local_start_julian_day
		  AND snap.local_end_julian_day = calendar_view_sync_state.local_end_julian_day
		  AND snap.calendar_id = calendar_view_sync_state.calendar_id
	)
)`

// AccountHasActiveReplacement reports whether any view of accountID has an incomplete replacement scan.
func (c *Cache) AccountHasActiveReplacement(
	ctx context.Context,
	accountID domainshared.AccountID,
) (bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return false, err
	}
	db, err := c.db()
	if err != nil {
		return false, err
	}
	var active bool
	err = db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM calendar_view_sync_state
			WHERE account_id = ?1 AND calendar_id = '' AND replacement_active = 1
		)`,
		accountID.Value(),
	).Scan(&active)
	if err != nil {
		return false, mapStorageError("check active calendar replacement", err)
	}
	return active, nil
}

// MarkCalendarWriteSyncRequired marks every previously synchronized view of the account before an event write.
func (c *Cache) MarkCalendarWriteSyncRequired(ctx context.Context, view domaincalendar.ViewReference) error {
	scope, err := c.checkPrimaryView(view)
	if err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := view.AccountID().Value()
		var sourceSynced bool
		if err := tx.QueryRowContext(
			ctx,
			`SELECT EXISTS (
				SELECT 1 FROM calendar_view_sync_state`+calendarScopeFilterSQL+` AND `+synchronizedViewPredicate+`
			)`,
			scope.params(accountID)...,
		).Scan(&sourceSynced); err != nil {
			return mapStorageError("check source calendar view sync state", err)
		}
		if !sourceSynced {
			return appshared.ErrCacheInvalidData
		}
		return markWriteSyncRequiredForAccount(ctx, tx, accountID)
	})
}

// markWriteSyncRequiredForAccount marks every synchronized view of the account for a sync.
func markWriteSyncRequiredForAccount(ctx context.Context, exec sqlExecutor, accountID string) error {
	if _, err := exec.ExecContext(
		ctx,
		`UPDATE calendar_view_sync_state
		 SET write_sync_required = 1
		 WHERE account_id = ?1 AND calendar_id = '' AND `+synchronizedViewPredicate,
		accountID,
	); err != nil {
		return mapStorageError("mark calendar write sync required", err)
	}
	return nil
}

// AccountHasCalendarWriteSyncRequired reports whether any view of accountID requires a sync after a write.
func (c *Cache) AccountHasCalendarWriteSyncRequired(
	ctx context.Context,
	accountID domainshared.AccountID,
) (bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return false, err
	}
	db, err := c.db()
	if err != nil {
		return false, err
	}
	var required bool
	err = db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM calendar_view_sync_state
			WHERE account_id = ?1 AND calendar_id = '' AND write_sync_required = 1
		)`,
		accountID.Value(),
	).Scan(&required)
	if err != nil {
		return false, mapStorageError("check calendar write sync required", err)
	}
	return required, nil
}

// CalendarWriteSyncRequiredViews lists every view of accountID that still needs a sync after an event write.
func (c *Cache) CalendarWriteSyncRequiredViews(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domaincalendar.ViewReference, error) {
	if err := c.checkAccount(accountID); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	scopes, err := calendarScopesWhere(ctx, db, accountID.Value(), " AND write_sync_required = 1")
	if err != nil {
		return nil, err
	}
	views := make([]domaincalendar.ViewReference, 0, len(scopes))
	for _, scope := range scopes {
		viewRange, err := scope.viewRange()
		if err != nil {
			return nil, err
		}
		views = append(views, domaincalendar.NewViewReference(accountID, viewRange))
	}
	return views, nil
}

// ClearCalendarWriteSyncRequired clears every write recovery marker for accountID.
func (c *Cache) ClearCalendarWriteSyncRequired(ctx context.Context, accountID domainshared.AccountID) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		return clearWriteMarkers(ctx, tx, accountID.Value())
	})
}

// StageEventCreation atomically stores a new creation or identifies the matching unresolved one.
func (c *Cache) StageEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (appcalendar.CreationStage, error) {
	scope, err := c.checkPrimaryView(creation.View())
	if err != nil {
		return 0, err
	}
	if err := validateStagedCreation(creation); err != nil {
		return 0, err
	}

	var stage appcalendar.CreationStage
	err = c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := creation.View().AccountID().Value()
		if err := insertCalendarViewState(ctx, tx, accountID, scope); err != nil {
			return err
		}
		existing, found, err := readPendingEventCreation(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if found {
			if existing.IsRejected() || !creationsEqual(existing.Creation(), creation) {
				return appcalendar.ErrCreationAlreadyPending
			}
			stage = appcalendar.CreationExistingUnresolved
			return nil
		}
		if err := writePendingEventCreation(ctx, tx, creation, scope); err != nil {
			return err
		}
		stage = appcalendar.CreationNewlyStaged
		return nil
	})
	if err != nil {
		return 0, err
	}
	return stage, nil
}

// PendingEventCreation returns the account's pending event creation marker, if present.
func (c *Cache) PendingEventCreation(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domaincalendar.PendingEventCreation, bool, error) {
	if err := c.checkAccount(accountID); err != nil {
		return domaincalendar.PendingEventCreation{}, false, err
	}
	db, err := c.db()
	if err != nil {
		return domaincalendar.PendingEventCreation{}, false, err
	}
	return readPendingEventCreation(ctx, db, accountID.Value())
}

// MarkEventCreationRejected records a definitive provider rejection of creation.
func (c *Cache) MarkEventCreationRejected(ctx context.Context, creation domaincalendar.EventCreation) error {
	if _, err := c.checkPrimaryView(creation.View()); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := creation.View().AccountID().Value()
		pending, found, err := readPendingEventCreation(ctx, tx, accountID)
		if err != nil || !found {
			return err
		}
		if !creationsEqual(pending.Creation(), creation) {
			return appcalendar.ErrCreationAlreadyPending
		}
		res, err := tx.ExecContext(
			ctx,
			`UPDATE calendar_pending_event_creation
			 SET resolution = 'rejected'
			 WHERE account_id = ?1 AND creation_id = ?2`,
			accountID,
			creation.ID().UUID().String(),
		)
		if err != nil {
			return mapStorageError("mark event creation rejected", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect rejected creation rows", err)
		}
		if affected != 1 {
			return appshared.ErrCacheInvalidData
		}
		return nil
	})
}

// DiscardEventCreation removes the matching rejected creation.
func (c *Cache) DiscardEventCreation(ctx context.Context, creation domaincalendar.EventCreation) error {
	if _, err := c.checkPrimaryView(creation.View()); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := creation.View().AccountID().Value()
		pending, found, err := readPendingEventCreation(ctx, tx, accountID)
		if err != nil || !found {
			return err
		}
		if !pending.IsRejected() || !creationsEqual(pending.Creation(), creation) {
			return appcalendar.ErrCreationAlreadyPending
		}
		res, err := tx.ExecContext(
			ctx,
			`DELETE FROM calendar_pending_event_creation
			 WHERE account_id = ?1 AND creation_id = ?2`,
			accountID,
			creation.ID().UUID().String(),
		)
		if err != nil {
			return mapStorageError("discard rejected event creation", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect discarded creation rows", err)
		}
		if affected != 1 {
			return appshared.ErrCacheInvalidData
		}
		return nil
	})
}

// CommitEventCreation stores a confirmed event and clears the matching creation marker atomically.
func (c *Cache) CommitEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	event domaincalendar.Occurrence,
) error {
	scope, err := c.checkPrimaryView(creation.View())
	if err != nil {
		return err
	}
	if err := c.checkAccount(event.Reference().AccountID()); err != nil {
		return err
	}
	if !confirmsCreation(creation, event) {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := creation.View().AccountID().Value()
		pending, found, err := readPendingEventCreation(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if !found || pending.IsRejected() || !creationsEqual(pending.Creation(), creation) {
			return appshared.ErrCacheInvalidData
		}
		if err := writeCalendarEvent(ctx, tx, scope, event); err != nil {
			return err
		}
		// Other cached periods that overlap the event show it too, so
		// switching from the period it was created in does not hide it.
		cached, err := cachedCalendarScopes(ctx, tx, accountID)
		if err != nil {
			return err
		}
		others := slices.DeleteFunc(cached, func(s calendarScope) bool { return s == scope })
		if err := writeEventToCachedScopes(ctx, tx, others, event); err != nil {
			return err
		}
		return deletePendingCreation(ctx, tx, accountID, creation)
	})
}

// CommitRecurringEventCreation clears the matching creation marker and marks
// every synchronized view for a sync, atomically. It stores no occurrence: the
// provider's next delta round delivers the series' occurrences, so the cache
// never holds an invented copy of the series master.
func (c *Cache) CommitRecurringEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
	master domaincalendar.SeriesMaster,
) error {
	if _, err := c.checkPrimaryView(creation.View()); err != nil {
		return err
	}
	if err := c.checkAccount(master.Reference().AccountID()); err != nil {
		return err
	}
	if !creation.Draft().IsRecurring() || !confirmsRecurringCreation(creation, master) {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := creation.View().AccountID().Value()
		pending, found, err := readPendingEventCreation(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if !found || pending.IsRejected() || !creationsEqual(pending.Creation(), creation) {
			return appshared.ErrCacheInvalidData
		}
		if err := deletePendingCreation(ctx, tx, accountID, creation); err != nil {
			return err
		}
		return markWriteSyncRequiredForAccount(ctx, tx, accountID)
	})
}

func deletePendingCreation(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	creation domaincalendar.EventCreation,
) error {
	res, err := exec.ExecContext(
		ctx,
		`DELETE FROM calendar_pending_event_creation
		 WHERE account_id = ?1 AND creation_id = ?2`,
		accountID,
		creation.ID().UUID().String(),
	)
	if err != nil {
		return mapStorageError("delete committed event creation", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect committed creation rows", err)
	}
	if affected != 1 {
		return appshared.ErrCacheInvalidData
	}
	return nil
}

// CommitEventUpdate replaces every cached copy of a confirmed updated event and clears write markers.
func (c *Cache) CommitEventUpdate(
	ctx context.Context,
	update domaincalendar.EventUpdate,
	event domaincalendar.Occurrence,
) error {
	sourceView := update.Source().Occurrence().Reference()
	sourceScope, err := c.checkPrimaryView(sourceView)
	if err != nil {
		return err
	}
	if err := c.checkAccount(event.Reference().AccountID()); err != nil {
		return err
	}
	// The server may apply an update without an online meeting it declined to add.
	if !update.Confirms(event) && !update.ConfirmsWithoutOnlineMeeting(event) {
		return appshared.ErrCacheInvalidData
	}
	source := update.Source().Occurrence()
	if !keepsSeriesMembership(source, event) {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := sourceView.AccountID().Value()
		if err := requireCachedSourceView(ctx, tx, accountID, sourceScope); err != nil {
			return err
		}
		scopes, err := cachedCalendarScopes(ctx, tx, accountID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM calendar_events WHERE account_id = ?1 AND calendar_id = '' AND event_id = ?2`,
			accountID,
			event.ID().Value(),
		); err != nil {
			return mapStorageError("delete stale event copies before update", err)
		}
		if err := deleteSeriesMembership(ctx, tx, accountID, event.ID()); err != nil {
			return err
		}
		if err := writeEventToCachedScopes(ctx, tx, scopes, event); err != nil {
			return err
		}
		return clearWriteMarkers(ctx, tx, accountID)
	})
}

// keepsSeriesMembership reports whether an update leaves the event in its series.
// An edited occurrence of a series becomes an exception of the same series; a
// one-off event stays one.
func keepsSeriesMembership(source, updated domaincalendar.Occurrence) bool {
	if !source.IsRecurring() {
		return !updated.IsRecurring()
	}
	return updated.Kind() == domaincalendar.OccurrenceSeriesException &&
		updated.SeriesMasterID() == source.SeriesMasterID()
}

// deleteSeriesMembership drops the instance and exception rows of the event in
// every cached view, so the event is no longer part of a series until a caller
// links it again.
func deleteSeriesMembership(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	eventID domainshared.EventID,
) error {
	for _, table := range []string{"calendar_series_instance", "calendar_series_exception"} {
		if _, err := exec.ExecContext(
			ctx,
			`DELETE FROM `+table+` WHERE account_id = ?1 AND calendar_id = '' AND event_id = ?2 AND is_rebuild = 0`,
			accountID,
			eventID.Value(),
		); err != nil {
			return mapStorageError("delete calendar series membership", err)
		}
	}
	return nil
}

// CommitEventDeletion removes every cached copy of a confirmed deleted event and clears write markers.
func (c *Cache) CommitEventDeletion(ctx context.Context, event domaincalendar.VersionedEvent) error {
	sourceView := event.Occurrence().Reference()
	sourceScope, err := c.checkPrimaryView(sourceView)
	if err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := sourceView.AccountID().Value()
		if err := requireCachedSourceView(ctx, tx, accountID, sourceScope); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM calendar_events WHERE account_id = ?1 AND calendar_id = '' AND event_id = ?2`,
			accountID,
			event.Occurrence().ID().Value(),
		); err != nil {
			return mapStorageError("delete event copies", err)
		}
		if err := deleteSeriesMembership(ctx, tx, accountID, event.Occurrence().ID()); err != nil {
			return err
		}
		return clearWriteMarkers(ctx, tx, accountID)
	})
}

// CommitSeriesMasterUpdate stores a confirmed series update. A template update
// rewrites the series' occurrences that are not exceptions in every cached view
// that knows the series, and clears the write markers. A schedule update keeps
// every synchronized view marked, so the next sync replaces the occurrences.
func (c *Cache) CommitSeriesMasterUpdate(
	ctx context.Context,
	update domaincalendar.SeriesMasterUpdate,
	master domaincalendar.SeriesMaster,
) error {
	sourceView := update.Source().Master().Reference()
	sourceScope, err := c.checkPrimaryView(sourceView)
	if err != nil {
		return err
	}
	if err := c.checkAccount(master.Reference().AccountID()); err != nil {
		return err
	}
	if !update.Confirms(master) && !update.ConfirmsWithoutOnlineMeeting(master) {
		return appshared.ErrCacheInvalidData
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := sourceView.AccountID().Value()
		if err := requireCachedSourceView(ctx, tx, accountID, sourceScope); err != nil {
			return err
		}
		if update.ChangesSchedule() {
			return markWriteSyncRequiredForAccount(ctx, tx, accountID)
		}
		if err := rewriteSeriesTemplates(ctx, tx, master); err != nil {
			return err
		}
		return clearWriteMarkers(ctx, tx, accountID)
	})
}

// rewriteSeriesTemplates applies the master's subject and details to the
// series template of every cached view that has one, which rewrites the
// series' occurrences and leaves its exceptions untouched.
func rewriteSeriesTemplates(
	ctx context.Context,
	tx *sql.Tx,
	master domaincalendar.SeriesMaster,
) error {
	var patch domaincalendar.SeriesTemplatePatch
	patch.SetSubject(domainshared.Some(master.Subject()))
	patch.SetReminder(master.Reminder())
	patch.SetOnlineMeeting(master.IsOnlineMeeting())
	patch.SetOnlineMeetingProvider(master.OnlineMeetingProvider())
	patch.SetAttendees(master.Attendees())

	targets, err := cachedCalendarTargets(ctx, tx, master.Reference().AccountID())
	if err != nil {
		return err
	}
	for _, scopedTarget := range targets {
		_, found, err := readSeriesTemplate(ctx, tx, scopedTarget, eventTableActive, master.ID())
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if err := applySeriesMasterChange(ctx, tx, scopedTarget, eventTableActive, master.ID(), patch); err != nil {
			return err
		}
	}
	return nil
}

// CommitSeriesMasterDeletion removes the occurrences, exceptions, and template
// of a confirmed deleted series from every cached view and clears write markers.
func (c *Cache) CommitSeriesMasterDeletion(ctx context.Context, master domaincalendar.VersionedSeriesMaster) error {
	sourceView := master.Master().Reference()
	sourceScope, err := c.checkPrimaryView(sourceView)
	if err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := sourceView.AccountID().Value()
		if err := requireCachedSourceView(ctx, tx, accountID, sourceScope); err != nil {
			return err
		}
		targets, err := cachedCalendarTargets(ctx, tx, sourceView.AccountID())
		if err != nil {
			return err
		}
		for _, target := range targets {
			if err := removeSeriesRecords(ctx, tx, target, eventTableActive, master.Master().ID()); err != nil {
				return err
			}
		}
		return clearWriteMarkers(ctx, tx, accountID)
	})
}

// cachedCalendarTargets returns a target for every cached view of the account.
func cachedCalendarTargets(
	ctx context.Context,
	exec sqlExecutor,
	account domainshared.AccountID,
) ([]calendarTarget, error) {
	scopes, err := cachedCalendarScopes(ctx, exec, account.Value())
	if err != nil {
		return nil, err
	}
	targets := make([]calendarTarget, 0, len(scopes))
	for _, scope := range scopes {
		viewRange, err := scope.viewRange()
		if err != nil {
			return nil, err
		}
		targets = append(targets, newCalendarTarget(domaincalendar.NewViewReference(account, viewRange), scope))
	}
	return targets, nil
}

func clearWriteMarkers(ctx context.Context, exec sqlExecutor, accountID string) error {
	if _, err := exec.ExecContext(
		ctx,
		`UPDATE calendar_view_sync_state SET write_sync_required = 0 WHERE account_id = ?1 AND calendar_id = ''`,
		accountID,
	); err != nil {
		return mapStorageError("clear calendar write sync markers", err)
	}
	return nil
}

func validateStagedCreation(creation domaincalendar.EventCreation) error {
	if creation.IsLegacyPending() {
		return appshared.ErrCacheInvalidData
	}
	if !creation.Draft().Time().Overlaps(creation.View().Range()) {
		return appshared.ErrCacheInvalidData
	}
	return nil
}

type rawPendingCreation struct {
	rangeStartSec  int64
	rangeStartNano int64
	rangeEndSec    int64
	rangeEndNano   int64
	localStartJD   int64
	localEndJD     int64
	creationID     string
	subject        string
	localStartSec  int64
	localStartNano int64
	localEndSec    int64
	localEndNano   int64
	timeZone       string
	startSec       int64
	startNano      int64
	endSec         int64
	endNano        int64
	resolution     string
	viewScope      string
	isAllDay       bool
	reminderMode   string
	reminderMins   sql.NullInt64
	onlineMode     string
	onlineProvider sql.NullString
	recurrence     sql.NullString
	attendees      sql.NullString
}

func readPendingEventCreation(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
) (domaincalendar.PendingEventCreation, bool, error) {
	var raw rawPendingCreation
	err := exec.QueryRowContext(
		ctx,
		`SELECT range_start_seconds, range_start_nanoseconds,
		        range_end_seconds, range_end_nanoseconds,
		        local_start_julian_day, local_end_julian_day,
		        creation_id, subject,
		        local_start_seconds, local_start_nanoseconds,
		        local_end_seconds, local_end_nanoseconds,
		        time_zone, start_seconds, start_nanoseconds,
		        end_seconds, end_nanoseconds, resolution, view_scope, is_all_day,
		        reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider,
		        recurrence_json, attendees_json
		 FROM calendar_pending_event_creation
		 WHERE account_id = ?1`,
		accountID,
	).Scan(
		&raw.rangeStartSec,
		&raw.rangeStartNano,
		&raw.rangeEndSec,
		&raw.rangeEndNano,
		&raw.localStartJD,
		&raw.localEndJD,
		&raw.creationID,
		&raw.subject,
		&raw.localStartSec,
		&raw.localStartNano,
		&raw.localEndSec,
		&raw.localEndNano,
		&raw.timeZone,
		&raw.startSec,
		&raw.startNano,
		&raw.endSec,
		&raw.endNano,
		&raw.resolution,
		&raw.viewScope,
		&raw.isAllDay,
		&raw.reminderMode,
		&raw.reminderMins,
		&raw.onlineMode,
		&raw.onlineProvider,
		&raw.recurrence,
		&raw.attendees,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domaincalendar.PendingEventCreation{}, false, nil
	}
	if err != nil {
		return domaincalendar.PendingEventCreation{}, false, mapStorageError("read pending event creation", err)
	}
	pending, err := decodePendingEventCreation(raw, accountID)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, false, err
	}
	return pending, true, nil
}

func decodePendingEventCreation(
	raw rawPendingCreation,
	accountIDStr string,
) (domaincalendar.PendingEventCreation, error) {
	accountID, err := domainshared.NewAccountID(accountIDStr)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
	}
	scope := calendarScope{
		startSeconds:        raw.rangeStartSec,
		startNanoseconds:    raw.rangeStartNano,
		endSeconds:          raw.rangeEndSec,
		endNanoseconds:      raw.rangeEndNano,
		localStartJulianDay: raw.localStartJD,
		localEndJulianDay:   raw.localEndJD,
	}
	viewRange, err := scope.viewRange()
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	view := domaincalendar.NewViewReference(accountID, viewRange)

	localStart, err := decodeLocalDateTime(raw.localStartSec, raw.localStartNano)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	localEnd, err := decodeLocalDateTime(raw.localEndSec, raw.localEndNano)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	tz, err := domaincalendar.NewTimeZoneID(raw.timeZone)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
	}
	start, err := store.TimeFromParts(raw.startSec, raw.startNano)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, mapStorageError("decode pending creation start", err)
	}
	end, err := store.TimeFromParts(raw.endSec, raw.endNano)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, mapStorageError("decode pending creation end", err)
	}
	draft, err := decodePendingDraft(raw, localStart, localEnd, tz, start, end)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	reminder, err := decodeReminderSetting(raw.reminderMode, raw.reminderMins)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	onlineMeeting, err := decodeOnlineMeetingSetting(raw.onlineMode, raw.onlineProvider)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	draft = draft.WithReminder(reminder).WithOnlineMeeting(onlineMeeting)
	if raw.recurrence.Valid {
		draft, err = withStoredRecurrence(draft, raw.recurrence.String)
		if err != nil {
			return domaincalendar.PendingEventCreation{}, err
		}
	}
	attendees, err := decodeDraftAttendees(raw.attendees)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, err
	}
	if len(attendees) > 0 {
		if draft, err = draft.WithAttendees(attendees); err != nil {
			return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
		}
	}
	creationID, err := domaincalendar.ParseEventCreationID(raw.creationID)
	if err != nil {
		return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
	}

	var creation domaincalendar.EventCreation
	switch raw.viewScope {
	case "bounded":
		creation, err = domaincalendar.RestoreEventCreation(creationID, view, draft)
		if err != nil {
			return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
		}
	case "legacy_unbounded":
		creation = domaincalendar.RestoreLegacyPendingEventCreation(creationID, view, draft)
	default:
		return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
	}

	switch raw.resolution {
	case "unresolved":
		return domaincalendar.UnresolvedEventCreation(creation), nil
	case "rejected":
		return domaincalendar.RejectedEventCreation(creation), nil
	default:
		return domaincalendar.PendingEventCreation{}, appshared.ErrCacheInvalidData
	}
}

// decodePendingDraft rebuilds the saved draft. An all-day marker must hold
// midnights, in UTC, of both its dates in every time column.
func decodePendingDraft(
	raw rawPendingCreation,
	localStart, localEnd domaincalendar.LocalDateTime,
	zone domaincalendar.TimeZoneID,
	start, end time.Time,
) (domaincalendar.EventDraft, error) {
	if !raw.isAllDay {
		draft, err := domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
			Subject:    raw.subject,
			LocalStart: localStart,
			LocalEnd:   localEnd,
			TimeZone:   zone,
			Start:      start,
			End:        end,
		})
		if err != nil {
			return domaincalendar.EventDraft{}, appshared.ErrCacheInvalidData
		}
		return draft, nil
	}
	draft, err := domaincalendar.NewAllDayEventDraft(raw.subject, localStart.Date(), localEnd.Date())
	if err != nil {
		return domaincalendar.EventDraft{}, appshared.ErrCacheInvalidData
	}
	startDate, endDate, _ := draft.Time().AllDay()
	consistent := localStart == draft.LocalStart() && localEnd == draft.LocalEnd() &&
		zone == draft.TimeZone() &&
		start.Equal(startDate.MidnightUTC()) && end.Equal(endDate.MidnightUTC())
	if !consistent {
		return domaincalendar.EventDraft{}, appshared.ErrCacheInvalidData
	}
	return draft, nil
}

// withStoredRecurrence restores the repeat rule of a pending recurring draft.
func withStoredRecurrence(draft domaincalendar.EventDraft, encoded string) (domaincalendar.EventDraft, error) {
	recurrence, err := decodeRecurrence(encoded)
	if err != nil {
		return domaincalendar.EventDraft{}, err
	}
	draft, err = draft.WithRecurrence(recurrence)
	if err != nil {
		return domaincalendar.EventDraft{}, appshared.ErrCacheInvalidData
	}
	return draft, nil
}

func decodeLocalDateTime(seconds, nanoseconds int64) (domaincalendar.LocalDateTime, error) {
	t, err := store.TimeFromParts(seconds, nanoseconds)
	if err != nil {
		return domaincalendar.LocalDateTime{}, mapStorageError("decode local datetime", err)
	}
	if t.Nanosecond() != 0 {
		return domaincalendar.LocalDateTime{}, appshared.ErrCacheInvalidData
	}
	return domaincalendar.NewLocalDateTime(domaincalendar.DateOf(t), t.Hour(), t.Minute(), t.Second())
}

func writePendingEventCreation(
	ctx context.Context,
	exec sqlExecutor,
	creation domaincalendar.EventCreation,
	scope calendarScope,
) error {
	draft := creation.Draft()
	start, end, timed := draft.Time().Timed()
	allDay := !timed
	if allDay {
		startDate, endDate, _ := draft.Time().AllDay()
		start, end = startDate.MidnightUTC(), endDate.MidnightUTC()
	}
	localStartSec, localStartNano := store.TimeToParts(draft.LocalStart().AssumeUTC())
	localEndSec, localEndNano := store.TimeToParts(draft.LocalEnd().AssumeUTC())
	startSec, startNano := store.TimeToParts(start)
	endSec, endNano := store.TimeToParts(end)
	reminderMode, reminderMinutes := reminderSettingColumns(draft.Reminder())
	onlineMode, onlineProvider := onlineMeetingSettingColumns(draft.OnlineMeeting())
	recurrence, err := draftRecurrenceColumn(draft)
	if err != nil {
		return err
	}
	attendees, err := draftAttendeesColumn(draft)
	if err != nil {
		return err
	}

	if _, err := exec.ExecContext(
		ctx,
		`INSERT INTO calendar_pending_event_creation (
			account_id,
			range_start_seconds,
			range_start_nanoseconds,
			range_end_seconds,
			range_end_nanoseconds,
			local_start_julian_day,
			local_end_julian_day,
			creation_id,
			subject,
			local_start_seconds,
			local_start_nanoseconds,
			local_end_seconds,
			local_end_nanoseconds,
			time_zone,
			start_seconds,
			start_nanoseconds,
			end_seconds,
			end_nanoseconds,
			view_scope,
			is_all_day,
			reminder_mode,
			reminder_minutes,
			online_meeting_mode,
			online_meeting_provider,
			recurrence_json,
			attendees_json
		) VALUES (
			?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9,
			?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18, 'bounded', ?19,
			?20, ?21, ?22, ?23, ?24, ?25
		)`,
		creation.View().AccountID().Value(),
		scope.startSeconds,
		scope.startNanoseconds,
		scope.endSeconds,
		scope.endNanoseconds,
		scope.localStartJulianDay,
		scope.localEndJulianDay,
		creation.ID().UUID().String(),
		draft.Subject(),
		localStartSec,
		localStartNano,
		localEndSec,
		localEndNano,
		draft.TimeZone().Value(),
		startSec,
		startNano,
		endSec,
		endNano,
		allDay,
		reminderMode,
		reminderMinutes,
		onlineMode,
		onlineProvider,
		recurrence,
		attendees,
	); err != nil {
		return mapStorageError("insert pending event creation", err)
	}
	return nil
}

func requireCachedSourceView(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	scope calendarScope,
) error {
	var exists bool
	if err := exec.QueryRowContext(
		ctx,
		`SELECT EXISTS (SELECT 1 FROM calendar_view_sync_state`+calendarScopeFilterSQL+`)`,
		scope.params(accountID)...,
	).Scan(&exists); err != nil {
		return mapStorageError("check source calendar view", err)
	}
	if !exists {
		return appshared.ErrCacheInvalidData
	}
	return nil
}

func cachedCalendarScopes(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
) ([]calendarScope, error) {
	return calendarScopesWhere(ctx, exec, accountID, "")
}

// calendarScopesWhere lists the account's view scopes that satisfy the extra
// SQL predicate, in chronological order.
func calendarScopesWhere(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	predicate string,
) ([]calendarScope, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT range_start_seconds, range_start_nanoseconds,
		        range_end_seconds, range_end_nanoseconds,
		        local_start_julian_day, local_end_julian_day
		 FROM calendar_view_sync_state
		 WHERE account_id = ?1 AND calendar_id = ''`+predicate+`
		 ORDER BY range_start_seconds, range_start_nanoseconds,
		          range_end_seconds, range_end_nanoseconds,
		          local_start_julian_day, local_end_julian_day`,
		accountID,
	)
	if err != nil {
		return nil, mapStorageError("list cached calendar scopes", err)
	}
	defer func() { _ = rows.Close() }()

	scopes := []calendarScope{}
	for rows.Next() {
		var s calendarScope
		if err := rows.Scan(
			&s.startSeconds,
			&s.startNanoseconds,
			&s.endSeconds,
			&s.endNanoseconds,
			&s.localStartJulianDay,
			&s.localEndJulianDay,
		); err != nil {
			return nil, mapStorageError("scan cached calendar scope", err)
		}
		scopes = append(scopes, s)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached calendar scopes", err)
	}
	return scopes, nil
}

func writeEventToCachedScopes(
	ctx context.Context,
	exec sqlExecutor,
	scopes []calendarScope,
	event domaincalendar.Occurrence,
) error {
	accountID := event.Reference().AccountID()
	for _, scope := range scopes {
		viewRange, err := scope.viewRange()
		if err != nil {
			return err
		}
		if !event.Time().Overlaps(viewRange) {
			continue
		}
		scopedView := domaincalendar.NewViewReference(accountID, viewRange)
		scopedEvent, err := rebaseOccurrenceView(event, scopedView)
		if err != nil {
			return err
		}
		if err := writeCalendarEvent(ctx, exec, scope, scopedEvent); err != nil {
			return err
		}
		if masterID, ok := event.SeriesMasterID().Get(); ok && event.Kind() == domaincalendar.OccurrenceSeriesException {
			target := newCalendarTarget(scopedView, scope)
			if err := writeSeriesException(ctx, exec, target, eventTableActive, event.ID(), masterID); err != nil {
				return err
			}
		}
	}
	return nil
}

func rebaseOccurrenceView(
	event domaincalendar.Occurrence,
	view domaincalendar.ViewReference,
) (domaincalendar.Occurrence, error) {
	var timePatch domaincalendar.OccurrenceTimePatch
	occTime := event.Time()
	if occTime.IsAllDay() {
		startDate, endDate, _ := occTime.AllDay()
		timePatch.SetStart(startDate.MidnightUTC())
		timePatch.SetEnd(endDate.MidnightUTC())
		timePatch.SetIsAllDay(true)
	} else {
		start, end, _ := occTime.Timed()
		timePatch.SetStart(start)
		timePatch.SetEnd(end)
		timePatch.SetIsAllDay(false)
	}
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(event.Subject())
	patch.SetLocation(event.Location())
	patch.SetOriginalStartTimeZone(event.OriginalStartTimeZone())
	patch.SetOriginalEndTimeZone(event.OriginalEndTimeZone())
	patch.SetReminder(event.Reminder())
	patch.SetOnlineMeeting(event.IsOnlineMeeting())
	patch.SetOnlineMeetingProvider(event.OnlineMeetingProvider())
	patch.SetIsOrganizer(event.IsOrganizer())
	patch.SetOrganizer(event.Organizer())
	patch.SetAttendees(event.Attendees())
	patch.SetMyResponse(event.MyResponse())
	patch.SetResponseRequested(event.ResponseRequested())
	patch.SetIsCancelled(event.IsCancelled())
	patch.SetTime(timePatch)
	occ, err := patch.NewOccurrence(view, event.ID())
	if err != nil {
		return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
	}
	occ, err = occ.WithSeriesMembership(event.Kind(), event.SeriesMasterID())
	if err != nil {
		return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
	}
	return occ, nil
}

func markCalendarRebuildRemoved(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	eventID string,
) error {
	args := append(target.params(), eventID)
	if _, err := exec.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO calendar_event_rebuild_removed (
			account_id,
			range_start_seconds,
			range_start_nanoseconds,
			range_end_seconds,
			range_end_nanoseconds,
			local_start_julian_day,
			local_end_julian_day,
			calendar_id,
			event_id
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
		args...,
	); err != nil {
		return mapStorageError("mark calendar rebuild event removed", err)
	}
	return nil
}

func clearCalendarRebuildRemoved(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	eventID string,
) error {
	args := append(target.params(), eventID)
	if _, err := exec.ExecContext(
		ctx,
		`DELETE FROM calendar_event_rebuild_removed`+calendarScopeFilterSQL+` AND event_id = ?9`,
		args...,
	); err != nil {
		return mapStorageError("clear calendar rebuild removed mark", err)
	}
	return nil
}

func calendarRebuildEventWasRemoved(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	eventID string,
) (bool, error) {
	args := append(target.params(), eventID)
	var removed bool
	if err := exec.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM calendar_event_rebuild_removed`+calendarScopeFilterSQL+` AND event_id = ?9
		)`,
		args...,
	).Scan(&removed); err != nil {
		return false, mapStorageError("check calendar rebuild removed mark", err)
	}
	return removed, nil
}

// confirmsCreation reports whether event is the requested creation. The
// server may create the event without an online meeting it declined to add.
func confirmsCreation(creation domaincalendar.EventCreation, event domaincalendar.Occurrence) bool {
	subject, hasSubject := event.Subject().Get()
	meeting := creation.Draft().OnlineMeeting()
	return event.Reference().Equal(creation.View()) &&
		hasSubject && subject == creation.Draft().Subject() &&
		event.Time().Equal(creation.Draft().Time()) &&
		creation.Draft().Reminder().Matches(event.Reminder()) &&
		domaincalendar.AttendeesMatch(creation.Draft().Attendees(), event.Attendees()) &&
		(meeting.Matches(event.IsOnlineMeeting()) || meeting.Kind() == domaincalendar.OnlineMeetingOn) &&
		event.OverlapsView()
}

// confirmsRecurringCreation reports whether master is the requested recurring
// creation. The server may create the series without an online meeting it
// declined to add.
func confirmsRecurringCreation(creation domaincalendar.EventCreation, master domaincalendar.SeriesMaster) bool {
	draft := creation.Draft()
	recurrence, recurring := draft.Recurrence().Get()
	meeting := draft.OnlineMeeting()
	return recurring &&
		master.Reference().Equal(creation.View()) &&
		master.Subject() == draft.Subject() &&
		master.Time().Equal(draft.Time()) &&
		master.Time().Overlaps(creation.View().Range()) &&
		master.Recurrence().MatchesConfirmed(recurrence) &&
		draft.Reminder().Matches(master.Reminder()) &&
		domaincalendar.AttendeesMatch(draft.Attendees(), master.Attendees()) &&
		(meeting.Matches(master.IsOnlineMeeting()) || meeting.Kind() == domaincalendar.OnlineMeetingOn)
}

func creationsEqual(a, b domaincalendar.EventCreation) bool {
	return a.ID() == b.ID() &&
		a.View().Equal(b.View()) &&
		a.Draft().Subject() == b.Draft().Subject() &&
		a.Draft().LocalStart() == b.Draft().LocalStart() &&
		a.Draft().LocalEnd() == b.Draft().LocalEnd() &&
		a.Draft().TimeZone() == b.Draft().TimeZone() &&
		a.Draft().Time().Equal(b.Draft().Time()) &&
		a.Draft().Reminder() == b.Draft().Reminder() &&
		a.Draft().OnlineMeeting() == b.Draft().OnlineMeeting() &&
		a.Draft().Recurrence() == b.Draft().Recurrence() &&
		domaincalendar.AttendeesEqualTarget(a.Draft().Attendees(), b.Draft().Attendees()) &&
		a.IsLegacyPending() == b.IsLegacyPending()
}
