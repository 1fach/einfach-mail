package calendar

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"reflect"

	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// meetingColumnNames are the stored organizer, attendee and response columns of
// calendar_events, calendar_event_rebuild and calendar_series_template.
const meetingColumnNames = `is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled`

// participantDocument is the JSON of an organizer. An empty name is no name,
// because a stored name is never empty.
type participantDocument struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

// attendeeDocument is the JSON of one attendee. An empty status is no status.
type attendeeDocument struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Status  string `json:"status"`
}

func documentOfParticipant(participant domaincalendar.Participant) participantDocument {
	name, _ := participant.Name().Get()
	return participantDocument{Address: participant.Address().Value(), Name: name}
}

func documentsOfAttendees(attendees []domaincalendar.Attendee) []attendeeDocument {
	documents := make([]attendeeDocument, 0, len(attendees))
	for _, attendee := range attendees {
		name, _ := attendee.Name().Get()
		document := attendeeDocument{
			Address: attendee.Address().Value(),
			Name:    name,
			Type:    attendee.Type().WireValue(),
		}
		if status, ok := attendee.Status().Get(); ok {
			document.Status = status.WireValue()
		}
		documents = append(documents, document)
	}
	return documents
}

func optionalString(value string) domainshared.Option[string] {
	if value == "" {
		return domainshared.None[string]()
	}
	return domainshared.Some(value)
}

