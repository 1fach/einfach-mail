package calendar

import (
	"context"
	"database/sql"
	"errors"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

// Recurring series. Graph sends a series master with every field and one
// sparse record per occurrence in the view, in any page order and, in later
// delta rounds, often only one of the two. The cache therefore keeps both
// halves per view: calendar_series_template holds the master's fields and
// calendar_series_instance holds each occurrence's series and instants. An
// occurrence is written to the event tables only while its template is known,
// and every master change rewrites the occurrences of its series, so
// calendar_events never holds an occurrence with invented fields.
//
// Both tables carry is_rebuild. A replacement scan fills the is_rebuild = 1
// rows alone and promotes them with the event rows, so a scan never resolves
// against a template from the snapshot it replaces.

const seriesGenerationFilterSQL = calendarScopeFilterSQL + ` AND is_rebuild = ?8`

const upsertSeriesTemplateSQL = `INSERT INTO calendar_series_template (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	master_id,
	is_rebuild,
	subject,
	location,
	is_all_day,
	original_start_time_zone,
	original_end_time_zone
) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14)
ON CONFLICT (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	master_id,
	is_rebuild
) DO UPDATE SET
	subject = excluded.subject,
	location = excluded.location,
	is_all_day = excluded.is_all_day,
	original_start_time_zone = excluded.original_start_time_zone,
	original_end_time_zone = excluded.original_end_time_zone`

const upsertSeriesInstanceSQL = `INSERT INTO calendar_series_instance (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	event_id,
	is_rebuild,
	master_id,
	start_seconds,
	start_nanoseconds,
	end_seconds,
	end_nanoseconds
) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14)
ON CONFLICT (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	event_id,
	is_rebuild
) DO UPDATE SET
	master_id = excluded.master_id,
	start_seconds = excluded.start_seconds,
	start_nanoseconds = excluded.start_nanoseconds,
	end_seconds = excluded.end_seconds,
	end_nanoseconds = excluded.end_nanoseconds`

var seriesTables = []string{"calendar_series_template", "calendar_series_instance"}

// isRebuild is the is_rebuild value of the series rows that belong to t.
func (t eventTable) isRebuild() int64 {
	if t == eventTableRebuild {
		return 1
	}
	return 0
}

type seriesInstanceRow struct {
	eventID  domainshared.EventID
	instance domaincalendar.SeriesInstance
}

// applySeriesMasterChange stores the series template and rewrites every
// occurrence of the series that is already known.
func applySeriesMasterChange(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	masterID domainshared.EventID,
	patch domaincalendar.SeriesTemplatePatch,
) error {
	template, found, err := readSeriesTemplate(ctx, tx, target, table, masterID)
	if err != nil {
		return err
	}
	if found {
		patch.ApplyTo(&template)
	} else if template, err = patch.NewTemplate(); err != nil {
		return appshared.ErrCacheInvalidData
	}
	if err := writeSeriesTemplate(ctx, tx, target, table, masterID, template); err != nil {
		return err
	}

	instances, err := listSeriesInstances(ctx, tx, target, table, masterID)
	if err != nil {
		return err
	}
	for _, row := range instances {
		if err := storeSeriesOccurrence(ctx, tx, target, table, template, row); err != nil {
			return err
		}
	}
	return nil
}

// applySeriesInstanceChange records the occurrence and shows it when its
// series template is known. Otherwise it stays hidden until the master arrives.
func applySeriesInstanceChange(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	id domainshared.EventID,
	instance domaincalendar.SeriesInstance,
) error {
	if err := writeSeriesInstance(ctx, tx, target, table, id, instance); err != nil {
		return err
	}
	template, found, err := readSeriesTemplate(ctx, tx, target, table, instance.MasterID())
	if err != nil || !found {
		return err
	}
	return storeSeriesOccurrence(ctx, tx, target, table, template, seriesInstanceRow{eventID: id, instance: instance})
}

// removeSeriesRecords drops what id owns as a series master or as a series
// occurrence, and removes the events of the series it was the master of.
func removeSeriesRecords(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	id domainshared.EventID,
) error {
	instances, err := listSeriesInstances(ctx, tx, target, table, id)
	if err != nil {
		return err
	}
	for _, row := range instances {
		if err := removeCalendarEvent(ctx, tx, target, table, row.eventID.Value()); err != nil {
			return err
		}
	}
	args := append(target.params(), table.isRebuild(), id.Value())
	for _, statement := range []string{
		`DELETE FROM calendar_series_instance` + seriesGenerationFilterSQL + ` AND master_id = ?9`,
		`DELETE FROM calendar_series_template` + seriesGenerationFilterSQL + ` AND master_id = ?9`,
		`DELETE FROM calendar_series_instance` + seriesGenerationFilterSQL + ` AND event_id = ?9`,
	} {
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			return mapStorageError("remove calendar series records", err)
		}
	}
	return nil
}

