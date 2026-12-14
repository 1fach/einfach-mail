package calendar

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

const (
	// MaxEventAttendees is the most attendees one event can carry.
	MaxEventAttendees = 500
	// MaxParticipantNameRunes is the longest display name kept for a participant.
	MaxParticipantNameRunes = 256
	// MaxResponseCommentRunes is the longest comment sent with a meeting response.
	MaxResponseCommentRunes = 1000
)

var (
	// ErrInvalidAttendee reports an attendee without a valid address or type.
	ErrInvalidAttendee = errors.New("calendar attendee must have a valid address and type")
	// ErrTooManyAttendees reports an attendee list longer than MaxEventAttendees.
	ErrTooManyAttendees = errors.New("calendar event has more attendees than allowed")
	// ErrInvalidResponseComment reports a response comment that is too long or holds unsafe text.
	ErrInvalidResponseComment = errors.New("meeting response comment must be bounded plain text")
	// ErrResponseCommentRequiresSend reports a comment on a response that is not sent to the organizer.
	ErrResponseCommentRequiresSend = errors.New("a response comment needs the response to be sent to the organizer")
	// ErrInvalidMeetingResponse reports a meeting response with an unknown action.
	ErrInvalidMeetingResponse = errors.New("meeting response must be accept, tentatively accept, or decline")
	// ErrInvalidInvitation reports an invitation without an event, a time, or a version.
	ErrInvalidInvitation = errors.New("meeting invitation must have an event, a time, and a version")
)

// AttendeeType is whether an attendee must come, may come, or is a resource.
type AttendeeType int

const (
	// AttendeeRequired is a required attendee.
	AttendeeRequired AttendeeType = iota + 1
	// AttendeeOptional is an optional attendee.
	AttendeeOptional
	// AttendeeResource is a room or other resource.
	AttendeeResource
)

// ParseAttendeeType parses a Graph attendee type, ignoring case and not trimming.
func ParseAttendeeType(value string) (AttendeeType, bool) {
	for kind := AttendeeRequired; kind <= AttendeeResource; kind++ {
		if strings.EqualFold(value, kind.WireValue()) {
			return kind, true
		}
	}
	return 0, false
}

// Valid reports whether the type is one of the defined values.
func (t AttendeeType) Valid() bool { return t >= AttendeeRequired && t <= AttendeeResource }

// WireValue returns the Graph attendee type, or an empty string for an invalid type.
func (t AttendeeType) WireValue() string {
	switch t {
	case AttendeeRequired:
		return "required"
	case AttendeeOptional:
		return "optional"
	case AttendeeResource:
		return "resource"
	default:
		return ""
	}
}

// ResponseStatus is a participant's answer to a meeting.
type ResponseStatus int

const (
	// ResponseNone is no response and none expected, as for an event without attendees.
	ResponseNone ResponseStatus = iota + 1
	// ResponseOrganizer is the organizer, who needs no response.
	ResponseOrganizer
	// ResponseTentativelyAccepted is a tentative acceptance.
	ResponseTentativelyAccepted
	// ResponseAccepted is an acceptance.
	ResponseAccepted
	// ResponseDeclined is a refusal.
	ResponseDeclined
	// ResponseNotResponded is an invitation nobody has answered yet.
	ResponseNotResponded
)

// ParseResponseStatus parses a Graph response status, ignoring case and not trimming.
func ParseResponseStatus(value string) (ResponseStatus, bool) {
	for status := ResponseNone; status <= ResponseNotResponded; status++ {
		if strings.EqualFold(value, status.WireValue()) {
			return status, true
		}
	}
	return 0, false
}

// Valid reports whether the status is one of the defined values.
func (s ResponseStatus) Valid() bool { return s >= ResponseNone && s <= ResponseNotResponded }

// WireValue returns the Graph response, or an empty string for an invalid status.
func (s ResponseStatus) WireValue() string {
	switch s {
	case ResponseNone:
		return "none"
	case ResponseOrganizer:
		return "organizer"
	case ResponseTentativelyAccepted:
		return "tentativelyAccepted"
	case ResponseAccepted:
		return "accepted"
	case ResponseDeclined:
		return "declined"
	case ResponseNotResponded:
		return "notResponded"
	default:
		return ""
	}
}

// MeetingResponseAction is how the user answers a meeting invitation.
type MeetingResponseAction int

