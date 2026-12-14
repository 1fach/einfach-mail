package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

type calendarTarget struct {
	view  domaincalendar.ViewReference
	scope calendarScope
}

func newCalendarTarget(view domaincalendar.ViewReference, scope calendarScope) calendarTarget {
	return calendarTarget{view: view, scope: scope}
}

func (t calendarTarget) accountID() string {
	return t.view.AccountID().Value()
}

func (t calendarTarget) params() []any {
	return t.scope.params(t.accountID())
}

type eventTable int

const (
	eventTableActive eventTable = iota
	eventTableRebuild
)

func (t eventTable) name() string {
	if t == eventTableRebuild {
		return "calendar_event_rebuild"
	}
	return "calendar_events"
}

const upsertCalendarEventSQL = `INSERT INTO calendar_events (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	calendar_id,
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
	is_organizer,
	organizer_json,
	attendees_json,
	my_response,
	response_requested,
	is_cancelled
) VALUES (
	?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12,
	?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?21, ?22, ?23,
	?24, ?25, ?26, ?27, ?28, ?29
)
ON CONFLICT (
	account_id,
	calendar_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	event_id
) DO UPDATE SET
	subject = excluded.subject,
	location = excluded.location,
	is_all_day = excluded.is_all_day,
	start_seconds = excluded.start_seconds,
	start_nanoseconds = excluded.start_nanoseconds,
	end_seconds = excluded.end_seconds,
	end_nanoseconds = excluded.end_nanoseconds,
	start_julian_day = excluded.start_julian_day,
	end_julian_day = excluded.end_julian_day,
	original_start_time_zone = excluded.original_start_time_zone,
	original_end_time_zone = excluded.original_end_time_zone,
	reminder_minutes = excluded.reminder_minutes,
	is_online_meeting = excluded.is_online_meeting,
	online_meeting_provider = excluded.online_meeting_provider,
	is_organizer = excluded.is_organizer,
	organizer_json = excluded.organizer_json,
	attendees_json = excluded.attendees_json,
	my_response = excluded.my_response,
	response_requested = excluded.response_requested,
	is_cancelled = excluded.is_cancelled`

const upsertCalendarRebuildEventSQL = `INSERT INTO calendar_event_rebuild (
	account_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	calendar_id,
	event_id,
	is_in_view,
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
	is_organizer,
	organizer_json,
	attendees_json,
	my_response,
	response_requested,
	is_cancelled
) VALUES (
	?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12,
	?13, ?14, ?15, ?16, ?17, ?18, ?19, ?20, ?21, ?22, ?23,
	?24, ?25, ?26, ?27, ?28, ?29, ?30
)
ON CONFLICT (
	account_id,
	calendar_id,
	range_start_seconds,
	range_start_nanoseconds,
	range_end_seconds,
	range_end_nanoseconds,
	local_start_julian_day,
	local_end_julian_day,
	event_id
) DO UPDATE SET
	is_in_view = excluded.is_in_view,
	subject = excluded.subject,
	location = excluded.location,
	is_all_day = excluded.is_all_day,
	start_seconds = excluded.start_seconds,
	start_nanoseconds = excluded.start_nanoseconds,
	end_seconds = excluded.end_seconds,
	end_nanoseconds = excluded.end_nanoseconds,
	start_julian_day = excluded.start_julian_day,
	end_julian_day = excluded.end_julian_day,
	original_start_time_zone = excluded.original_start_time_zone,
	original_end_time_zone = excluded.original_end_time_zone,
	reminder_minutes = excluded.reminder_minutes,
	is_online_meeting = excluded.is_online_meeting,
	online_meeting_provider = excluded.online_meeting_provider,
	is_organizer = excluded.is_organizer,
	organizer_json = excluded.organizer_json,
	attendees_json = excluded.attendees_json,
	my_response = excluded.my_response,
	response_requested = excluded.response_requested,
	is_cancelled = excluded.is_cancelled`

