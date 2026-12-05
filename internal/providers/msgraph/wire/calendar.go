package wire

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// CalendarDeltaRequest requests either an initial fixed-range view delta or continuation from link.
type CalendarDeltaRequest struct {
	ContinueLink shared.Option[calendar.DeltaLink]
}

// InitialCalendarDeltaRequest starts a fresh fixed-range calendar view delta query.
func InitialCalendarDeltaRequest() CalendarDeltaRequest {
	return CalendarDeltaRequest{ContinueLink: shared.None[calendar.DeltaLink]()}
}

// ContinueCalendarDeltaRequest resumes a calendar view delta query from an opaque link.
func ContinueCalendarDeltaRequest(link calendar.DeltaLink) CalendarDeltaRequest {
	return CalendarDeltaRequest{ContinueLink: shared.Some(link)}
}

// CalendarDeltaResponse is either a validated delta page or a reset signal.
type CalendarDeltaResponse struct {
	Page          calendar.DeltaPage
	ResponseBytes int
	IsReset       bool
	ResetLink     shared.Option[calendar.DeltaLink]
}

// CalendarDeltaPage fetches and decodes one calendarView/delta page or reset signal.
func (a *API) CalendarDeltaPage(
	ctx context.Context,
	view calendar.ViewReference,
	req CalendarDeltaRequest,
	token *auth.AccessToken,
) (CalendarDeltaResponse, error) {
	op := transport.CalendarDeltaInitial
	var target transport.URL
	var err error
	if link, ok := req.ContinueLink.Get(); ok {
		op = transport.CalendarDeltaContinuation
		target, err = a.authority.CalendarDeltaOpaqueLink(link.Value())
	} else {
		target, err = a.authority.CalendarViewDeltaURL(view.Range())
	}
	if err != nil {
		return CalendarDeltaResponse{}, err
	}

	resp, err := a.transport.GetCalendarDelta(ctx, op, target, token)
	if err != nil {
		return CalendarDeltaResponse{}, err
	}
	if resp.IsReset {
		resetLink := shared.None[calendar.DeltaLink]()
		if rawLoc, ok := resp.ResetLocation.Get(); ok {
			validated, err := a.authority.CalendarDeltaResetLink(view.Range(), rawLoc)
			if err != nil {
				return CalendarDeltaResponse{}, err
			}
			resetLink = shared.Some(calendar.NewDeltaLink(validated.Raw()))
		}
		return CalendarDeltaResponse{
			IsReset:       true,
			ResetLink:     resetLink,
			ResponseBytes: resp.ResponseBytes,
		}, nil
	}

	page, err := a.DecodeCalendarDeltaPage(resp.Body)
	if err != nil {
		return CalendarDeltaResponse{}, err
	}
	return CalendarDeltaResponse{
		Page:          page,
		ResponseBytes: resp.ResponseBytes,
	}, nil
}

// DecodeCalendarDeltaPage decodes a Graph calendarView/delta JSON page and validates links.
func (a *API) DecodeCalendarDeltaPage(raw []byte) (calendar.DeltaPage, error) {
	var envelope DeltaPageEnvelope[WireCalendarEvent]
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Value == nil {
		return calendar.DeltaPage{}, transport.ErrInvalidResponse
	}
	progress, err := a.calendarDeltaProgress(envelope.NextLink, envelope.DeltaLink)
	if err != nil {
		return calendar.DeltaPage{}, err
	}
	changes := make([]calendar.DeltaChange, 0, len(envelope.Value))
	for _, ev := range envelope.Value {
		change, err := ev.ToDeltaChange()
		if err != nil {
			return calendar.DeltaPage{}, err
		}
		changes = append(changes, change)
	}
	return calendar.NewDeltaPage(changes, progress), nil
}

func (a *API) calendarDeltaProgress(nextLink, deltaLink *string) (calendar.DeltaProgress, error) {
	if nextLink != nil && deltaLink == nil {
		validated, err := a.authority.CalendarDeltaOpaqueLink(*nextLink)
		if err != nil {
			return calendar.DeltaProgress{}, err
		}
		return calendar.NextDeltaPage(calendar.NewDeltaLink(validated.Raw())), nil
	}
	if nextLink == nil && deltaLink != nil {
		validated, err := a.authority.CalendarDeltaOpaqueLink(*deltaLink)
		if err != nil {
			return calendar.DeltaProgress{}, err
		}
		return calendar.CompletedDeltaRound(calendar.NewDeltaLink(validated.Raw())), nil
	}
	return calendar.DeltaProgress{}, transport.ErrInvalidResponse
}