const (
	// MeetingResponseAccept accepts the invitation.
	MeetingResponseAccept MeetingResponseAction = iota + 1
	// MeetingResponseTentativelyAccept accepts the invitation tentatively.
	MeetingResponseTentativelyAccept
	// MeetingResponseDecline declines the invitation.
	MeetingResponseDecline
)

// Valid reports whether the action is one of the defined values.
func (a MeetingResponseAction) Valid() bool {
	return a >= MeetingResponseAccept && a <= MeetingResponseDecline
}

// ActionPath returns the Graph action segment, or an empty string for an invalid action.
func (a MeetingResponseAction) ActionPath() string {
	switch a {
	case MeetingResponseAccept:
		return "accept"
	case MeetingResponseTentativelyAccept:
		return "tentativelyAccept"
	case MeetingResponseDecline:
		return "decline"
	default:
		return ""
	}
}

// ResultStatus returns the response status the user has once the answer is applied.
func (a MeetingResponseAction) ResultStatus() ResponseStatus {
	switch a {
	case MeetingResponseAccept:
		return ResponseAccepted
	case MeetingResponseTentativelyAccept:
		return ResponseTentativelyAccepted
	case MeetingResponseDecline:
		return ResponseDeclined
	default:
		return 0
	}
}

// isUnsafeNameRune reports controls, line and paragraph separators, and the
// bidirectional controls that can reorder surrounding text.
func isUnsafeNameRune(r rune) bool {
	switch {
	case unicode.IsControl(r), r == ' ', r == ' ':
		return true
	case r == '‎' || r == '‏' || r == '؜':
		return true
	case r >= '‪' && r <= '‮', r >= '⁦' && r <= '⁩':
		return true
	default:
		return false
	}
}

// sanitizeParticipantName removes invalid UTF-8, controls and bidirectional
// marks, collapses whitespace, and caps the name at MaxParticipantNameRunes.
func sanitizeParticipantName(name shared.Option[string]) shared.Option[string] {
	raw, ok := name.Get()
	if !ok {
		return name
	}
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case isUnsafeNameRune(r):
			return -1
		default:
			return r
		}
	}, raw)
	cleaned := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(cleaned) > MaxParticipantNameRunes {
		cleaned = string([]rune(cleaned)[:MaxParticipantNameRunes])
		cleaned = strings.TrimSpace(cleaned)
	}
	if cleaned == "" {
		return shared.None[string]()
	}
	return shared.Some(cleaned)
}

// Participant is a person on a meeting, such as its organizer.
type Participant struct {
	address mail.Recipient
	name    shared.Option[string]
}

// NewParticipant creates a participant. The name is sanitized: controls and
// bidirectional marks are removed, whitespace is collapsed, and it is capped
// at MaxParticipantNameRunes.
func NewParticipant(address mail.Recipient, name shared.Option[string]) Participant {
	return Participant{address: address, name: sanitizeParticipantName(name)}
}

// Address returns the participant's mail address.
func (p Participant) Address() mail.Recipient { return p.address }

// Name returns the sanitized display name, or None.
func (p Participant) Name() shared.Option[string] { return p.name }

// IsZero reports whether the participant has no address.
func (p Participant) IsZero() bool { return p.address == mail.Recipient{} }

func (Participant) String() string { return "Participant(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (p Participant) GoString() string { return p.String() }

// Format prints the redacted form for every verb.
func (p Participant) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// Attendee is one invited person or resource on an event.
type Attendee struct {
	address mail.Recipient
	name    shared.Option[string]
	kind    AttendeeType
	status  shared.Option[ResponseStatus]
}

// NewAttendee creates an attendee read from a provider. status is the
// attendee's answer when the provider reported one.
//
// It returns ErrInvalidAttendee for a zero address, an invalid type, or an
// invalid status.
func NewAttendee(
	address mail.Recipient,
	name shared.Option[string],
	kind AttendeeType,
	status shared.Option[ResponseStatus],
) (Attendee, error) {
	if address == (mail.Recipient{}) || !kind.Valid() {
		return Attendee{}, ErrInvalidAttendee
	}
	if value, ok := status.Get(); ok && !value.Valid() {
		return Attendee{}, ErrInvalidAttendee
	}
	return Attendee{address: address, name: sanitizeParticipantName(name), kind: kind, status: status}, nil
}

// NewDraftAttendee creates an attendee the user is adding, who has not answered.
//
// It returns ErrInvalidAttendee for a zero address or an invalid type.
func NewDraftAttendee(address mail.Recipient, name shared.Option[string], kind AttendeeType) (Attendee, error) {
	return NewAttendee(address, name, kind, shared.None[ResponseStatus]())
}

// Address returns the attendee's mail address.
func (a Attendee) Address() mail.Recipient { return a.address }

// Name returns the sanitized display name, or None.
func (a Attendee) Name() shared.Option[string] { return a.name }

// Type returns whether the attendee is required, optional, or a resource.
func (a Attendee) Type() AttendeeType { return a.kind }

// Status returns the attendee's answer when the provider reported one.
func (a Attendee) Status() shared.Option[ResponseStatus] { return a.status }

func (Attendee) String() string { return "Attendee(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (a Attendee) GoString() string { return a.String() }

// Format prints the redacted form for every verb.
func (a Attendee) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, a.String()) }