// ListEvents returns cached events that overlap view.
func (c *Cache) ListEvents(
	ctx context.Context,
	view domaincalendar.ViewReference,
) ([]domaincalendar.Occurrence, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}

	rows, err := db.QueryContext(
		ctx,
		`SELECT event_id, subject, location, is_all_day,
		        start_seconds, start_nanoseconds, end_seconds, end_nanoseconds,
		        start_julian_day, end_julian_day,
		        original_start_time_zone, original_end_time_zone,
		        reminder_minutes, is_online_meeting, online_meeting_provider,
		        `+meetingColumnNames+
			seriesMembershipColumnsSQL(eventTableActive)+`
		 FROM calendar_events`+calendarScopeFilterSQL+`
		 ORDER BY is_all_day DESC, start_julian_day, start_seconds, event_id`,
		scope.params(view.AccountID().Value())...,
	)
	if err != nil {
		return nil, mapStorageError("list cached calendar events", err)
	}
	defer func() { _ = rows.Close() }()

	events := []domaincalendar.Occurrence{}
	for rows.Next() {
		raw, err := scanRawCalendarEvent(rows)
		if err != nil {
			return nil, mapStorageError("scan cached calendar event", err)
		}
		occ, err := decodeCalendarEvent(raw, view)
		if err != nil {
			return nil, err
		}
		if occ.OverlapsView() {
			events = append(events, occ)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached calendar events", err)
	}
	return events, nil
}

type eventTimeColumns struct {
	isAllDay       int64
	startSeconds   sql.NullInt64
	startNanos     sql.NullInt64
	endSeconds     sql.NullInt64
	endNanos       sql.NullInt64
	startJulianDay sql.NullInt64
	endJulianDay   sql.NullInt64
}

func eventTimeColumnsFromOccurrence(occTime domaincalendar.OccurrenceTime) eventTimeColumns {
	if occTime.IsAllDay() {
		startDate, endDate, _ := occTime.AllDay()
		return eventTimeColumns{
			isAllDay:       1,
			startJulianDay: sql.NullInt64{Int64: dateToJulianDay(startDate), Valid: true},
			endJulianDay:   sql.NullInt64{Int64: dateToJulianDay(endDate), Valid: true},
		}
	}
	start, end, _ := occTime.Timed()
	startSec, startNano := store.TimeToParts(start)
	endSec, endNano := store.TimeToParts(end)
	return eventTimeColumns{
		isAllDay:     0,
		startSeconds: sql.NullInt64{Int64: startSec, Valid: true},
		startNanos:   sql.NullInt64{Int64: startNano, Valid: true},
		endSeconds:   sql.NullInt64{Int64: endSec, Valid: true},
		endNanos:     sql.NullInt64{Int64: endNano, Valid: true},
	}
}

func writeCalendarEvent(
	ctx context.Context,
	exec sqlExecutor,
	scope calendarScope,
	event domaincalendar.Occurrence,
) error {
	tc := eventTimeColumnsFromOccurrence(event.Time())
	dc := detailColumnsOf(event.Reminder(), event.IsOnlineMeeting(), event.OnlineMeetingProvider())
	mc, err := meetingColumnsOf(event)
	if err != nil {
		return err
	}
	args := []any{
		event.Reference().AccountID().Value(),
		scope.startSeconds,
		scope.startNanoseconds,
		scope.endSeconds,
		scope.endNanoseconds,
		scope.localStartJulianDay,
		scope.localEndJulianDay,
		scope.calendarID,
		event.ID().Value(),
		nullStringFromOption(event.Subject()),
		nullStringFromOption(event.Location()),
		tc.isAllDay,
		tc.startSeconds,
		tc.startNanos,
		tc.endSeconds,
		tc.endNanos,
		tc.startJulianDay,
		tc.endJulianDay,
		nullStringFromOption(event.OriginalStartTimeZone()),
		nullStringFromOption(event.OriginalEndTimeZone()),
		dc.reminderMinutes,
		dc.isOnlineMeeting,
		dc.provider,
	}
	_, err = exec.ExecContext(ctx, upsertCalendarEventSQL, append(args, mc.args()...)...)
	if err != nil {
		return mapStorageError("upsert calendar event", err)
	}
	return nil
}

func writeCalendarRebuildEvent(
	ctx context.Context,
	exec sqlExecutor,
	scope calendarScope,
	event domaincalendar.Occurrence,
) error {
	tc := eventTimeColumnsFromOccurrence(event.Time())
	dc := detailColumnsOf(event.Reminder(), event.IsOnlineMeeting(), event.OnlineMeetingProvider())
	mc, err := meetingColumnsOf(event)
	if err != nil {
		return err
	}
	var inView int64
	if event.OverlapsView() {
		inView = 1
	}
	args := []any{
		event.Reference().AccountID().Value(),
		scope.startSeconds,
		scope.startNanoseconds,
		scope.endSeconds,
		scope.endNanoseconds,
		scope.localStartJulianDay,
		scope.localEndJulianDay,
		scope.calendarID,
		event.ID().Value(),
		inView,
		nullStringFromOption(event.Subject()),
		nullStringFromOption(event.Location()),
		tc.isAllDay,
		tc.startSeconds,
		tc.startNanos,
		tc.endSeconds,
		tc.endNanos,
		tc.startJulianDay,
		tc.endJulianDay,
		nullStringFromOption(event.OriginalStartTimeZone()),
		nullStringFromOption(event.OriginalEndTimeZone()),
		dc.reminderMinutes,
		dc.isOnlineMeeting,
		dc.provider,
	}
	_, err = exec.ExecContext(ctx, upsertCalendarRebuildEventSQL, append(args, mc.args()...)...)
	if err != nil {
		return mapStorageError("upsert calendar rebuild event", err)
	}
	return nil
}

