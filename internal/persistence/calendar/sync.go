package calendar

import (
	"context"
	"database/sql"
	"errors"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

const calendarScopeFilterSQL = `
WHERE account_id = ?1
  AND range_start_seconds = ?2
  AND range_start_nanoseconds = ?3
  AND range_end_seconds = ?4
  AND range_end_nanoseconds = ?5
  AND local_start_julian_day = ?6
  AND local_end_julian_day = ?7
  AND calendar_id = ?8`

const selectCalendarSyncStateSQL = `SELECT state.delta_link, state.next_link,
	state.last_sync_seconds, state.last_sync_nanoseconds, state.replacement_active,
	snapshot.completed_seconds, snapshot.completed_nanoseconds
FROM calendar_view_sync_state AS state
LEFT JOIN calendar_view_snapshot_state AS snapshot
	ON snapshot.account_id = state.account_id
   AND snapshot.range_start_seconds = state.range_start_seconds
   AND snapshot.range_start_nanoseconds = state.range_start_nanoseconds
   AND snapshot.range_end_seconds = state.range_end_seconds
   AND snapshot.range_end_nanoseconds = state.range_end_nanoseconds
   AND snapshot.local_start_julian_day = state.local_start_julian_day
   AND snapshot.local_end_julian_day = state.local_end_julian_day
   AND snapshot.calendar_id = state.calendar_id
WHERE state.account_id = ?1
  AND state.range_start_seconds = ?2
  AND state.range_start_nanoseconds = ?3
  AND state.range_end_seconds = ?4
  AND state.range_end_nanoseconds = ?5
  AND state.local_start_julian_day = ?6
  AND state.local_end_julian_day = ?7
  AND state.calendar_id = ?8`

const updateCalendarSyncProgressSQL = `UPDATE calendar_view_sync_state
SET delta_link = COALESCE(?9, delta_link),
	next_link = ?10,
	last_sync_seconds = COALESCE(?11, last_sync_seconds),
	last_sync_nanoseconds = COALESCE(?12, last_sync_nanoseconds),
	write_sync_required = CASE WHEN ?11 IS NOT NULL THEN 0 ELSE write_sync_required END,
	replacement_active = CASE WHEN ?13 = 1 THEN 0 ELSE replacement_active END` + calendarScopeFilterSQL

const clearCalendarDeltaSyncStateSQL = `UPDATE calendar_view_sync_state
SET delta_link = NULL,
	next_link = NULL,
	last_sync_seconds = NULL,
	last_sync_nanoseconds = NULL,
	replacement_active = 0,
	write_sync_required = 0` + calendarScopeFilterSQL

const upsertCalendarSnapshotStateSQL = `INSERT INTO calendar_view_snapshot_state (
	account_id,
	calendar_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	completed_seconds,
	completed_nanoseconds
) VALUES (?1, ?8, ?2, ?3, ?4, ?5, ?6, ?7, ?9, ?10)
ON CONFLICT (
	account_id,
	calendar_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day
) DO UPDATE SET
	completed_seconds = excluded.completed_seconds,
	completed_nanoseconds = excluded.completed_nanoseconds`

// EnsureView returns the view's sync state, creating an empty one when needed.
func (c *Cache) EnsureView(
	ctx context.Context,
	view domaincalendar.ViewReference,
) (appcalendar.SyncState, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return appcalendar.SyncState{}, err
	}

	var state appcalendar.SyncState
	err = c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := view.AccountID().Value()
		if err := insertCalendarViewState(ctx, tx, accountID, scope); err != nil {
			return err
		}
		loaded, err := readCalendarSyncState(ctx, tx, accountID, scope)
		if err != nil {
			return err
		}
		state = loaded
		return nil
	})
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	return state, nil
}