func (a Attendee) valid() bool {
	if a.address == (mail.Recipient{}) || !a.kind.Valid() {
		return false
	}
	status, ok := a.status.Get()
	return !ok || status.Valid()
}

func (a Attendee) key() string { return strings.ToLower(a.address.Value()) }

// NormalizeAttendees validates a list and drops later duplicates of an
// address, which compare ignoring case. The result is a copy, and nil for an
// empty list.
//
// It returns ErrTooManyAttendees for more than MaxEventAttendees entries
// and ErrInvalidAttendee for an entry that is not valid.
func NormalizeAttendees(in []Attendee) ([]Attendee, error) {
	if len(in) > MaxEventAttendees {
		return nil, ErrTooManyAttendees
	}
	var out []Attendee
	seen := make(map[string]bool, len(in))
	for _, attendee := range in {
		if !attendee.valid() {
			return nil, ErrInvalidAttendee
		}
		if seen[attendee.key()] {
			continue
		}
		seen[attendee.key()] = true
		out = append(out, attendee)
	}
	return out, nil
}

type attendeeKey struct {
	address string
	kind    AttendeeType
}

func attendeeKeys(list []Attendee) map[attendeeKey]int {
	keys := make(map[attendeeKey]int, len(list))
	for _, attendee := range list {
		keys[attendeeKey{address: attendee.key(), kind: attendee.kind}]++
	}
	return keys
}

// AttendeesEqualTarget reports whether two lists invite the same addresses as
// the same types. Order, display names and response statuses do not count.
func AttendeesEqualTarget(a, b []Attendee) bool {
	if len(a) != len(b) {
		return false
	}
	keysA := attendeeKeys(a)
	keysB := attendeeKeys(b)
	if len(keysA) != len(keysB) {
		return false
	}
	for key, count := range keysA {
		if keysB[key] != count {
			return false
		}
	}
	return true
}

// AttendeesMatch reports whether the confirmed attendees carry everything the
// draft asked for. The server may add display names, set response statuses and
// reorder the list, so only the address and type of each attendee count.
func AttendeesMatch(draft, confirmed []Attendee) bool {
	return AttendeesEqualTarget(draft, confirmed)
}

// ResponseComment is the optional note sent to the organizer with a response.
type ResponseComment struct{ value string }

// ParseResponseComment normalizes line breaks to "\n", trims the text and
// accepts it when it is valid UTF-8, holds no control character other than
// newline and tab, no line or paragraph separator, no bidirectional control,
// and is at most MaxResponseCommentRunes long.
//
// It returns ErrInvalidResponseComment otherwise.
func ParseResponseComment(value string) (ResponseComment, error) {
	if !utf8.ValidString(value) {
		return ResponseComment{}, ErrInvalidResponseComment
	}
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > MaxResponseCommentRunes {
		return ResponseComment{}, ErrInvalidResponseComment
	}
	for _, r := range value {
		if r != '\n' && r != '\t' && isUnsafeNameRune(r) {
			return ResponseComment{}, ErrInvalidResponseComment
		}
	}
	return ResponseComment{value: value}, nil
}

// Value returns the normalized comment.
func (c ResponseComment) Value() string { return c.value }

// IsEmpty reports whether there is no comment.
func (c ResponseComment) IsEmpty() bool { return c.value == "" }