// decodeStrictJSON decodes one JSON document and rejects unknown fields and
// trailing data.
func decodeStrictJSON(encoded string, target any) error {
	decoder := json.NewDecoder(bytes.NewReader([]byte(encoded)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil || decoder.More() {
		return appshared.ErrCacheInvalidData
	}
	return nil
}

// decodeParticipant rebuilds an organizer through the domain constructors and
// accepts the document only when encoding the result reproduces it.
func decodeParticipant(encoded string) (domaincalendar.Participant, error) {
	var document participantDocument
	if err := decodeStrictJSON(encoded, &document); err != nil {
		return domaincalendar.Participant{}, err
	}
	address, err := mail.ParseRecipient(document.Address)
	if err != nil {
		return domaincalendar.Participant{}, appshared.ErrCacheInvalidData
	}
	participant := domaincalendar.NewParticipant(address, optionalString(document.Name))
	if documentOfParticipant(participant) != document {
		return domaincalendar.Participant{}, appshared.ErrCacheInvalidData
	}
	return participant, nil
}

// decodeAttendees rebuilds the attendees through the domain constructors and
// accepts the document only when encoding the result reproduces it, so a
// duplicate, an unknown type, an empty list and unknown keys all fail as
// invalid cache data.
func decodeAttendees(encoded string) ([]domaincalendar.Attendee, error) {
	var documents []attendeeDocument
	if err := decodeStrictJSON(encoded, &documents); err != nil {
		return nil, err
	}
	attendees := make([]domaincalendar.Attendee, 0, len(documents))
	for _, document := range documents {
		address, err := mail.ParseRecipient(document.Address)
		kind, kindOK := domaincalendar.ParseAttendeeType(document.Type)
		if err != nil || !kindOK {
			return nil, appshared.ErrCacheInvalidData
		}
		status := domainshared.None[domaincalendar.ResponseStatus]()
		if document.Status != "" {
			parsed, ok := domaincalendar.ParseResponseStatus(document.Status)
			if !ok {
				return nil, appshared.ErrCacheInvalidData
			}
			status = domainshared.Some(parsed)
		}
		attendee, err := domaincalendar.NewAttendee(address, optionalString(document.Name), kind, status)
		if err != nil {
			return nil, appshared.ErrCacheInvalidData
		}
		attendees = append(attendees, attendee)
	}
	normalized, err := domaincalendar.NormalizeAttendees(attendees)
	if err != nil || len(normalized) == 0 ||
		!reflect.DeepEqual(documentsOfAttendees(normalized), documents) {
		return nil, appshared.ErrCacheInvalidData
	}
	return normalized, nil
}

// meetingSource is what an occurrence and a series template both report.
type meetingSource interface {
	IsOrganizer() domainshared.Option[bool]
	Organizer() domainshared.Option[domaincalendar.Participant]
	Attendees() []domaincalendar.Attendee
	MyResponse() domainshared.Option[domaincalendar.ResponseStatus]
	ResponseRequested() domainshared.Option[bool]
	IsCancelled() bool
}

// meetingPatchSetter is what an occurrence patch and a series template patch
// both accept.
type meetingPatchSetter interface {
	SetIsOrganizer(domainshared.Option[bool])
	SetOrganizer(domainshared.Option[domaincalendar.Participant])
	SetAttendees([]domaincalendar.Attendee)
	SetMyResponse(domainshared.Option[domaincalendar.ResponseStatus])
	SetResponseRequested(domainshared.Option[bool])
	SetIsCancelled(bool)
}

// meetingColumns are the stored organizer, attendees and responses of an event
// or a series template. A NULL flag is unknown and a NULL attendees document is
// no attendees.
type meetingColumns struct {
	isOrganizer       sql.NullInt64
	organizerJSON     sql.NullString
	attendeesJSON     sql.NullString
	myResponse        sql.NullString
	responseRequested sql.NullInt64
	isCancelled       int64
}

func nullBool(value domainshared.Option[bool]) sql.NullInt64 {
	if flag, ok := value.Get(); ok {
		return sql.NullInt64{Int64: boolInt(flag), Valid: true}
	}
	return sql.NullInt64{}
}

func boolInt(flag bool) int64 {
	if flag {
		return 1
	}
	return 0
}

func meetingColumnsOf(source meetingSource) (meetingColumns, error) {
	columns := meetingColumns{
		isOrganizer:       nullBool(source.IsOrganizer()),
		responseRequested: nullBool(source.ResponseRequested()),
		isCancelled:       boolInt(source.IsCancelled()),
	}
	if organizer, ok := source.Organizer().Get(); ok {
		encoded, err := json.Marshal(documentOfParticipant(organizer))
		if err != nil {
			return meetingColumns{}, appshared.ErrCacheInvalidData
		}
		columns.organizerJSON = sql.NullString{String: string(encoded), Valid: true}
	}
	if attendees := source.Attendees(); len(attendees) > 0 {
		encoded, err := json.Marshal(documentsOfAttendees(attendees))
		if err != nil {
			return meetingColumns{}, appshared.ErrCacheInvalidData
		}
		columns.attendeesJSON = sql.NullString{String: string(encoded), Valid: true}
	}
	if response, ok := source.MyResponse().Get(); ok {
		columns.myResponse = sql.NullString{String: response.WireValue(), Valid: true}
	}
	return columns, nil
}

// args lists the columns in the order of meetingColumnNames.
func (c meetingColumns) args() []any {
	return []any{c.isOrganizer, c.organizerJSON, c.attendeesJSON, c.myResponse, c.responseRequested, c.isCancelled}
}

// scanTargets lists where a row's meeting columns are scanned, in the order of
// meetingColumnNames.
func (c *meetingColumns) scanTargets() []any {
	return []any{
		&c.isOrganizer, &c.organizerJSON, &c.attendeesJSON, &c.myResponse, &c.responseRequested, &c.isCancelled,
	}
}

func decodeNullBool(value sql.NullInt64) (domainshared.Option[bool], error) {
	switch {
	case !value.Valid:
		return domainshared.None[bool](), nil
	case value.Int64 == 0 || value.Int64 == 1:
		return domainshared.Some(value.Int64 == 1), nil
	default:
		return domainshared.None[bool](), appshared.ErrCacheInvalidData
	}
}

// applyTo decodes the columns into patch. It fails closed with
// appshared.ErrCacheInvalidData for a flag that is not 0 or 1, an unknown
// response, or a damaged organizer or attendees document.
func (c meetingColumns) applyTo(patch meetingPatchSetter) error {
	isOrganizer, err := decodeNullBool(c.isOrganizer)
	if err != nil {
		return err
	}
	responseRequested, err := decodeNullBool(c.responseRequested)
	if err != nil {
		return err
	}
	if c.isCancelled != 0 && c.isCancelled != 1 {
		return appshared.ErrCacheInvalidData
	}
	organizer := domainshared.None[domaincalendar.Participant]()
	if c.organizerJSON.Valid {
		decoded, err := decodeParticipant(c.organizerJSON.String)
		if err != nil {
			return err
		}
		organizer = domainshared.Some(decoded)
	}
	var attendees []domaincalendar.Attendee
	if c.attendeesJSON.Valid {
		if attendees, err = decodeAttendees(c.attendeesJSON.String); err != nil {
			return err
		}
	}
	response := domainshared.None[domaincalendar.ResponseStatus]()
	if c.myResponse.Valid {
		parsed, ok := domaincalendar.ParseResponseStatus(c.myResponse.String)
		if !ok || parsed.WireValue() != c.myResponse.String {
			return appshared.ErrCacheInvalidData
		}
		response = domainshared.Some(parsed)
	}
	patch.SetIsOrganizer(isOrganizer)
	patch.SetOrganizer(organizer)
	patch.SetAttendees(attendees)
	patch.SetMyResponse(response)
	patch.SetResponseRequested(responseRequested)
	patch.SetIsCancelled(c.isCancelled == 1)
	return nil
}

// draftAttendeesColumn is the attendees_json value of a draft: NULL for no attendees.
func draftAttendeesColumn(draft domaincalendar.EventDraft) (sql.NullString, error) {
	attendees := draft.Attendees()
	if len(attendees) == 0 {
		return sql.NullString{}, nil
	}
	encoded, err := json.Marshal(documentsOfAttendees(attendees))
	if err != nil {
		return sql.NullString{}, appshared.ErrCacheInvalidData
	}
	return sql.NullString{String: string(encoded), Valid: true}, nil
}

// decodeDraftAttendees reads a pending creation's attendees_json.
func decodeDraftAttendees(column sql.NullString) ([]domaincalendar.Attendee, error) {
	if !column.Valid {
		return nil, nil
	}
	return decodeAttendees(column.String)
}