func readCalendarEventFrom(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	eventID string,
	table eventTable,
) (domaincalendar.Occurrence, bool, error) {
	query := `SELECT event_id, subject, location, is_all_day,
		start_seconds, start_nanoseconds, end_seconds, end_nanoseconds,
		start_julian_day, end_julian_day,
		original_start_time_zone, original_end_time_zone,
		reminder_minutes, is_online_meeting, online_meeting_provider,
		` + meetingColumnNames +
		seriesMembershipColumnsSQL(table) + `
	 FROM ` + table.name() + calendarScopeFilterSQL + ` AND event_id = ?9`

	args := append(target.params(), eventID)
	raw, err := scanRawCalendarEvent(exec.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return domaincalendar.Occurrence{}, false, nil
	}
	if err != nil {
		return domaincalendar.Occurrence{}, false, mapStorageError("read cached calendar event", err)
	}
	occ, err := decodeCalendarEvent(raw, target.view)
	if err != nil {
		return domaincalendar.Occurrence{}, false, err
	}
	return occ, true, nil
}

func deleteCalendarEventFrom(
	ctx context.Context,
	exec sqlExecutor,
	target calendarTarget,
	eventID string,
	table eventTable,
) error {
	query := `DELETE FROM ` + table.name() + calendarScopeFilterSQL + ` AND event_id = ?9`
	args := append(target.params(), eventID)
	if _, err := exec.ExecContext(ctx, query, args...); err != nil {
		return mapStorageError("delete calendar event", err)
	}
	return nil
}

// seriesMembershipColumnsSQL selects the series master of the event in table,
// as an instance and as an exception. Both come from correlated subqueries on
// the outer event row, whose generation is the one table holds.
func seriesMembershipColumnsSQL(table eventTable) string {
	owner := func(seriesTable string) string {
		return fmt.Sprintf(`(SELECT series.master_id FROM %[1]s AS series
		   WHERE series.account_id = %[2]s.account_id
		     AND series.range_start_seconds = %[2]s.range_start_seconds
		     AND series.range_start_nanoseconds = %[2]s.range_start_nanoseconds
		     AND series.range_end_seconds = %[2]s.range_end_seconds
		     AND series.range_end_nanoseconds = %[2]s.range_end_nanoseconds
		     AND series.local_start_julian_day = %[2]s.local_start_julian_day
		     AND series.local_end_julian_day = %[2]s.local_end_julian_day
		     AND series.calendar_id = %[2]s.calendar_id
		     AND series.event_id = %[2]s.event_id
		     AND series.is_rebuild = %[3]d)`, seriesTable, table.name(), table.isRebuild())
	}
	return `,
		` + owner("calendar_series_instance") + `,
		` + owner("calendar_series_exception")
}