// CreateCalendarEvent creates a one-off timed event on the primary calendar with transactionId.
func (a *API) CreateCalendarEvent(
	ctx context.Context,
	creation calendar.EventCreation,
	token *auth.AccessToken,
) (calendar.Occurrence, error) {
	target, err := a.authority.PrimaryCalendarEventsURL()
	if err != nil {
		return calendar.Occurrence{}, err
	}
	payload, err := EncodeCreateCalendarEventRequest(creation)
	if err != nil {
		return calendar.Occurrence{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostCalendarEventCreate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return calendar.Occurrence{}, err
	}
	var ev WireCalendarEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return calendar.Occurrence{}, transport.ErrCalendarEventCreationOutcomeUnknown
	}
	occ, err := ev.ToCreatedOccurrence(creation)
	if err != nil {
		return calendar.Occurrence{}, transport.ErrCalendarEventCreationOutcomeUnknown
	}
	return occ, nil
}

// LoadVersionedCalendarEvent fetches an event's editable shape and provider changeKey.
func (a *API) LoadVersionedCalendarEvent(
	ctx context.Context,
	event calendar.Occurrence,
	token *auth.AccessToken,
) (calendar.VersionedEvent, error) {
	checked, err := a.fetchCheckedVersionedEvent(ctx, event, token)
	if err != nil {
		return calendar.VersionedEvent{}, err
	}
	occ := checked.versioned.Occurrence()
	if !occ.Reference().Equal(event.Reference()) || occ.ID().Value() != event.ID().Value() {
		return calendar.VersionedEvent{}, transport.ErrInvalidRecord
	}
	return checked.versioned, nil
}

// UpdateCalendarEvent verifies the current changeKey before sending a minimal PATCH and confirming it.
func (a *API) UpdateCalendarEvent(
	ctx context.Context,
	update calendar.EventUpdate,
	token *auth.AccessToken,
) (calendar.Occurrence, error) {
	current, err := a.currentVersionedEvent(ctx, update.Source(), token)
	if err != nil {
		return calendar.Occurrence{}, err
	}
	payload, err := EncodeCalendarEventUpdateRequest(update)
	if err != nil {
		return calendar.Occurrence{}, err
	}
	target, err := a.authority.CalendarEventURL(update.Source().Occurrence().ID().Value())
	if err != nil {
		return calendar.Occurrence{}, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchCalendarEventUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return calendar.Occurrence{}, err
	}
	return confirmCalendarEventUpdate(update, current.versioned, body)
}

// DeleteCalendarEvent verifies the current changeKey and deletes the event using If-Match ETag.
func (a *API) DeleteCalendarEvent(
	ctx context.Context,
	event calendar.VersionedEvent,
	token *auth.AccessToken,
) error {
	current, err := a.currentVersionedEvent(ctx, event, token)
	if err != nil {
		return err
	}
	if current.etag == "" {
		return transport.ErrInvalidResponse
	}
	target, err := a.authority.CalendarEventURL(event.Occurrence().ID().Value())
	if err != nil {
		return err
	}
	return a.transport.DeleteCalendarEvent(ctx, target, token, current.etag)
}

type checkedVersionedEvent struct {
	versioned calendar.VersionedEvent
	etag      string
}

func (a *API) fetchCheckedVersionedEvent(
	ctx context.Context,
	event calendar.Occurrence,
	token *auth.AccessToken,
) (checkedVersionedEvent, error) {
	target, err := a.authority.VersionedCalendarEventURL(event.ID().Value())
	if err != nil {
		return checkedVersionedEvent{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadCalendarEvent, target, token)
	if err != nil {
		return checkedVersionedEvent{}, err
	}
	var ev WireCalendarEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return checkedVersionedEvent{}, transport.ErrInvalidResponse
	}
	versioned, err := ev.ToVersionedEvent(event.Reference())
	if err != nil {
		return checkedVersionedEvent{}, err
	}
	return checkedVersionedEvent{
		versioned: versioned,
		etag:      derefString(ev.ODataETag),
	}, nil
}

