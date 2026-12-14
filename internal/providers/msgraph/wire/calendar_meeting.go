package wire

import (
	"context"
	"encoding/json"
	"strings"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// WireResponseStatus models Graph's responseStatus object.
type WireResponseStatus struct {
	Response *string `json:"response"`
}

// wireAttendee models one entry of Graph's attendees list.
type wireAttendee struct {
	Type         *string             `json:"type"`
	Status       *WireResponseStatus `json:"status"`
	EmailAddress *WireEmailAddress   `json:"emailAddress"`
}

// calendarMeetingSetter is a sparse update that carries the organizer,
// attendees and responses of a meeting.
type calendarMeetingSetter interface {
	SetIsOrganizer(shared.Option[bool])
	SetOrganizer(shared.Option[calendar.Participant])
	SetAttendees([]calendar.Attendee)
	SetMyResponse(shared.Option[calendar.ResponseStatus])
	SetResponseRequested(shared.Option[bool])
	SetIsCancelled(bool)
}

// applyMeetingFields maps the meeting properties a record carries. A record
// that omits a property leaves it unchanged. A malformed attendee is skipped,
// a response status this version does not know reads as none, and a list
// longer than the domain allows keeps its first entries: the record is data
// the user did not write, and one bad entry must not hide the event.
func (ev WireCalendarEvent) applyMeetingFields(patch calendarMeetingSetter) error {
	switch ev.IsOrganizer.State {
	case FieldNull:
		patch.SetIsOrganizer(shared.None[bool]())
	case FieldValue:
		patch.SetIsOrganizer(shared.Some(ev.IsOrganizer.Value))
	}
	switch ev.Organizer.State {
	case FieldNull:
		patch.SetOrganizer(shared.None[calendar.Participant]())
	case FieldValue:
		patch.SetOrganizer(wireParticipant(ev.Organizer.Value))
	}
	switch ev.ResponseStatus.State {
	case FieldNull:
		patch.SetMyResponse(shared.None[calendar.ResponseStatus]())
	case FieldValue:
		patch.SetMyResponse(wireResponse(ev.ResponseStatus.Value))
	}
	switch ev.ResponseRequested.State {
	case FieldNull:
		patch.SetResponseRequested(shared.None[bool]())
	case FieldValue:
		patch.SetResponseRequested(shared.Some(ev.ResponseRequested.Value))
	}
	switch ev.IsCancelled.State {
	case FieldNull:
		return transport.ErrInvalidRecord
	case FieldValue:
		patch.SetIsCancelled(ev.IsCancelled.Value)
	}
	switch ev.Attendees.State {
	case FieldNull:
		patch.SetAttendees(nil)
	case FieldValue:
		attendees, err := decodeAttendees(ev.Attendees.Value, false)
		if err != nil {
			return err
		}
		patch.SetAttendees(attendees)
	}
	return nil
}

func wireParticipant(recipient WireRecipient) shared.Option[calendar.Participant] {
	if recipient.EmailAddress == nil || recipient.EmailAddress.Address == nil {
		return shared.None[calendar.Participant]()
	}
	address, err := mail.ParseRecipient(*recipient.EmailAddress.Address)
	if err != nil {
		return shared.None[calendar.Participant]()
	}
	return shared.Some(calendar.NewParticipant(address, optionalName(recipient.EmailAddress.Name)))
}

func optionalName(name *string) shared.Option[string] {
	if name == nil {
		return shared.None[string]()
	}
	return shared.Some(*name)
}

func wireResponse(status WireResponseStatus) shared.Option[calendar.ResponseStatus] {
	if status.Response == nil {
		return shared.None[calendar.ResponseStatus]()
	}
	parsed, ok := calendar.ParseResponseStatus(*status.Response)
	if !ok {
		return shared.None[calendar.ResponseStatus]()
	}
	return shared.Some(parsed)
}

func decodeAttendee(raw json.RawMessage) (calendar.Attendee, error) {
	var wire wireAttendee
	if err := json.Unmarshal(raw, &wire); err != nil || wire.EmailAddress == nil || wire.EmailAddress.Address == nil {
		return calendar.Attendee{}, transport.ErrInvalidRecord
	}
	address, err := mail.ParseRecipient(*wire.EmailAddress.Address)
	if err != nil {
		return calendar.Attendee{}, transport.ErrInvalidRecord
	}
	kind, ok := calendar.ParseAttendeeType(derefString(wire.Type))
	if !ok {
		return calendar.Attendee{}, transport.ErrInvalidRecord
	}
	status := shared.None[calendar.ResponseStatus]()
	if wire.Status != nil {
		status = wireResponse(*wire.Status)
	}
	attendee, err := calendar.NewAttendee(address, optionalName(wire.EmailAddress.Name), kind, status)
	if err != nil {
		return calendar.Attendee{}, transport.ErrInvalidRecord
	}
	return attendee, nil
}

// decodeAttendees maps an attendees list. A strict decode, for an event the
// user is about to edit, fails on a list that is too long, on an entry that is
// not valid, and on a repeated address, because the edit would otherwise send
// back a different list than the server holds. A lenient decode skips what it
// cannot read and keeps at most calendar.MaxEventAttendees entries.
func decodeAttendees(raws []json.RawMessage, strict bool) ([]calendar.Attendee, error) {
	if strict && len(raws) > calendar.MaxEventAttendees {
		return nil, transport.ErrInvalidRecord
	}
	var attendees []calendar.Attendee
	seen := make(map[string]bool, min(len(raws), calendar.MaxEventAttendees))
	for _, raw := range raws {
		attendee, err := decodeAttendee(raw)
		if err != nil {
			if strict {
				return nil, err
			}
			continue
		}
		key := strings.ToLower(attendee.Address().Value())
		if seen[key] {
			if strict {
				return nil, transport.ErrInvalidRecord
			}
			continue
		}
		if len(attendees) == calendar.MaxEventAttendees {
			break
		}
		seen[key] = true
		attendees = append(attendees, attendee)
	}
	return attendees, nil
}

// lenientAttendees returns the attendees of a record, none when it carries none.
func (ev WireCalendarEvent) lenientAttendees() []calendar.Attendee {
	if ev.Attendees.State != FieldValue {
		return nil
	}
	attendees, _ := decodeAttendees(ev.Attendees.Value, false)
	return attendees
}

// hasEditableMeetingShape reports whether the user may rewrite the event's
// attendees safely: the user organizes it, it is not cancelled, the attendee
// list is visible, and every attendee on it reads back exactly so the list the
// edit sends is the list the server holds.
func (ev WireCalendarEvent) hasEditableMeetingShape() bool {
	if ev.IsOrganizer.State != FieldValue || !ev.IsOrganizer.Value {
		return false
	}
	if ev.IsCancelled.State == FieldValue && ev.IsCancelled.Value {
		return false
	}
	if ev.HideAttendees.State == FieldValue && ev.HideAttendees.Value {
		return false
	}
	if ev.Attendees.State != FieldValue {
		return false
	}
	_, err := decodeAttendees(ev.Attendees.Value, true)
	return err == nil
}

// wireAttendeeOut is an attendee in a write payload. Graph ignores a status on
// write, so none is sent.
type wireAttendeeOut struct {
	EmailAddress wireAttendeeAddress `json:"emailAddress"`
	Type         string              `json:"type"`
}

type wireAttendeeAddress struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

// encodeAttendees encodes a list for a write. A nil result leaves attendees
// out of the payload; an empty, non-nil result writes [] and clears them.
func encodeAttendees(attendees []calendar.Attendee) *[]wireAttendeeOut {
	out := make([]wireAttendeeOut, 0, len(attendees))
	for _, attendee := range attendees {
		name, _ := attendee.Name().Get()
		out = append(out, wireAttendeeOut{
			EmailAddress: wireAttendeeAddress{Address: attendee.Address().Value(), Name: name},
			Type:         attendee.Type().WireValue(),
		})
	}
	return &out
}

// encodeNewAttendees encodes the attendees of a creation: none are left out.
func encodeNewAttendees(attendees []calendar.Attendee) *[]wireAttendeeOut {
	if len(attendees) == 0 {
		return nil
	}
	return encodeAttendees(attendees)
}

// ToVersionedInvitation validates that the record is an invitation the user
// can answer and extracts its changeKey. seriesMaster says whether the record
// must be the series master of a recurring invitation or an event.
//
// It returns ErrCalendarEventNotRespondable for an event the user organizes,
// a cancelled event, or a record of the wrong type.
func (ev WireCalendarEvent) ToVersionedInvitation(
	view calendar.ViewReference,
	eventID shared.EventID,
	seriesMaster bool,
) (calendar.VersionedInvitation, error) {
	id, err := ev.eventID()
	if err != nil || id != eventID || ev.Removed != nil {
		return calendar.VersionedInvitation{}, transport.ErrInvalidRecord
	}
	if !ev.isRespondableType(seriesMaster) || ev.IsOrganizer.State != FieldValue || ev.IsOrganizer.Value {
		return calendar.VersionedInvitation{}, transport.ErrCalendarEventNotRespondable
	}
	switch ev.IsCancelled.State {
	case FieldNull:
		return calendar.VersionedInvitation{}, transport.ErrInvalidRecord
	case FieldValue:
		if ev.IsCancelled.Value {
			return calendar.VersionedInvitation{}, transport.ErrCalendarEventNotRespondable
		}
	}
	if ev.ChangeKey == nil {
		return calendar.VersionedInvitation{}, transport.ErrCalendarEventNotRespondable
	}
	version, err := calendar.NewEventVersion(*ev.ChangeKey)
	if err != nil {
		return calendar.VersionedInvitation{}, transport.ErrInvalidRecord
	}
	subject, occurrenceTime, err := ev.invitationSchedule(view, seriesMaster)
	if err != nil {
		return calendar.VersionedInvitation{}, err
	}
	input := calendar.VersionedInvitationInput{
		View:              view,
		EventID:           id,
		IsSeriesMaster:    seriesMaster,
		Subject:           subject,
		Time:              occurrenceTime,
		Organizer:         shared.None[calendar.Participant](),
		MyResponse:        shared.None[calendar.ResponseStatus](),
		ResponseRequested: ev.ResponseRequested.State != FieldValue || ev.ResponseRequested.Value,
		Version:           version,
	}
	if ev.Organizer.State == FieldValue {
		input.Organizer = wireParticipant(ev.Organizer.Value)
	}
	if ev.ResponseStatus.State == FieldValue {
		input.MyResponse = wireResponse(ev.ResponseStatus.Value)
	}
	invitation, err := calendar.NewVersionedInvitation(input)
	if err != nil {
		return calendar.VersionedInvitation{}, transport.ErrInvalidRecord
	}
	return invitation, nil
}

// isRespondableType reports whether the record is the series master of a
// recurring invitation when seriesMaster is set, and otherwise a single event,
// an occurrence or an exception.
func (ev WireCalendarEvent) isRespondableType(seriesMaster bool) bool {
	switch derefString(ev.EventType) {
	case graphEventTypeSeriesMaster:
		return seriesMaster
	case graphEventTypeSingleInstance, graphEventTypeOccurrence, graphEventTypeException:
		return !seriesMaster
	default:
		return false
	}
}

// invitationSchedule returns the subject and time the user is shown when
// answering.
func (ev WireCalendarEvent) invitationSchedule(
	view calendar.ViewReference,
	seriesMaster bool,
) (shared.Option[string], calendar.OccurrenceTime, error) {
	if seriesMaster {
		master, err := ev.ToSeriesMaster(view)
		if err != nil {
			return shared.None[string](), calendar.OccurrenceTime{}, err
		}
		return shared.Some(master.Subject()), master.Time(), nil
	}
	occurrence, err := ev.ToOccurrence(view)
	if err != nil {
		return shared.None[string](), calendar.OccurrenceTime{}, err
	}
	return occurrence.Subject(), occurrence.Time(), nil
}

// LoadVersionedInvitation fetches an invitation and its provider changeKey.
func (a *API) LoadVersionedInvitation(
	ctx context.Context,
	view calendar.ViewReference,
	eventID shared.EventID,
	seriesMaster bool,
	token *auth.AccessToken,
) (calendar.VersionedInvitation, error) {
	target, err := a.authority.VersionedCalendarEventURL(eventID.Value())
	if err != nil {
		return calendar.VersionedInvitation{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadCalendarEvent, target, token)
	if err != nil {
		return calendar.VersionedInvitation{}, err
	}
	var ev WireCalendarEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return calendar.VersionedInvitation{}, transport.ErrInvalidResponse
	}
	return ev.ToVersionedInvitation(view, eventID, seriesMaster)
}

// RespondToInvitation rechecks the invitation and then sends the answer once.
//
// The recheck returns ErrCalendarEventChanged when the changeKey moved and
// ErrCalendarEventNotRespondable when the event is no longer an invitation the
// user can answer; neither sends anything. The answer itself is never retried.
func (a *API) RespondToInvitation(
	ctx context.Context,
	request calendar.MeetingResponseRequest,
	token *auth.AccessToken,
) error {
	payload, err := EncodeMeetingResponseRequest(request)
	if err != nil {
		return err
	}
	invitation := request.Invitation()
	current, err := a.LoadVersionedInvitation(
		ctx, invitation.View(), invitation.EventID(), invitation.IsSeriesMaster(), token)
	if err != nil {
		return err
	}
	if current.Version() != invitation.Version() {
		return transport.ErrCalendarEventChanged
	}
	target, err := a.authority.CalendarEventResponseURL(invitation.EventID().Value(), request.Action())
	if err != nil {
		return err
	}
	return a.transport.PostCalendarEventResponse(ctx, target, payload, token)
}

// EncodeMeetingResponseRequest encodes the body of an accept, tentativelyAccept
// or decline call. sendResponse is always written, because Graph's default is
// to tell the organizer. A comment is written only when it has text, and
// only when the response is sent.
func EncodeMeetingResponseRequest(request calendar.MeetingResponseRequest) ([]byte, error) {
	if !request.Action().Valid() {
		return nil, transport.ErrInvalidRecord
	}
	comment := request.Comment().Value()
	if comment != "" && !request.SendResponse() {
		return nil, transport.ErrInvalidRecord
	}
	payload, err := json.Marshal(struct {
		SendResponse bool   `json:"sendResponse"`
		Comment      string `json:"comment,omitempty"`
	}{SendResponse: request.SendResponse(), Comment: comment})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}