func (ResponseComment) String() string { return "ResponseComment(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (c ResponseComment) GoString() string { return c.String() }

// Format prints the redacted form for every verb.
func (c ResponseComment) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// VersionedInvitationInput is the provider values of a meeting invitation.
type VersionedInvitationInput struct {
	View              ViewReference
	EventID           shared.EventID
	IsSeriesMaster    bool
	Subject           shared.Option[string]
	Time              OccurrenceTime
	Organizer         shared.Option[Participant]
	MyResponse        shared.Option[ResponseStatus]
	ResponseRequested bool
	Version           EventVersion
}

// VersionedInvitation is a meeting invitation, or the series master of a
// recurring one, paired with the provider version captured when it was loaded.
type VersionedInvitation struct {
	view              ViewReference
	eventID           shared.EventID
	isSeriesMaster    bool
	subject           shared.Option[string]
	time              OccurrenceTime
	organizer         shared.Option[Participant]
	myResponse        shared.Option[ResponseStatus]
	responseRequested bool
	version           EventVersion
}

// NewVersionedInvitation validates the provider values of an invitation.
//
// It returns ErrInvalidInvitation for an unset time or version.
func NewVersionedInvitation(input VersionedInvitationInput) (VersionedInvitation, error) {
	if input.Time == (OccurrenceTime{}) || input.Version == (EventVersion{}) {
		return VersionedInvitation{}, ErrInvalidInvitation
	}
	return VersionedInvitation{
		view:              input.View,
		eventID:           input.EventID,
		isSeriesMaster:    input.IsSeriesMaster,
		subject:           input.Subject,
		time:              input.Time,
		organizer:         input.Organizer,
		myResponse:        input.MyResponse,
		responseRequested: input.ResponseRequested,
		version:           input.Version,
	}, nil
}

// View returns the account and view that scope the invitation.
func (i VersionedInvitation) View() ViewReference { return i.view }

// EventID returns the provider-issued event identifier.
func (i VersionedInvitation) EventID() shared.EventID { return i.eventID }

// IsSeriesMaster reports whether the invitation is the master of a recurring series.
func (i VersionedInvitation) IsSeriesMaster() bool { return i.isSeriesMaster }

// Subject returns the optional subject.
func (i VersionedInvitation) Subject() shared.Option[string] { return i.subject }

// Time returns the invitation's time range.
func (i VersionedInvitation) Time() OccurrenceTime { return i.time }

// Organizer returns who sent the invitation, when the provider reported it.
func (i VersionedInvitation) Organizer() shared.Option[Participant] { return i.organizer }

// MyResponse returns the user's current answer, when the provider reported one.
func (i VersionedInvitation) MyResponse() shared.Option[ResponseStatus] { return i.myResponse }

// ResponseRequested reports whether the organizer asked for a response.
func (i VersionedInvitation) ResponseRequested() bool { return i.responseRequested }

// Version returns the provider version captured with the invitation.
func (i VersionedInvitation) Version() EventVersion { return i.version }

func (VersionedInvitation) String() string { return "VersionedInvitation(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (i VersionedInvitation) GoString() string { return i.String() }

// Format prints the redacted form for every verb.
func (i VersionedInvitation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, i.String())
}

// MeetingResponseRequest is the user's answer to a versioned invitation.
type MeetingResponseRequest struct {
	invitation   VersionedInvitation
	action       MeetingResponseAction
	sendResponse bool
	comment      ResponseComment
}

// NewMeetingResponseRequest creates an answer. sendResponse says whether the
// organizer is told.
//
// It returns ErrInvalidMeetingResponse for an unknown action, and
// ErrResponseCommentRequiresSend for a comment on a response that is not sent.
func NewMeetingResponseRequest(
	invitation VersionedInvitation,
	action MeetingResponseAction,
	sendResponse bool,
	comment ResponseComment,
) (MeetingResponseRequest, error) {
	if !action.Valid() {
		return MeetingResponseRequest{}, ErrInvalidMeetingResponse
	}
	if !sendResponse && !comment.IsEmpty() {
		return MeetingResponseRequest{}, ErrResponseCommentRequiresSend
	}
	return MeetingResponseRequest{
		invitation: invitation, action: action, sendResponse: sendResponse, comment: comment,
	}, nil
}

// Invitation returns the invitation being answered.
func (r MeetingResponseRequest) Invitation() VersionedInvitation { return r.invitation }

// Action returns the answer.
func (r MeetingResponseRequest) Action() MeetingResponseAction { return r.action }

// SendResponse reports whether the organizer is told.
func (r MeetingResponseRequest) SendResponse() bool { return r.sendResponse }

// Comment returns the optional note for the organizer.
func (r MeetingResponseRequest) Comment() ResponseComment { return r.comment }

func (MeetingResponseRequest) String() string {
	return "MeetingResponseRequest(" + shared.Redacted + ")"
}

// GoString prints the redacted form for %#v.
func (r MeetingResponseRequest) GoString() string { return r.String() }

// Format prints the redacted form for every verb.
func (r MeetingResponseRequest) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, r.String())
}