func (a *API) currentVersionedEvent(
	ctx context.Context,
	source calendar.VersionedEvent,
	token *auth.AccessToken,
) (checkedVersionedEvent, error) {
	current, err := a.fetchCheckedVersionedEvent(ctx, source.Occurrence(), token)
	if err != nil {
		if errors.Is(err, transport.ErrCalendarEventNotEditable) {
			return checkedVersionedEvent{}, transport.ErrCalendarEventChanged
		}
		return checkedVersionedEvent{}, err
	}
	curOcc := current.versioned.Occurrence()
	srcOcc := source.Occurrence()
	sameRef := curOcc.Reference().Equal(srcOcc.Reference())
	sameID := curOcc.ID().Value() == srcOcc.ID().Value()
	sameVersion := current.versioned.Version().Value() == source.Version().Value()
	if !sameRef || !sameID || !sameVersion {
		return checkedVersionedEvent{}, transport.ErrCalendarEventChanged
	}
	return current, nil
}

// WireLocation models Graph's location object.
type WireLocation struct {
	DisplayName *string `json:"displayName"`
}

// WireDateTimeTimeZone models Graph's dateTimeTimeZone object.
type WireDateTimeTimeZone struct {
	DateTime *string `json:"dateTime"`
	TimeZone *string `json:"timeZone"`
}

// WireCalendarEvent models a Graph event / calendarView delta record.
type WireCalendarEvent struct {
	ID                    *string                     `json:"id"`
	TransactionID         *string                     `json:"transactionId"`
	Subject               Field[string]               `json:"subject"`
	Location              Field[WireLocation]         `json:"location"`
	Start                 Field[WireDateTimeTimeZone] `json:"start"`
	End                   Field[WireDateTimeTimeZone] `json:"end"`
	IsAllDay              Field[bool]                 `json:"isAllDay"`
	OriginalStartTimeZone Field[string]               `json:"originalStartTimeZone"`
	OriginalEndTimeZone   Field[string]               `json:"originalEndTimeZone"`
	EventType             *string                     `json:"type"`
	SeriesMasterID        *string                     `json:"seriesMasterId"`
	IsOrganizer           *bool                       `json:"isOrganizer"`
	Attendees             *[]json.RawMessage          `json:"attendees"`
	IsOnlineMeeting       *bool                       `json:"isOnlineMeeting"`
	ChangeKey             *string                     `json:"changeKey"`
	ODataETag             *string                     `json:"@odata.etag"`
	Removed               *Removed                    `json:"@removed"`
}

// ToDeltaChange maps a sparse Graph calendar event into a domain calendar.DeltaChange.
func (ev WireCalendarEvent) ToDeltaChange() (calendar.DeltaChange, error) {
	if ev.ID == nil {
		return calendar.DeltaChange{}, transport.ErrInvalidRecord
	}
	id, err := shared.NewEventID(*ev.ID)
	if err != nil {
		return calendar.DeltaChange{}, transport.ErrInvalidRecord
	}
	if ev.Removed != nil {
		return calendar.NewRemovedChange(id), nil
	}
	switch derefString(ev.EventType) {
	case graphEventTypeSeriesMaster:
		return ev.seriesMasterChange(id)
	case graphEventTypeOccurrence:
		return ev.seriesInstanceChange(id)
	}

	var patch calendar.OccurrencePatch
	applyCalendarContentFields(ev.Subject, ev.Location, &patch)
	applyCalendarZoneFields(ev.OriginalStartTimeZone, ev.OriginalEndTimeZone, &patch)
	timePatch, hasTime, err := buildCalendarTimePatch(ev.Start, ev.End, ev.IsAllDay)
	if err != nil {
		return calendar.DeltaChange{}, err
	}
	if hasTime {
		patch.SetTime(timePatch)
	}
	if derefString(ev.EventType) == graphEventTypeException {
		masterID, err := ev.seriesMasterID()
		if err != nil {
			return calendar.DeltaChange{}, err
		}
		return calendar.NewSeriesExceptionChange(id, masterID, patch), nil
	}
	return calendar.NewUpsertChange(id, patch), nil
}

// Graph sends a recurring series as one seriesMaster record with every field
// and one sparse occurrence record per instance in the view. Exceptions and
// single instances are ordinary events with every field. An exception also
// names its master, the only link to it: deleting the series sends one
// removal for the master and nothing for its exceptions.
const (
	graphEventTypeSeriesMaster = "seriesMaster"
	graphEventTypeOccurrence   = "occurrence"
	graphEventTypeException    = "exception"
)

// seriesMasterID returns the series master a record of a series names.
func (ev WireCalendarEvent) seriesMasterID() (shared.EventID, error) {
	if ev.SeriesMasterID == nil {
		return shared.EventID{}, transport.ErrInvalidRecord
	}
	masterID, err := shared.NewEventID(*ev.SeriesMasterID)
	if err != nil {
		return shared.EventID{}, transport.ErrInvalidRecord
	}
	return masterID, nil
}