// CommitCalendarDeltaPage applies one page and advances the view checkpoint atomically.
func (c *Cache) CommitCalendarDeltaPage(
	ctx context.Context,
	view domaincalendar.ViewReference,
	page domaincalendar.DeltaPage,
	completedAt time.Time,
) (appcalendar.SyncState, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	completedSec, completedNano := store.TimeToParts(completedAt)

	var updated appcalendar.SyncState
	err = c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := view.AccountID().Value()
		if err := insertCalendarViewState(ctx, tx, accountID, scope); err != nil {
			return err
		}
		state, err := readCalendarSyncState(ctx, tx, accountID, scope)
		if err != nil {
			return err
		}
		replacing := state.ReplacementActive()
		progress := page.Progress()
		finishReplacement := replacing && progress.IsComplete()

		targetTable := eventTableActive
		if replacing {
			targetTable = eventTableRebuild
		}
		target := newCalendarTarget(view, scope)
		for _, change := range page.Changes() {
			if err := applyCalendarDeltaChange(ctx, tx, target, targetTable, change); err != nil {
				return err
			}
		}
		if progress.IsComplete() {
			if err := requireSeriesResolved(ctx, tx, target, targetTable); err != nil {
				return err
			}
		}
		if finishReplacement {
			if err := finalizeCalendarReplacement(ctx, tx, target); err != nil {
				return err
			}
		}
		if err := deleteCalendarRowsForScope(ctx, tx, "calendar_view_snapshot_state", target); err != nil {
			return err
		}
		if err := persistCalendarProgress(ctx, tx, calendarProgressCommit{
			accountID:         accountID,
			scope:             scope,
			progress:          page.Progress(),
			completedSec:      completedSec,
			completedNano:     completedNano,
			finishReplacement: finishReplacement,
		}); err != nil {
			return err
		}
		reloaded, err := readCalendarSyncState(ctx, tx, accountID, scope)
		if err != nil {
			return err
		}
		updated = reloaded
		return nil
	})
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	return updated, nil
}

// ReplaceCalendarSnapshot atomically replaces the view's events with a complete snapshot.
func (c *Cache) ReplaceCalendarSnapshot(
	ctx context.Context,
	view domaincalendar.ViewReference,
	events []domaincalendar.Occurrence,
	completedAt time.Time,
) (appcalendar.SyncState, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	if err := validateCalendarSnapshot(view, events); err != nil {
		return appcalendar.SyncState{}, err
	}
	completedSec, completedNano := store.TimeToParts(completedAt)

	var updated appcalendar.SyncState
	err = c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := view.AccountID().Value()
		if err := insertCalendarViewState(ctx, tx, accountID, scope); err != nil {
			return err
		}
		target := newCalendarTarget(view, scope)
		for _, table := range []string{
			"calendar_event_rebuild_removed",
			"calendar_event_rebuild",
			"calendar_events",
			"calendar_series_exception",
			"calendar_series_instance",
			"calendar_series_template",
		} {
			if err := deleteCalendarRowsForScope(ctx, tx, table, target); err != nil {
				return err
			}
		}
		for _, event := range events {
			if err := writeCalendarEvent(ctx, tx, scope, event); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, clearCalendarDeltaSyncStateSQL, scope.params(accountID)...)
		if err != nil {
			return mapStorageError("clear delta sync state for snapshot", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect cleared delta sync state rows", err)
		}
		if affected != 1 {
			return appshared.ErrCacheInvalidData
		}
		snapshotArgs := append(scope.params(accountID), completedSec, completedNano)
		if _, err := tx.ExecContext(ctx, upsertCalendarSnapshotStateSQL, snapshotArgs...); err != nil {
			return mapStorageError("upsert calendar snapshot state", err)
		}
		reloaded, err := readCalendarSyncState(ctx, tx, accountID, scope)
		if err != nil {
			return err
		}
		updated = reloaded
		return nil
	})
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	return updated, nil
}

// BeginCalendarFullResync starts a replacement scan while keeping the active snapshot visible.
func (c *Cache) BeginCalendarFullResync(
	ctx context.Context,
	view domaincalendar.ViewReference,
	resetLink domainshared.Option[domaincalendar.DeltaLink],
) (appcalendar.SyncState, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return appcalendar.SyncState{}, err
	}

	var rawResetLink sql.NullString
	if link, ok := resetLink.Get(); ok {
		rawResetLink = sql.NullString{String: link.Value(), Valid: true}
	}

	var updated appcalendar.SyncState
	err = c.withTx(ctx, func(tx *sql.Tx) error {
		accountID := view.AccountID().Value()
		if err := insertCalendarViewState(ctx, tx, accountID, scope); err != nil {
			return err
		}
		target := newCalendarTarget(view, scope)
		if err := deleteCalendarRowsForScope(ctx, tx, "calendar_event_rebuild", target); err != nil {
			return err
		}
		if err := deleteCalendarRowsForScope(ctx, tx, "calendar_event_rebuild_removed", target); err != nil {
			return err
		}
		if err := clearSeriesRebuild(ctx, tx, target); err != nil {
			return err
		}
		args := append(scope.params(accountID), rawResetLink)
		res, err := tx.ExecContext(
			ctx,
			`UPDATE calendar_view_sync_state
			 SET next_link = ?9, replacement_active = 1`+calendarScopeFilterSQL,
			args...,
		)
		if err != nil {
			return mapStorageError("begin calendar full resync", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect calendar full resync rows", err)
		}
		if affected != 1 {
			return appshared.ErrCacheInvalidData
		}
		reloaded, err := readCalendarSyncState(ctx, tx, accountID, scope)
		if err != nil {
			return err
		}
		updated = reloaded
		return nil
	})
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	return updated, nil
}