// meetingFields is the organizer, attendee and response state every occurrence
// and series template carries.
type meetingFields struct {
	isOrganizer       shared.Option[bool]
	organizer         shared.Option[Participant]
	attendees         []Attendee
	myResponse        shared.Option[ResponseStatus]
	responseRequested shared.Option[bool]
	isCancelled       bool
}

// IsOrganizer reports whether the user organizes the event, when known.
func (m meetingFields) IsOrganizer() shared.Option[bool] { return m.isOrganizer }

// Organizer returns who organizes the event, when the provider reported it.
func (m meetingFields) Organizer() shared.Option[Participant] { return m.organizer }

// Attendees returns a copy of the invited attendees.
func (m meetingFields) Attendees() []Attendee { return slices.Clone(m.attendees) }

// HasAttendees reports whether anyone is invited.
func (m meetingFields) HasAttendees() bool { return len(m.attendees) > 0 }

// MyResponse returns the user's answer to the event, when the provider reported one.
func (m meetingFields) MyResponse() shared.Option[ResponseStatus] { return m.myResponse }

// ResponseRequested reports whether the organizer asked for a response, when known.
func (m meetingFields) ResponseRequested() shared.Option[bool] { return m.responseRequested }

// IsCancelled reports whether the organizer cancelled the event.
func (m meetingFields) IsCancelled() bool { return m.isCancelled }

// IsMeetingInvitation reports whether another person organizes the event.
func (m meetingFields) IsMeetingInvitation() bool { return m.isOrganizer == shared.Some(false) }

// CanRespond reports whether the user can answer the event: an invitation
// that is not cancelled.
func (m meetingFields) CanRespond() bool { return m.IsMeetingInvitation() && !m.isCancelled }

// meetingPatch is the organizer, attendee and response part of a sparse
// provider update, shared by occurrences and series templates. An omitted
// attendees list leaves the cached attendees unchanged and an empty one
// clears them.
type meetingPatch struct {
	isOrganizer       optionalValue[bool]
	organizer         optionalValue[Participant]
	attendees         []Attendee
	attendeesSet      bool
	myResponse        optionalValue[ResponseStatus]
	responseRequested optionalValue[bool]
	isCancelled       shared.Option[bool]
}

// SetIsOrganizer sets or clears whether the user organizes the event.
func (p *meetingPatch) SetIsOrganizer(isOrganizer shared.Option[bool]) {
	p.isOrganizer = setOptional(isOrganizer)
}

// SetOrganizer sets or clears the event's organizer.
func (p *meetingPatch) SetOrganizer(organizer shared.Option[Participant]) {
	p.organizer = setOptional(organizer)
}

// SetAttendees replaces the attendees. An empty list clears them.
func (p *meetingPatch) SetAttendees(attendees []Attendee) {
	p.attendees, p.attendeesSet = slices.Clone(attendees), true
}

// SetMyResponse sets or clears the user's answer to the event.
func (p *meetingPatch) SetMyResponse(response shared.Option[ResponseStatus]) {
	p.myResponse = setOptional(response)
}

// SetResponseRequested sets or clears whether the organizer asked for a response.
func (p *meetingPatch) SetResponseRequested(requested shared.Option[bool]) {
	p.responseRequested = setOptional(requested)
}

// SetIsCancelled sets whether the organizer cancelled the event.
func (p *meetingPatch) SetIsCancelled(cancelled bool) { p.isCancelled = shared.Some(cancelled) }

func (p meetingPatch) applyTo(target *meetingFields) {
	p.isOrganizer.applyTo(&target.isOrganizer)
	p.organizer.applyTo(&target.organizer)
	if p.attendeesSet {
		target.attendees = slices.Clone(p.attendees)
	}
	p.myResponse.applyTo(&target.myResponse)
	p.responseRequested.applyTo(&target.responseRequested)
	if cancelled, ok := p.isCancelled.Get(); ok {
		target.isCancelled = cancelled
	}
}

func (p meetingPatch) newFields() meetingFields {
	var fields meetingFields
	p.applyTo(&fields)
	return fields
}

func (p meetingPatch) describe() string {
	return fmt.Sprintf(
		"is_organizer: %v, organizer: %v, attendees_set: %v, my_response: %v, response_requested: %v, is_cancelled: %v",
		p.isOrganizer, p.organizer, p.attendeesSet, p.myResponse, p.responseRequested, p.isCancelled,
	)
}
