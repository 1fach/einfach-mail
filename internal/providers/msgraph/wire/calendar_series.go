package wire

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// CreateRecurringCalendarEvent creates a recurring series on the primary
// calendar with transactionId and returns the series master Graph created.
func (a *API) CreateRecurringCalendarEvent(
	ctx context.Context,
	creation calendar.EventCreation,
	token *auth.AccessToken,
) (calendar.SeriesMaster, error) {
	payload, err := EncodeCreateRecurringCalendarEventRequest(creation)
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	target, err := a.authority.PrimaryCalendarEventsURL()
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostCalendarEventCreate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	var ev WireCalendarEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return calendar.SeriesMaster{}, transport.ErrCalendarEventCreationOutcomeUnknown
	}
	master, err := ev.ToCreatedSeriesMaster(creation)
	if err != nil {
		return calendar.SeriesMaster{}, transport.ErrCalendarEventCreationOutcomeUnknown
	}
	return master, nil
}

// LoadVersionedSeriesMaster fetches a series master's editable shape and provider changeKey.
func (a *API) LoadVersionedSeriesMaster(
	ctx context.Context,
	view calendar.ViewReference,
	masterID shared.EventID,
	token *auth.AccessToken,
) (calendar.VersionedSeriesMaster, error) {
	checked, err := a.fetchCheckedSeriesMaster(ctx, view, masterID, token)
	if err != nil {
		return calendar.VersionedSeriesMaster{}, err
	}
	return checked.versioned, nil
}

// UpdateSeriesMaster verifies the current changeKey before sending the PATCH and confirming it.
func (a *API) UpdateSeriesMaster(
	ctx context.Context,
	update calendar.SeriesMasterUpdate,
	token *auth.AccessToken,
) (calendar.SeriesMaster, error) {
	source := update.Source()
	if _, err := a.currentSeriesMaster(ctx, source, token); err != nil {
		return calendar.SeriesMaster{}, err
	}
	payload, err := EncodeSeriesMasterUpdateRequest(update)
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	target, err := a.authority.CalendarEventURL(source.Master().ID().Value())
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchCalendarEventUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	return confirmSeriesMasterUpdate(update, body)
}

// DeleteSeriesMaster verifies the current changeKey and deletes the whole
// series using If-Match ETag.
func (a *API) DeleteSeriesMaster(
	ctx context.Context,
	master calendar.VersionedSeriesMaster,
	token *auth.AccessToken,
) error {
	current, err := a.currentSeriesMaster(ctx, master, token)
	if err != nil {
		return err
	}
	if current.etag == "" {
		return transport.ErrInvalidResponse
	}
	target, err := a.authority.CalendarEventURL(master.Master().ID().Value())
	if err != nil {
		return err
	}
	return a.transport.DeleteCalendarEvent(ctx, target, token, current.etag)
}

type checkedSeriesMaster struct {
	versioned calendar.VersionedSeriesMaster
	etag      string
}

func (a *API) fetchCheckedSeriesMaster(
	ctx context.Context,
	view calendar.ViewReference,
	masterID shared.EventID,
	token *auth.AccessToken,
) (checkedSeriesMaster, error) {
	target, err := a.authority.VersionedCalendarEventURL(masterID.Value())
	if err != nil {
		return checkedSeriesMaster{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadCalendarEvent, target, token)
	if err != nil {
		return checkedSeriesMaster{}, err
	}
	var ev WireCalendarEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return checkedSeriesMaster{}, transport.ErrInvalidResponse
	}
	versioned, err := ev.ToVersionedSeriesMaster(view)
	if err != nil {
		return checkedSeriesMaster{}, err
	}
	if versioned.Master().ID().Value() != masterID.Value() {
		return checkedSeriesMaster{}, transport.ErrInvalidRecord
	}
	return checkedSeriesMaster{versioned: versioned, etag: derefString(ev.ODataETag)}, nil
}

func (a *API) currentSeriesMaster(
	ctx context.Context,
	source calendar.VersionedSeriesMaster,
	token *auth.AccessToken,
) (checkedSeriesMaster, error) {
	captured := source.Master()
	current, err := a.fetchCheckedSeriesMaster(ctx, captured.Reference(), captured.ID(), token)
	if err != nil {
		if errors.Is(err, transport.ErrCalendarEventNotEditable) {
			return checkedSeriesMaster{}, transport.ErrCalendarEventChanged
		}
		return checkedSeriesMaster{}, err
	}
	if current.versioned.Version().Value() != source.Version().Value() {
		return checkedSeriesMaster{}, transport.ErrCalendarEventChanged
	}
	return current, nil
}