type rawCalendarEvent struct {
	id                    string
	subject               sql.NullString
	location              sql.NullString
	isAllDay              int64
	startSeconds          sql.NullInt64
	startNanoseconds      sql.NullInt64
	endSeconds            sql.NullInt64
	endNanoseconds        sql.NullInt64
	startJulianDay        sql.NullInt64
	endJulianDay          sql.NullInt64
	originalStartTimeZone sql.NullString
	originalEndTimeZone   sql.NullString
	details               detailColumns
	meeting               meetingColumns
	instanceMasterID      sql.NullString
	exceptionMasterID     sql.NullString
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRawCalendarEvent(scanner rowScanner) (rawCalendarEvent, error) {
	var raw rawCalendarEvent
	dest := []any{
		&raw.id,
		&raw.subject,
		&raw.location,
		&raw.isAllDay,
		&raw.startSeconds,
		&raw.startNanoseconds,
		&raw.endSeconds,
		&raw.endNanoseconds,
		&raw.startJulianDay,
		&raw.endJulianDay,
		&raw.originalStartTimeZone,
		&raw.originalEndTimeZone,
		&raw.details.reminderMinutes,
		&raw.details.isOnlineMeeting,
		&raw.details.provider,
	}
	dest = append(dest, raw.meeting.scanTargets()...)
	dest = append(dest, &raw.instanceMasterID, &raw.exceptionMasterID)
	if err := scanner.Scan(dest...); err != nil {
		return rawCalendarEvent{}, err
	}
	return raw, nil
}

func decodeCalendarEvent(raw rawCalendarEvent, view domaincalendar.ViewReference) (domaincalendar.Occurrence, error) {
	eventID, err := domainshared.NewEventID(raw.id)
	if err != nil {
		return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
	}
	start, end, isAllDay, err := decodeEventRange(raw)
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}

	details, err := raw.details.decode()
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}

	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(isAllDay)

	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(optionFromNullString(raw.subject))
	patch.SetLocation(optionFromNullString(raw.location))
	patch.SetOriginalStartTimeZone(optionFromNullString(raw.originalStartTimeZone))
	patch.SetOriginalEndTimeZone(optionFromNullString(raw.originalEndTimeZone))
	patch.SetTime(timePatch)
	patch.SetReminder(details.reminder)
	patch.SetOnlineMeeting(details.onlineMeeting)
	patch.SetOnlineMeetingProvider(details.provider)
	if err := raw.meeting.applyTo(&patch); err != nil {
		return domaincalendar.Occurrence{}, err
	}
	if err := setCachedSeriesMembership(&patch, raw); err != nil {
		return domaincalendar.Occurrence{}, err
	}

	occ, err := patch.NewOccurrence(view, eventID)
	if err != nil {
		return domaincalendar.Occurrence{}, appshared.ErrCacheInvalidData
	}
	return occ, nil
}

// setCachedSeriesMembership marks the patch with the series the cache links the
// event to. An exception wins over a stale instance row of the same event,
// because an exception is only ever recorded after the occurrence it replaced.
func setCachedSeriesMembership(patch *domaincalendar.OccurrencePatch, raw rawCalendarEvent) error {
	switch {
	case raw.exceptionMasterID.Valid:
		masterID, err := domainshared.NewEventID(raw.exceptionMasterID.String)
		if err != nil {
			return appshared.ErrCacheInvalidData
		}
		patch.SetSeriesException(masterID)
	case raw.instanceMasterID.Valid:
		masterID, err := domainshared.NewEventID(raw.instanceMasterID.String)
		if err != nil {
			return appshared.ErrCacheInvalidData
		}
		patch.SetSeriesInstance(masterID)
	}
	return nil
}

func decodeEventRange(raw rawCalendarEvent) (time.Time, time.Time, bool, error) {
	if raw.isAllDay != 0 && raw.isAllDay != 1 {
		return time.Time{}, time.Time{}, false, appshared.ErrCacheInvalidData
	}
	isAllDay := raw.isAllDay == 1
	if isAllDay {
		if raw.startSeconds.Valid || raw.startNanoseconds.Valid ||
			raw.endSeconds.Valid || raw.endNanoseconds.Valid ||
			!raw.startJulianDay.Valid || !raw.endJulianDay.Valid {
			return time.Time{}, time.Time{}, false, appshared.ErrCacheInvalidData
		}
		startDate, err := julianDayToDate(raw.startJulianDay.Int64)
		if err != nil {
			return time.Time{}, time.Time{}, false, err
		}
		endDate, err := julianDayToDate(raw.endJulianDay.Int64)
		if err != nil {
			return time.Time{}, time.Time{}, false, err
		}
		return startDate.MidnightUTC(), endDate.MidnightUTC(), true, nil
	}

	if raw.startJulianDay.Valid || raw.endJulianDay.Valid ||
		!raw.startSeconds.Valid || !raw.startNanoseconds.Valid ||
		!raw.endSeconds.Valid || !raw.endNanoseconds.Valid {
		return time.Time{}, time.Time{}, false, appshared.ErrCacheInvalidData
	}
	start, err := store.TimeFromParts(raw.startSeconds.Int64, raw.startNanoseconds.Int64)
	if err != nil {
		return time.Time{}, time.Time{}, false, mapStorageError("decode event start", err)
	}
	end, err := store.TimeFromParts(raw.endSeconds.Int64, raw.endNanoseconds.Int64)
	if err != nil {
		return time.Time{}, time.Time{}, false, mapStorageError("decode event end", err)
	}
	return start, end, false, nil
}

func optionFromNullString(ns sql.NullString) domainshared.Option[string] {
	if !ns.Valid {
		return domainshared.None[string]()
	}
	return domainshared.Some(ns.String)
}

func nullStringFromOption(opt domainshared.Option[string]) sql.NullString {
	if val, ok := opt.Get(); ok {
		return sql.NullString{String: val, Valid: true}
	}
	return sql.NullString{}
}