func validateCalendarSnapshot(view domaincalendar.ViewReference, events []domaincalendar.Occurrence) error {
	seen := make(map[string]struct{}, len(events))
	for _, event := range events {
		if event.Reference().AccountID() != view.AccountID() {
			return appshared.ErrCacheAccountMismatch
		}
		if !event.Reference().Equal(view) || !event.OverlapsView() {
			return appshared.ErrCacheInvalidData
		}
		id := event.ID().Value()
		if _, dup := seen[id]; dup {
			return appshared.ErrCacheInvalidData
		}
		seen[id] = struct{}{}
	}
	return nil
}

func insertCalendarViewState(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	scope calendarScope,
) error {
	if _, err := exec.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO calendar_view_sync_state (
			account_id,
			calendar_id,
			range_start_seconds,
			range_start_nanoseconds,
			range_end_seconds,
			range_end_nanoseconds,
			local_start_julian_day,
			local_end_julian_day
		) VALUES (?1, ?8, ?2, ?3, ?4, ?5, ?6, ?7)`,
		scope.params(accountID)...,
	); err != nil {
		return mapStorageError("insert calendar view sync state", err)
	}
	return nil
}

func readCalendarSyncState(
	ctx context.Context,
	exec sqlExecutor,
	accountID string,
	scope calendarScope,
) (appcalendar.SyncState, error) {
	var (
		deltaLink         sql.NullString
		nextLink          sql.NullString
		lastSyncSec       sql.NullInt64
		lastSyncNano      sql.NullInt64
		replacementActive int64
		snapshotSec       sql.NullInt64
		snapshotNano      sql.NullInt64
	)

	err := exec.QueryRowContext(
		ctx,
		selectCalendarSyncStateSQL,
		scope.params(accountID)...,
	).Scan(
		&deltaLink,
		&nextLink,
		&lastSyncSec,
		&lastSyncNano,
		&replacementActive,
		&snapshotSec,
		&snapshotNano,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return appcalendar.SyncState{}, appshared.ErrCacheInvalidData
	}
	if err != nil {
		return appcalendar.SyncState{}, mapStorageError("read calendar sync state", err)
	}

	deltaCompletedAt, err := optionalCompletionTime(lastSyncSec, lastSyncNano)
	if err != nil {
		return appcalendar.SyncState{}, err
	}
	snapshotCompletedAt, err := optionalCompletionTime(snapshotSec, snapshotNano)
	if err != nil {
		return appcalendar.SyncState{}, err
	}

	mode, lastSyncAt, err := decodeCalendarSyncMode(
		deltaLink,
		nextLink,
		deltaCompletedAt,
		snapshotCompletedAt,
		replacementActive,
	)
	if err != nil {
		return appcalendar.SyncState{}, err
	}

	state, err := appcalendar.RestoreSyncState(appcalendar.SyncCheckpoint{
		DeltaLink:          deltaLinkFromNullString(deltaLink),
		NextLink:           deltaLinkFromNullString(nextLink),
		LastSynchronizedAt: lastSyncAt,
		Mode:               mode,
	})
	if err != nil {
		return appcalendar.SyncState{}, appshared.ErrCacheInvalidData
	}
	return state, nil
}

func decodeCalendarSyncMode(
	deltaLink, nextLink sql.NullString,
	deltaCompletedAt, snapshotCompletedAt domainshared.Option[time.Time],
	replacementActive int64,
) (appcalendar.SyncMode, domainshared.Option[time.Time], error) {
	hasDeltaState := deltaLink.Valid || nextLink.Valid || deltaCompletedAt.IsSome() || replacementActive != 0
	switch {
	case replacementActive == 0 && snapshotCompletedAt.IsSome() && !hasDeltaState:
		return appcalendar.SyncSnapshot, snapshotCompletedAt, nil
	case replacementActive == 0 && !snapshotCompletedAt.IsSome():
		return appcalendar.SyncIncremental, deltaCompletedAt, nil
	case replacementActive == 1 && !snapshotCompletedAt.IsSome():
		return appcalendar.SyncReplacement, deltaCompletedAt, nil
	default:
		return 0, domainshared.None[time.Time](), appshared.ErrCacheInvalidData
	}
}

type calendarProgressCommit struct {
	accountID         string
	scope             calendarScope
	progress          domaincalendar.DeltaProgress
	completedSec      int64
	completedNano     int64
	finishReplacement bool
}

func applyCalendarDeltaChange(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	change domaincalendar.DeltaChange,
) error {
	if change.IsRemoved() {
		if err := removeSeriesRecords(ctx, tx, target, table, change.ID()); err != nil {
			return err
		}
		return removeCalendarEvent(ctx, tx, target, table, change.ID().Value())
	}
	if template, ok := change.SeriesMaster(); ok {
		return applySeriesMasterChange(ctx, tx, target, table, change.ID(), template)
	}
	if instance, ok := change.SeriesInstance(); ok {
		return applySeriesInstanceChange(ctx, tx, target, table, change.ID(), instance)
	}

	patch, _ := change.Upsert()
	occurrence, err := occurrenceAfterPatch(ctx, tx, target, table, change.ID(), patch)
	if err != nil {
		return err
	}
	if err := storeCalendarOccurrence(ctx, tx, target, table, occurrence); err != nil {
		return err
	}
	if masterID, ok := change.ExceptionOf(); ok {
		return writeSeriesException(ctx, tx, target, table, change.ID(), masterID)
	}
	return nil
}

// removeCalendarEvent removes an event from table. During a replacement scan
// it also remembers the removal so the active snapshot's copy is not reused.
func removeCalendarEvent(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	eventID string,
) error {
	if err := deleteCalendarEventFrom(ctx, tx, target, eventID, table); err != nil {
		return err
	}
	if table == eventTableRebuild {
		return markCalendarRebuildRemoved(ctx, tx, target, eventID)
	}
	return nil
}

// storeCalendarOccurrence writes a resolved occurrence to table. The active
// table keeps only occurrences that overlap the view.
func storeCalendarOccurrence(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	occurrence domaincalendar.Occurrence,
) error {
	eventID := occurrence.ID().Value()
	if table == eventTableRebuild {
		if err := clearCalendarRebuildRemoved(ctx, tx, target, eventID); err != nil {
			return err
		}
		return writeCalendarRebuildEvent(ctx, tx, target.scope, occurrence)
	}
	if occurrence.OverlapsView() {
		return writeCalendarEvent(ctx, tx, target.scope, occurrence)
	}
	return deleteCalendarEventFrom(ctx, tx, target, eventID, table)
}

func occurrenceAfterPatch(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	id domainshared.EventID,
	patch domaincalendar.OccurrencePatch,
) (domaincalendar.Occurrence, error) {
	eventID := id.Value()

	var removedFromRebuild bool
	if table == eventTableRebuild {
		var err error
		removedFromRebuild, err = calendarRebuildEventWasRemoved(ctx, tx, target, eventID)
		if err != nil {
			return domaincalendar.Occurrence{}, err
		}
	}

	existing, found, err := readCalendarEventFrom(ctx, tx, target, eventID, table)
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	if !found && table == eventTableRebuild && !removedFromRebuild {
		existing, found, err = readCalendarEventFrom(ctx, tx, target, eventID, eventTableActive)
		if err != nil {
			return domaincalendar.Occurrence{}, err
		}
	}

	if found {
		if err := patch.ApplyTo(&existing); err != nil {
			return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
		}
		return existing, nil
	}
	occ, err := patch.NewOccurrence(target.view, id)
	if err != nil {
		return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
	}
	return occ, nil
}

func finalizeCalendarReplacement(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
) error {
	targetArgs := target.params()
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events`+calendarScopeFilterSQL, targetArgs...); err != nil {
		return mapStorageError("delete stale calendar events before promotion", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO calendar_events (
			account_id,
			calendar_id,
			range_start_seconds,
			range_start_nanoseconds,
			range_end_seconds,
			range_end_nanoseconds,
			local_start_julian_day,
			local_end_julian_day,
			event_id,
			subject,
			location,
			is_all_day,
			start_seconds,
			start_nanoseconds,
			end_seconds,
			end_nanoseconds,
			start_julian_day,
			end_julian_day,
			original_start_time_zone,
			original_end_time_zone,
			reminder_minutes,
			is_online_meeting,
			online_meeting_provider,
			`+meetingColumnNames+`
		)
		SELECT
			account_id,
			calendar_id,
			range_start_seconds,
			range_start_nanoseconds,
			range_end_seconds,
			range_end_nanoseconds,
			local_start_julian_day,
			local_end_julian_day,
			event_id,
			subject,
			location,
			is_all_day,
			start_seconds,
			start_nanoseconds,
			end_seconds,
			end_nanoseconds,
			start_julian_day,
			end_julian_day,
			original_start_time_zone,
			original_end_time_zone,
			reminder_minutes,
			is_online_meeting,
			online_meeting_provider,
			`+meetingColumnNames+`
		FROM calendar_event_rebuild`+calendarScopeFilterSQL+` AND is_in_view = 1`,
		targetArgs...,
	); err != nil {
		return mapStorageError("promote replacement calendar snapshot", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_event_rebuild`+calendarScopeFilterSQL, targetArgs...); err != nil {
		return mapStorageError("clear calendar rebuild table", err)
	}
	if err := promoteSeriesReplacement(ctx, tx, target); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_event_rebuild_removed`+calendarScopeFilterSQL, targetArgs...); err != nil {
		return mapStorageError("clear calendar rebuild removed table", err)
	}
	return nil
}

func persistCalendarProgress(ctx context.Context, tx *sql.Tx, commit calendarProgressCommit) error {
	var deltaLink, nextLink sql.NullString
	var syncSec, syncNano sql.NullInt64
	if commit.progress.IsComplete() {
		deltaLink = sql.NullString{String: commit.progress.Link().Value(), Valid: true}
		syncSec = sql.NullInt64{Int64: commit.completedSec, Valid: true}
		syncNano = sql.NullInt64{Int64: commit.completedNano, Valid: true}
	} else {
		nextLink = sql.NullString{String: commit.progress.Link().Value(), Valid: true}
	}
	var finishInt int64
	if commit.finishReplacement {
		finishInt = 1
	}

	args := append(
		commit.scope.params(commit.accountID),
		deltaLink,
		nextLink,
		syncSec,
		syncNano,
		finishInt,
	)
	if _, err := tx.ExecContext(ctx, updateCalendarSyncProgressSQL, args...); err != nil {
		return mapStorageError("update calendar sync progress", err)
	}
	return nil
}

func deleteCalendarRowsForScope(
	ctx context.Context,
	exec sqlExecutor,
	table string,
	target calendarTarget,
) error {
	if _, err := exec.ExecContext(
		ctx,
		`DELETE FROM `+table+calendarScopeFilterSQL,
		target.params()...,
	); err != nil {
		return mapStorageError("delete calendar scope rows", err)
	}
	return nil
}

func optionalCompletionTime(sec, nano sql.NullInt64) (domainshared.Option[time.Time], error) {
	if !sec.Valid && !nano.Valid {
		return domainshared.None[time.Time](), nil
	}
	if !sec.Valid || !nano.Valid {
		return domainshared.None[time.Time](), appshared.ErrCacheInvalidData
	}
	t, err := store.TimeFromParts(sec.Int64, nano.Int64)
	if err != nil {
		return domainshared.None[time.Time](), mapStorageError("decode calendar sync timestamp", err)
	}
	return domainshared.Some(t), nil
}

func deltaLinkFromNullString(ns sql.NullString) domainshared.Option[domaincalendar.DeltaLink] {
	if !ns.Valid {
		return domainshared.None[domaincalendar.DeltaLink]()
	}
	return domainshared.Some(domaincalendar.NewDeltaLink(ns.String))
}