// ToCreatedSeriesMaster verifies transactionId and maps a newly created Graph series master.
func (ev WireCalendarEvent) ToCreatedSeriesMaster(creation calendar.EventCreation) (calendar.SeriesMaster, error) {
	if ev.TransactionID == nil || *ev.TransactionID != creation.ID().UUID().String() {
		return calendar.SeriesMaster{}, transport.ErrInvalidRecord
	}
	return ev.toSeriesMaster(creation.View(), creation.Draft().TimeZone().Value())
}

// ToVersionedSeriesMaster validates editable write-shape constraints and extracts changeKey.
func (ev WireCalendarEvent) ToVersionedSeriesMaster(view calendar.ViewReference) (calendar.VersionedSeriesMaster, error) {
	if !ev.hasSupportedSeriesMasterShape() || ev.ChangeKey == nil {
		return calendar.VersionedSeriesMaster{}, transport.ErrCalendarEventNotEditable
	}
	version, err := calendar.NewEventVersion(*ev.ChangeKey)
	if err != nil {
		return calendar.VersionedSeriesMaster{}, transport.ErrInvalidRecord
	}
	master, err := ev.ToSeriesMaster(view)
	if err != nil {
		return calendar.VersionedSeriesMaster{}, err
	}
	return calendar.NewVersionedSeriesMaster(master, version), nil
}

func (ev WireCalendarEvent) hasSupportedSeriesMasterShape() bool {
	isMaster := derefString(ev.EventType) == graphEventTypeSeriesMaster
	validSubject := ev.Subject.State == FieldValue && isValidEditableSubject(ev.Subject.Value)
	return isMaster && ev.hasEditableMeetingShape() && validSubject
}

// ToSeriesMaster maps a complete Graph seriesMaster record. Its start and end
// are the first occurrence in UTC, or in the zone its recurrence names when
// that is an IANA zone, and its recurrence names the zone in which the series
// keeps its local time.
func (ev WireCalendarEvent) ToSeriesMaster(view calendar.ViewReference) (calendar.SeriesMaster, error) {
	return ev.toSeriesMaster(view, "")
}

// toSeriesMaster maps a seriesMaster whose start and end arrive in UTC or in
// zone, the IANA zone a write sent them in. An empty zone falls back to the
// zone of the series' own recurrence range.
func (ev WireCalendarEvent) toSeriesMaster(view calendar.ViewReference, zone string) (calendar.SeriesMaster, error) {
	id, err := ev.eventID()
	if err != nil || derefString(ev.EventType) != graphEventTypeSeriesMaster || ev.Removed != nil {
		return calendar.SeriesMaster{}, transport.ErrInvalidRecord
	}
	if ev.Subject.State != FieldValue || ev.IsAllDay.State != FieldValue ||
		ev.Recurrence.State != FieldValue || ev.IsReminderOn.State != FieldValue {
		return calendar.SeriesMaster{}, transport.ErrInvalidRecord
	}
	recurrence, err := ev.Recurrence.Value.toDomain()
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	if zone == "" {
		zone = recurrence.Range().TimeZone()
	}
	occurrenceTime, err := seriesMasterTime(ev.Start, ev.End, ev.IsAllDay.Value, zone)
	if err != nil {
		return calendar.SeriesMaster{}, err
	}
	var details seriesMasterDetails
	if err := ev.applyCalendarDetailFields(&details); err != nil {
		return calendar.SeriesMaster{}, err
	}
	master, err := calendar.NewSeriesMaster(calendar.SeriesMasterInput{
		Reference:             view,
		ID:                    id,
		Subject:               ev.Subject.Value,
		Time:                  occurrenceTime,
		OriginalStartTimeZone: fieldOption(ev.OriginalStartTimeZone),
		OriginalEndTimeZone:   fieldOption(ev.OriginalEndTimeZone),
		Recurrence:            recurrence,
		Reminder:              details.reminder,
		OnlineMeeting:         details.onlineMeeting,
		OnlineMeetingProvider: details.provider,
		Attendees:             ev.lenientAttendees(),
	})
	if err != nil {
		return calendar.SeriesMaster{}, transport.ErrInvalidRecord
	}
	return master, nil
}

func fieldOption(field Field[string]) shared.Option[string] {
	if field.State == FieldValue {
		return shared.Some(field.Value)
	}
	return shared.None[string]()
}

// seriesMasterDetails collects the reminder and online meeting of a series master.
type seriesMasterDetails struct {
	reminder      shared.Option[calendar.Reminder]
	onlineMeeting bool
	provider      shared.Option[calendar.OnlineMeetingProvider]
}

func (d *seriesMasterDetails) SetReminder(reminder shared.Option[calendar.Reminder]) {
	d.reminder = reminder
}