// requireSeriesResolved fails when an occurrence of the generation has no series template.
func requireSeriesResolved(ctx context.Context, tx *sql.Tx, target calendarTarget, table eventTable) error {
	var orphaned bool
	if err := tx.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM calendar_series_instance`+seriesGenerationFilterSQL+`
			  AND master_id NOT IN (
				SELECT master_id FROM calendar_series_template`+seriesGenerationFilterSQL+`
			  )
		)`,
		append(target.params(), table.isRebuild())...,
	).Scan(&orphaned); err != nil {
		return mapStorageError("check calendar series occurrences", err)
	}
	if orphaned {
		return appcalendar.ErrSeriesMasterMissing
	}
	return nil
}

// promoteSeriesReplacement replaces the active series rows with the scan's rows.
func promoteSeriesReplacement(ctx context.Context, tx *sql.Tx, target calendarTarget) error {
	for _, table := range seriesTables {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM `+table+seriesGenerationFilterSQL,
			append(target.params(), 0)...,
		); err != nil {
			return mapStorageError("delete stale calendar series rows before promotion", err)
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE `+table+` SET is_rebuild = 0`+seriesGenerationFilterSQL,
			append(target.params(), 1)...,
		); err != nil {
			return mapStorageError("promote replacement calendar series rows", err)
		}
	}
	return nil
}

// clearSeriesRebuild discards a replacement scan's series rows.
func clearSeriesRebuild(ctx context.Context, exec sqlExecutor, target calendarTarget) error {
	for _, table := range seriesTables {
		if _, err := exec.ExecContext(
			ctx,
			`DELETE FROM `+table+seriesGenerationFilterSQL,
			append(target.params(), 1)...,
		); err != nil {
			return mapStorageError("clear calendar series rebuild rows", err)
		}
	}
	return nil
}

func storeSeriesOccurrence(
	ctx context.Context,
	tx *sql.Tx,
	target calendarTarget,
	table eventTable,
	template domaincalendar.SeriesTemplate,
	row seriesInstanceRow,
) error {
	occurrence, err := template.Instance(target.view, row.eventID, row.instance)
	if err != nil {
		return appshared.ErrCacheInvalidData
	}
	return storeCalendarOccurrence(ctx, tx, target, table, occurrence)
}

func readSeriesTemplate(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	table eventTable,
	masterID domainshared.EventID,
) (domaincalendar.SeriesTemplate, bool, error) {
	var (
		subject, location, startZone, endZone sql.NullString
		isAllDay                              int64
	)
	err := exec.QueryRowContext(
		ctx,
		`SELECT subject, location, is_all_day, original_start_time_zone, original_end_time_zone
		 FROM calendar_series_template`+seriesGenerationFilterSQL+` AND master_id = ?9`,
		append(target.params(), table.isRebuild(), masterID.Value())...,
	).Scan(&subject, &location, &isAllDay, &startZone, &endZone)
	if errors.Is(err, sql.ErrNoRows) {
		return domaincalendar.SeriesTemplate{}, false, nil
	}
	if err != nil {
		return domaincalendar.SeriesTemplate{}, false, mapStorageError("read calendar series template", err)
	}

	var patch domaincalendar.SeriesTemplatePatch
	patch.SetSubject(optionFromNullString(subject))
	patch.SetLocation(optionFromNullString(location))
	patch.SetIsAllDay(isAllDay == 1)
	patch.SetOriginalStartTimeZone(optionFromNullString(startZone))
	patch.SetOriginalEndTimeZone(optionFromNullString(endZone))
	template, err := patch.NewTemplate()
	if err != nil {
		return domaincalendar.SeriesTemplate{}, false, appshared.ErrCacheInvalidData
	}
	return template, true, nil
}

func writeSeriesTemplate(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	table eventTable,
	masterID domainshared.EventID,
	template domaincalendar.SeriesTemplate,
) error {
	var isAllDay int64
	if template.IsAllDay() {
		isAllDay = 1
	}
	args := append(
		target.params(),
		masterID.Value(),
		table.isRebuild(),
		nullStringFromOption(template.Subject()),
		nullStringFromOption(template.Location()),
		isAllDay,
		nullStringFromOption(template.OriginalStartTimeZone()),
		nullStringFromOption(template.OriginalEndTimeZone()),
	)
	if _, err := exec.ExecContext(ctx, upsertSeriesTemplateSQL, args...); err != nil {
		return mapStorageError("upsert calendar series template", err)
	}
	return nil
}

func writeSeriesInstance(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	table eventTable,
	id domainshared.EventID,
	instance domaincalendar.SeriesInstance,
) error {
	startSeconds, startNanos := store.TimeToParts(instance.Start())
	endSeconds, endNanos := store.TimeToParts(instance.End())
	args := append(
		target.params(),
		id.Value(),
		table.isRebuild(),
		instance.MasterID().Value(),
		startSeconds,
		startNanos,
		endSeconds,
		endNanos,
	)
	if _, err := exec.ExecContext(ctx, upsertSeriesInstanceSQL, args...); err != nil {
		return mapStorageError("upsert calendar series instance", err)
	}
	return nil
}

func listSeriesInstances(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	table eventTable,
	masterID domainshared.EventID,
) ([]seriesInstanceRow, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT event_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds
		 FROM calendar_series_instance`+seriesGenerationFilterSQL+` AND master_id = ?9
		 ORDER BY event_id`,
		append(target.params(), table.isRebuild(), masterID.Value())...,
	)
	if err != nil {
		return nil, mapStorageError("list calendar series instances", err)
	}
	defer func() { _ = rows.Close() }()

	var instances []seriesInstanceRow
	for rows.Next() {
		var (
			eventID             string
			startSec, startNano int64
			endSec, endNano     int64
		)
		if err := rows.Scan(&eventID, &startSec, &startNano, &endSec, &endNano); err != nil {
			return nil, mapStorageError("scan calendar series instance", err)
		}
		row, err := decodeSeriesInstance(eventID, masterID, startSec, startNano, endSec, endNano)
		if err != nil {
			return nil, err
		}
		instances = append(instances, row)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate calendar series instances", err)
	}
	return instances, nil
}

func decodeSeriesInstance(
	eventID string,
	masterID domainshared.EventID,
	startSec, startNano, endSec, endNano int64,
) (seriesInstanceRow, error) {
	id, err := domainshared.NewEventID(eventID)
	if err != nil {
		return seriesInstanceRow{}, appshared.ErrCacheInvalidData
	}
	start, err := store.TimeFromParts(startSec, startNano)
	if err != nil {
		return seriesInstanceRow{}, mapStorageError("decode calendar series instance start", err)
	}
	end, err := store.TimeFromParts(endSec, endNano)
	if err != nil {
		return seriesInstanceRow{}, mapStorageError("decode calendar series instance end", err)
	}
	instance, err := domaincalendar.NewSeriesInstance(masterID, start, end)
	if err != nil {
		return seriesInstanceRow{}, appshared.ErrCacheInvalidData
	}
	return seriesInstanceRow{eventID: id, instance: instance}, nil
}