// seriesMasterChange maps a seriesMaster record to its series template. The
// master's own start and end are the series bounds, not an occurrence.
func (ev WireCalendarEvent) seriesMasterChange(id shared.EventID) (calendar.DeltaChange, error) {
	var patch calendar.SeriesTemplatePatch
	applyCalendarContentFields(ev.Subject, ev.Location, &patch)
	applyCalendarZoneFields(ev.OriginalStartTimeZone, ev.OriginalEndTimeZone, &patch)
	switch ev.IsAllDay.State {
	case FieldNull:
		return calendar.DeltaChange{}, transport.ErrInvalidRecord
	case FieldValue:
		patch.SetIsAllDay(ev.IsAllDay.Value)
	}
	return calendar.NewSeriesMasterChange(id, patch), nil
}

// seriesInstanceChange maps a sparse occurrence record: only its series id and
// instants are meaningful, every other field belongs to the series master.
func (ev WireCalendarEvent) seriesInstanceChange(id shared.EventID) (calendar.DeltaChange, error) {
	masterID, err := ev.seriesMasterID()
	if err != nil {
		return calendar.DeltaChange{}, err
	}
	start, hasStart, err := parseOptionalCalendarTime(ev.Start)
	if err != nil {
		return calendar.DeltaChange{}, err
	}
	end, hasEnd, err := parseOptionalCalendarTime(ev.End)
	if err != nil {
		return calendar.DeltaChange{}, err
	}
	if !hasStart || !hasEnd {
		return calendar.DeltaChange{}, transport.ErrInvalidRecord
	}
	instance, err := calendar.NewSeriesInstance(masterID, start, end)
	if err != nil {
		return calendar.DeltaChange{}, transport.ErrInvalidRecord
	}
	return calendar.NewSeriesInstanceChange(id, instance), nil
}

// ToOccurrence maps a complete Graph calendar event into a domain calendar.Occurrence.
func (ev WireCalendarEvent) ToOccurrence(view calendar.ViewReference) (calendar.Occurrence, error) {
	change, err := ev.ToDeltaChange()
	if err != nil {
		return calendar.Occurrence{}, err
	}
	patch, isUpsert := change.Upsert()
	if !isUpsert {
		return calendar.Occurrence{}, transport.ErrInvalidRecord
	}
	occ, err := patch.NewOccurrence(view, change.ID())
	if err != nil {
		return calendar.Occurrence{}, transport.ErrInvalidRecord
	}
	return occ, nil
}

// ToCreatedOccurrence verifies transactionId and maps a newly created Graph event.
func (ev WireCalendarEvent) ToCreatedOccurrence(creation calendar.EventCreation) (calendar.Occurrence, error) {
	expectedTxID := creation.ID().UUID().String()
	if ev.TransactionID == nil || *ev.TransactionID != expectedTxID {
		return calendar.Occurrence{}, transport.ErrInvalidRecord
	}
	return ev.ToOccurrence(creation.View())
}

// ToVersionedEvent validates editable write-shape constraints and extracts changeKey.
func (ev WireCalendarEvent) ToVersionedEvent(view calendar.ViewReference) (calendar.VersionedEvent, error) {
	if !ev.hasSupportedWriteShape() {
		return calendar.VersionedEvent{}, transport.ErrCalendarEventNotEditable
	}
	if ev.ChangeKey == nil {
		return calendar.VersionedEvent{}, transport.ErrCalendarEventNotEditable
	}
	version, err := calendar.NewEventVersion(*ev.ChangeKey)
	if err != nil {
		return calendar.VersionedEvent{}, transport.ErrInvalidRecord
	}
	occ, err := ev.ToOccurrence(view)
	if err != nil {
		return calendar.VersionedEvent{}, err
	}
	return calendar.NewVersionedEvent(occ, version), nil
}

func (ev WireCalendarEvent) hasSupportedWriteShape() bool {
	isSingle := ev.EventType != nil && *ev.EventType == "singleInstance"
	isOrg := ev.IsOrganizer != nil && *ev.IsOrganizer
	noAttendees := ev.Attendees != nil && len(*ev.Attendees) == 0
	notOnline := ev.IsOnlineMeeting != nil && !*ev.IsOnlineMeeting
	knownAllDay := ev.IsAllDay.State == FieldValue
	validSubject := ev.Subject.State == FieldValue && isValidEditableSubject(ev.Subject.Value)
	return isSingle && isOrg && noAttendees && notOnline && knownAllDay && validSubject
}