// SetReminderMinutesIfOn ignores a lead time that arrives without isReminderOn;
// a series master is only read with isReminderOn present.
func (d *seriesMasterDetails) SetReminderMinutesIfOn(calendar.Reminder) {}

func (d *seriesMasterDetails) SetOnlineMeeting(on bool) { d.onlineMeeting = on }

func (d *seriesMasterDetails) SetOnlineMeetingProvider(provider shared.Option[calendar.OnlineMeetingProvider]) {
	d.provider = provider
}

// seriesMasterTime reads a series master's first occurrence. A timed range is
// UTC or the wall clock of zone, the IANA zone a write sent it in; an all-day
// range is UTC midnights.
func seriesMasterTime(
	startField, endField Field[WireDateTimeTimeZone],
	allDay bool,
	zone string,
) (calendar.OccurrenceTime, error) {
	if allDay {
		zone = ""
	}
	start, hasStart, err := parseSeriesMasterDateTime(startField, zone)
	if err != nil {
		return calendar.OccurrenceTime{}, err
	}
	end, hasEnd, err := parseSeriesMasterDateTime(endField, zone)
	if err != nil {
		return calendar.OccurrenceTime{}, err
	}
	if !hasStart || !hasEnd {
		return calendar.OccurrenceTime{}, transport.ErrInvalidRecord
	}
	var occurrenceTime calendar.OccurrenceTime
	if allDay {
		if !isUTCMidnight(start) || !isUTCMidnight(end) {
			return calendar.OccurrenceTime{}, transport.ErrInvalidRecord
		}
		occurrenceTime, err = calendar.NewAllDayOccurrence(calendar.DateOf(start), calendar.DateOf(end))
	} else {
		occurrenceTime, err = calendar.NewTimedOccurrence(start, end)
	}
	if err != nil {
		return calendar.OccurrenceTime{}, transport.ErrInvalidRecord
	}
	return occurrenceTime, nil
}

// parseSeriesMasterDateTime parses a start or end that Graph sends in UTC, or
// in zone, as an IANA name or the Windows time zone ID Graph reports for it. A wall clock that does not
// exist in zone, as one inside a daylight saving gap, fails closed.
func parseSeriesMasterDateTime(field Field[WireDateTimeTimeZone], zone string) (time.Time, bool, error) {
	if field.State != FieldValue {
		return parseOptionalCalendarTime(field)
	}
	dt := field.Value
	if dt.DateTime == nil || dt.TimeZone == nil || *dt.TimeZone == "UTC" {
		return parseOptionalCalendarTime(field)
	}
	if !calendar.SameTimeZone(*dt.TimeZone, zone) {
		return time.Time{}, false, transport.ErrInvalidRecord
	}
	location, _, ok := calendar.LoadTimeZoneLocation(*dt.TimeZone)
	if !ok {
		return time.Time{}, false, transport.ErrInvalidRecord
	}
	wall, err := time.Parse(time.RFC3339Nano, *dt.DateTime+"Z")
	if err != nil {
		return time.Time{}, false, transport.ErrInvalidRecord
	}
	parsed, err := time.ParseInLocation(graphLocalDateTimeLayout, *dt.DateTime, location)
	if err != nil {
		return time.Time{}, false, transport.ErrInvalidRecord
	}
	if !sameWallClock(parsed.In(location), wall) {
		return time.Time{}, false, transport.ErrInvalidRecord
	}
	return parsed.UTC(), true, nil
}

const graphLocalDateTimeLayout = "2006-01-02T15:04:05"

// sameWallClock reports whether local shows the same calendar date and clock
// time as wall, which was read as if it were UTC.
func sameWallClock(local, wall time.Time) bool {
	return local.Year() == wall.Year() && local.Month() == wall.Month() && local.Day() == wall.Day() &&
		local.Hour() == wall.Hour() && local.Minute() == wall.Minute() &&
		local.Second() == wall.Second() && local.Nanosecond() == wall.Nanosecond()
}

func isUTCMidnight(t time.Time) bool {
	return t.Equal(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC))
}

// EncodeCreateRecurringCalendarEventRequest encodes a POST /me/calendar/events
// payload for a recurring series with transactionId.
//
// A timed series sends its local wall-clock start and end in the draft's own
// zone, so Graph keeps that local time across daylight saving changes. An
// all-day series sends UTC midnights.
func EncodeCreateRecurringCalendarEventRequest(creation calendar.EventCreation) ([]byte, error) {
	draft := creation.Draft()
	recurrence, ok := draft.Recurrence().Get()
	if !ok {
		return nil, transport.ErrInvalidRecord
	}
	start, end, err := encodeSeriesRange(draft.Time(), draft.LocalStart(), draft.LocalEnd(), draft.TimeZone().Value())
	if err != nil {
		return nil, err
	}
	var allDay *bool
	if draft.Time().IsAllDay() {
		allDay = ptr(true)
	}
	payload, err := json.Marshal(struct {
		Subject       string             `json:"subject"`
		Start         wireCreateDateTime `json:"start"`
		End           wireCreateDateTime `json:"end"`
		IsAllDay      *bool              `json:"isAllDay,omitempty"`
		Recurrence    wireRecurrenceOut  `json:"recurrence"`
		TransactionID string             `json:"transactionId"`
		Attendees     *[]wireAttendeeOut `json:"attendees,omitempty"`
		wireEventDetails
	}{
		Subject:          draft.Subject(),
		Start:            start,
		End:              end,
		IsAllDay:         allDay,
		Recurrence:       encodeRecurrence(recurrence),
		TransactionID:    creation.ID().UUID().String(),
		Attendees:        encodeNewAttendees(draft.Attendees()),
		wireEventDetails: eventDetails(draft.Reminder(), draft.OnlineMeeting(), nil),
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// encodeSeriesRange writes the first occurrence of a series. A timed range is
// the local wall clock in zone; an all-day range is UTC midnights.
func encodeSeriesRange(
	occurrenceTime calendar.OccurrenceTime,
	localStart, localEnd calendar.LocalDateTime,
	zone string,
) (start, end wireCreateDateTime, err error) {
	if occurrenceTime.IsAllDay() {
		return encodeTimeRange(occurrenceTime)
	}
	return wireCreateDateTime{DateTime: formatGraphLocalDateTime(localStart), TimeZone: zone},
		wireCreateDateTime{DateTime: formatGraphLocalDateTime(localEnd), TimeZone: zone}, nil
}

func formatGraphLocalDateTime(local calendar.LocalDateTime) string {
	return local.AssumeUTC().Format("2006-01-02T15:04:05.999999999")
}

// EncodeSeriesMasterUpdateRequest encodes a minimal PATCH /me/events/{id}
// payload for a series master.
//
// An update that leaves the schedule and recurrence alone sends only the
// changed subject, reminder, and online meeting, so Graph does not rebuild the
// series' occurrences and exceptions. A schedule update sends the start, end,
// isAllDay, and recurrence together.
func EncodeSeriesMasterUpdateRequest(update calendar.SeriesMasterUpdate) ([]byte, error) {
	source := update.Source().Master()
	draft := update.Draft()

	var subject *string
	if source.Subject() != draft.Subject() {
		subject = ptr(draft.Subject())
	}
	details := eventDetails(
		draft.Reminder(), draft.OnlineMeeting(),
		&currentDetails{reminder: source.Reminder(), onlineMeeting: source.IsOnlineMeeting()},
	)
	body := struct {
		Subject    *string             `json:"subject,omitempty"`
		Start      *wireCreateDateTime `json:"start,omitempty"`
		End        *wireCreateDateTime `json:"end,omitempty"`
		IsAllDay   *bool               `json:"isAllDay,omitempty"`
		Recurrence *wireRecurrenceOut  `json:"recurrence,omitempty"`
		Attendees  *[]wireAttendeeOut  `json:"attendees,omitempty"`
		wireEventDetails
	}{Subject: subject, wireEventDetails: details}
	if update.ChangesAttendees() {
		body.Attendees = encodeAttendees(draft.Attendees())
	}

	if update.ChangesSchedule() {
		start, end, err := encodeSeriesRange(draft.Time(), draft.LocalStart(), draft.LocalEnd(), draft.TimeZone())
		if err != nil {
			return nil, err
		}
		recurrence := encodeRecurrence(draft.Recurrence())
		body.Start, body.End, body.Recurrence = &start, &end, &recurrence
		body.IsAllDay = ptr(draft.Time().IsAllDay())
	} else if subject == nil && details.isEmpty() && body.Attendees == nil {
		return nil, transport.ErrInvalidRecord
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

func confirmSeriesMasterUpdate(update calendar.SeriesMasterUpdate, response []byte) (calendar.SeriesMaster, error) {
	var ev WireCalendarEvent
	if err := json.Unmarshal(response, &ev); err != nil {
		return calendar.SeriesMaster{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	captured := update.Source().Master()
	master, err := ev.toSeriesMaster(captured.Reference(), update.Draft().TimeZone())
	if err != nil {
		return calendar.SeriesMaster{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	// An organization policy can apply the update without the online meeting.
	if !update.Confirms(master) && !update.ConfirmsWithoutOnlineMeeting(master) {
		return calendar.SeriesMaster{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	return master, nil
}