func isValidEditableSubject(subject string) bool {
	if strings.TrimSpace(subject) == "" {
		return false
	}
	for _, r := range subject {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// calendarContentSetter is a sparse update that carries a subject and location.
type calendarContentSetter interface {
	SetSubject(shared.Option[string])
	SetLocation(shared.Option[string])
}

// calendarZoneSetter is a sparse update that carries original time zones.
type calendarZoneSetter interface {
	SetOriginalStartTimeZone(shared.Option[string])
	SetOriginalEndTimeZone(shared.Option[string])
}

func applyCalendarContentFields(
	subject Field[string],
	location Field[WireLocation],
	patch calendarContentSetter,
) {
	switch subject.State {
	case FieldNull:
		patch.SetSubject(shared.None[string]())
	case FieldValue:
		patch.SetSubject(shared.Some(subject.Value))
	}
	switch location.State {
	case FieldNull:
		patch.SetLocation(shared.None[string]())
	case FieldValue:
		if location.Value.DisplayName == nil {
			patch.SetLocation(shared.None[string]())
		} else {
			patch.SetLocation(shared.Some(*location.Value.DisplayName))
		}
	}
}

func applyCalendarZoneFields(
	origStart Field[string],
	origEnd Field[string],
	patch calendarZoneSetter,
) {
	switch origStart.State {
	case FieldNull:
		patch.SetOriginalStartTimeZone(shared.None[string]())
	case FieldValue:
		patch.SetOriginalStartTimeZone(shared.Some(origStart.Value))
	}
	switch origEnd.State {
	case FieldNull:
		patch.SetOriginalEndTimeZone(shared.None[string]())
	case FieldValue:
		patch.SetOriginalEndTimeZone(shared.Some(origEnd.Value))
	}
}

func buildCalendarTimePatch(
	startField Field[WireDateTimeTimeZone],
	endField Field[WireDateTimeTimeZone],
	allDayField Field[bool],
) (calendar.OccurrenceTimePatch, bool, error) {
	var timePatch calendar.OccurrenceTimePatch
	var changed bool

	startTime, hasStart, err := parseOptionalCalendarTime(startField)
	if err != nil {
		return calendar.OccurrenceTimePatch{}, false, err
	}
	if hasStart {
		timePatch.SetStart(startTime)
		changed = true
	}

	endTime, hasEnd, err := parseOptionalCalendarTime(endField)
	if err != nil {
		return calendar.OccurrenceTimePatch{}, false, err
	}
	if hasEnd {
		timePatch.SetEnd(endTime)
		changed = true
	}

	switch allDayField.State {
	case FieldNull:
		return calendar.OccurrenceTimePatch{}, false, transport.ErrInvalidRecord
	case FieldValue:
		timePatch.SetIsAllDay(allDayField.Value)
		changed = true
	}
	return timePatch, changed, nil
}

func parseOptionalCalendarTime(field Field[WireDateTimeTimeZone]) (time.Time, bool, error) {
	switch field.State {
	case FieldMissing:
		return time.Time{}, false, nil
	case FieldNull:
		return time.Time{}, false, transport.ErrInvalidRecord
	case FieldValue:
		parsed, err := parseGraphUTCDateTime(field.Value)
		if err != nil {
			return time.Time{}, false, err
		}
		return parsed, true, nil
	default:
		return time.Time{}, false, transport.ErrInvalidRecord
	}
}

func parseGraphUTCDateTime(dt WireDateTimeTimeZone) (time.Time, error) {
	if dt.DateTime == nil || dt.TimeZone == nil || *dt.TimeZone != "UTC" {
		return time.Time{}, transport.ErrInvalidRecord
	}
	parsed, err := time.Parse(time.RFC3339Nano, *dt.DateTime+"Z")
	if err != nil {
		return time.Time{}, transport.ErrInvalidRecord
	}
	return parsed.UTC(), nil
}

type wireCreateDateTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone"`
}

// encodeTimeRange writes a timed or all-day range as Graph's start and
// end. Both are written in UTC: Graph requires the midnight start and end of
// an all-day event in one time zone, and UTC is the zone it returns them in,
// which the read adapter turns back into the same dates. An all-day end is
// the exclusive next date.
func encodeTimeRange(occurrenceTime calendar.OccurrenceTime) (start, end wireCreateDateTime, err error) {
	startInstant, endInstant, timed := occurrenceTime.Timed()
	if !timed {
		startDate, endDate, _ := occurrenceTime.AllDay()
		startInstant, endInstant = startDate.MidnightUTC(), endDate.MidnightUTC()
	}
	startText, err := formatGraphUTCDateTime(startInstant)
	if err != nil {
		return start, end, err
	}
	endText, err := formatGraphUTCDateTime(endInstant)
	if err != nil {
		return start, end, err
	}
	return wireCreateDateTime{DateTime: startText, TimeZone: "UTC"},
		wireCreateDateTime{DateTime: endText, TimeZone: "UTC"}, nil
}

// EncodeCreateCalendarEventRequest encodes a POST /me/calendar/events payload with transactionId.
func EncodeCreateCalendarEventRequest(creation calendar.EventCreation) ([]byte, error) {
	occurrenceTime := creation.Draft().Time()
	start, end, err := encodeTimeRange(occurrenceTime)
	if err != nil {
		return nil, err
	}
	var allDay *bool
	if occurrenceTime.IsAllDay() {
		allDay = ptr(true)
	}
	payload, err := json.Marshal(struct {
		Subject       string             `json:"subject"`
		Start         wireCreateDateTime `json:"start"`
		End           wireCreateDateTime `json:"end"`
		IsAllDay      *bool              `json:"isAllDay,omitempty"`
		TransactionID string             `json:"transactionId"`
	}{
		Subject:       creation.Draft().Subject(),
		Start:         start,
		End:           end,
		IsAllDay:      allDay,
		TransactionID: creation.ID().UUID().String(),
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// EncodeCalendarEventUpdateRequest encodes a minimal PATCH /me/events/{id} payload.
//
// isAllDay is sent only when the update turns a timed event all-day or an
// all-day event timed; moving the dates of an all-day event sends start and end.
func EncodeCalendarEventUpdateRequest(update calendar.EventUpdate) ([]byte, error) {
	source := update.Source().Occurrence()
	draft := update.Draft()

	var subjectPtr *string
	srcSubj, hasSrcSubj := source.Subject().Get()
	if !hasSrcSubj || srcSubj != draft.Subject() {
		s := draft.Subject()
		subjectPtr = &s
	}

	var startPtr, endPtr *wireCreateDateTime
	var allDayPtr *bool
	if !source.Time().Equal(draft.Time()) {
		start, end, err := encodeTimeRange(draft.Time())
		if err != nil {
			return nil, err
		}
		startPtr, endPtr = &start, &end
		if source.Time().IsAllDay() != draft.Time().IsAllDay() {
			allDayPtr = ptr(draft.Time().IsAllDay())
		}
	}

	if subjectPtr == nil && startPtr == nil {
		return nil, transport.ErrInvalidRecord
	}
	payload, err := json.Marshal(struct {
		Subject  *string             `json:"subject,omitempty"`
		Start    *wireCreateDateTime `json:"start,omitempty"`
		End      *wireCreateDateTime `json:"end,omitempty"`
		IsAllDay *bool               `json:"isAllDay,omitempty"`
	}{
		Subject:  subjectPtr,
		Start:    startPtr,
		End:      endPtr,
		IsAllDay: allDayPtr,
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

func ptr[T any](value T) *T { return &value }

func confirmCalendarEventUpdate(
	update calendar.EventUpdate,
	current calendar.VersionedEvent,
	response []byte,
) (calendar.Occurrence, error) {
	var wireEv WireCalendarEvent
	if err := json.Unmarshal(response, &wireEv); err != nil {
		return calendar.Occurrence{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	change, err := wireEv.ToDeltaChange()
	if err != nil {
		return calendar.Occurrence{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	patch, isUpsert := change.Upsert()
	if !isUpsert || change.ID().Value() != update.Source().Occurrence().ID().Value() {
		return calendar.Occurrence{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	updated := current.Occurrence()
	if err := patch.ApplyTo(&updated); err != nil {
		return calendar.Occurrence{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	if !update.Confirms(updated) {
		return calendar.Occurrence{}, transport.ErrCalendarEventUpdateOutcomeUnknown
	}
	return updated, nil
}

func formatGraphUTCDateTime(t time.Time) (string, error) {
	_, offset := t.Zone()
	if offset != 0 {
		return "", transport.ErrInvalidRecord
	}
	formatted := t.UTC().Format(time.RFC3339Nano)
	trimmed, ok := strings.CutSuffix(formatted, "Z")
	if !ok {
		return "", transport.ErrInvalidRecord
	}
	return trimmed, nil
}
