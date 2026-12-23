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
	MaxEventAttendees       = 500
	MaxParticipantNameRunes = 256
	MaxResponseCommentRunes = 1000
)

var (
	ErrInvalidAttendee             = errors.New("calendar attendee must have a valid address and type")
	ErrTooManyAttendees            = errors.New("calendar event has more attendees than allowed")
	ErrInvalidResponseComment      = errors.New("meeting response comment must be bounded plain text")
	ErrResponseCommentRequiresSend = errors.New("a response comment needs the response to be sent to the organizer")
	ErrInvalidMeetingResponse      = errors.New("meeting response must be accept, tentatively accept, or decline")
	ErrInvalidInvitation           = errors.New("meeting invitation must have an event, a time, and a version")
)

type AttendeeType int

const (
	AttendeeRequired AttendeeType = iota + 1
	AttendeeOptional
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

func (t AttendeeType) Valid() bool { return t >= AttendeeRequired && t <= AttendeeResource }

// WireValue returns the Graph attendee type, or "" for an invalid type.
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

type ResponseStatus int

const (
	// ResponseNone is no response and none expected, as for an event without
	// attendees.
	ResponseNone ResponseStatus = iota + 1
	ResponseOrganizer
	ResponseTentativelyAccepted
	ResponseAccepted
	ResponseDeclined
	ResponseNotResponded
)

// ParseResponseStatus parses a Graph response status, ignoring case and not
// trimming.
func ParseResponseStatus(value string) (ResponseStatus, bool) {
	for status := ResponseNone; status <= ResponseNotResponded; status++ {
		if strings.EqualFold(value, status.WireValue()) {
			return status, true
		}
	}
	return 0, false
}

func (s ResponseStatus) Valid() bool { return s >= ResponseNone && s <= ResponseNotResponded }

// WireValue returns the Graph response, or "" for an invalid status.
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

type MeetingResponseAction int

const (
	MeetingResponseAccept MeetingResponseAction = iota + 1
	MeetingResponseTentativelyAccept
	MeetingResponseDecline
)

func (a MeetingResponseAction) Valid() bool {
	return a >= MeetingResponseAccept && a <= MeetingResponseDecline
}

// ActionPath returns the Graph action segment, or "" for an invalid action.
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

// isUnsafeNameRune reports characters that can break a line or reorder the
// surrounding text.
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

type Participant struct {
	address mail.Recipient
	name    shared.Option[string]
}

// NewParticipant removes controls and bidirectional marks from name, collapses
// whitespace, and caps it at MaxParticipantNameRunes.
func NewParticipant(address mail.Recipient, name shared.Option[string]) Participant {
	return Participant{address: address, name: sanitizeParticipantName(name)}
}

func (p Participant) Address() mail.Recipient { return p.address }

func (p Participant) Name() shared.Option[string] { return p.name }

func (p Participant) IsZero() bool { return p.address == mail.Recipient{} }

func (Participant) String() string { return "Participant(" + shared.Redacted + ")" }

func (p Participant) GoString() string { return p.String() }

func (p Participant) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

type Attendee struct {
	address mail.Recipient
	name    shared.Option[string]
	kind    AttendeeType
	status  shared.Option[ResponseStatus]
}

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

func NewDraftAttendee(address mail.Recipient, name shared.Option[string], kind AttendeeType) (Attendee, error) {
	return NewAttendee(address, name, kind, shared.None[ResponseStatus]())
}

func (a Attendee) Address() mail.Recipient { return a.address }

func (a Attendee) Name() shared.Option[string] { return a.name }

func (a Attendee) Type() AttendeeType { return a.kind }

func (a Attendee) Status() shared.Option[ResponseStatus] { return a.status }

func (Attendee) String() string { return "Attendee(" + shared.Redacted + ")" }

func (a Attendee) GoString() string { return a.String() }

func (a Attendee) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, a.String()) }

func (a Attendee) valid() bool {
	if a.address == (mail.Recipient{}) || !a.kind.Valid() {
		return false
	}
	status, ok := a.status.Get()
	return !ok || status.Valid()
}

func (a Attendee) key() string { return strings.ToLower(a.address.Value()) }

// NormalizeAttendees drops later duplicates of an address, ignoring case. It
// returns a copy, nil for an empty list. It returns ErrTooManyAttendees for more
// than MaxEventAttendees entries and ErrInvalidAttendee for an invalid entry.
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
// the same types. Order, display names, and response statuses do not count.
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

// AttendeesMatch compares only addresses and types, because the server may add
// display names, set response statuses, and reorder the list.
func AttendeesMatch(draft, confirmed []Attendee) bool {
	return AttendeesEqualTarget(draft, confirmed)
}

type ResponseComment struct{ value string }

// ParseResponseComment turns line breaks into "\n" and trims the text. It
// returns ErrInvalidResponseComment for invalid UTF-8, a control character other
// than newline and tab, a line or paragraph separator, a bidirectional control,
// or more than MaxResponseCommentRunes.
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

func (c ResponseComment) Value() string { return c.value }

func (c ResponseComment) IsEmpty() bool { return c.value == "" }

func (ResponseComment) String() string { return "ResponseComment(" + shared.Redacted + ")" }

func (c ResponseComment) GoString() string { return c.String() }

func (c ResponseComment) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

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
// recurring one, at the provider version it was loaded at.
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

func (i VersionedInvitation) View() ViewReference { return i.view }

func (i VersionedInvitation) EventID() shared.EventID { return i.eventID }

func (i VersionedInvitation) IsSeriesMaster() bool { return i.isSeriesMaster }

func (i VersionedInvitation) Subject() shared.Option[string] { return i.subject }

func (i VersionedInvitation) Time() OccurrenceTime { return i.time }

func (i VersionedInvitation) Organizer() shared.Option[Participant] { return i.organizer }

func (i VersionedInvitation) MyResponse() shared.Option[ResponseStatus] { return i.myResponse }

func (i VersionedInvitation) ResponseRequested() bool { return i.responseRequested }

func (i VersionedInvitation) Version() EventVersion { return i.version }

func (VersionedInvitation) String() string { return "VersionedInvitation(" + shared.Redacted + ")" }

func (i VersionedInvitation) GoString() string { return i.String() }

func (i VersionedInvitation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, i.String())
}

type MeetingResponseRequest struct {
	invitation   VersionedInvitation
	action       MeetingResponseAction
	sendResponse bool
	comment      ResponseComment
}

// NewMeetingResponseRequest tells the organizer only when sendResponse is set,
// so a comment without it returns ErrResponseCommentRequiresSend.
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

func (r MeetingResponseRequest) Invitation() VersionedInvitation { return r.invitation }

func (r MeetingResponseRequest) Action() MeetingResponseAction { return r.action }

func (r MeetingResponseRequest) SendResponse() bool { return r.sendResponse }

func (r MeetingResponseRequest) Comment() ResponseComment { return r.comment }

func (MeetingResponseRequest) String() string {
	return "MeetingResponseRequest(" + shared.Redacted + ")"
}

func (r MeetingResponseRequest) GoString() string { return r.String() }

func (r MeetingResponseRequest) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, r.String())
}

type meetingFields struct {
	isOrganizer       shared.Option[bool]
	organizer         shared.Option[Participant]
	attendees         []Attendee
	myResponse        shared.Option[ResponseStatus]
	responseRequested shared.Option[bool]
	isCancelled       bool
}

func (m meetingFields) IsOrganizer() shared.Option[bool] { return m.isOrganizer }

func (m meetingFields) Organizer() shared.Option[Participant] { return m.organizer }

func (m meetingFields) Attendees() []Attendee { return slices.Clone(m.attendees) }

func (m meetingFields) HasAttendees() bool { return len(m.attendees) > 0 }

func (m meetingFields) MyResponse() shared.Option[ResponseStatus] { return m.myResponse }

func (m meetingFields) ResponseRequested() shared.Option[bool] { return m.responseRequested }

func (m meetingFields) IsCancelled() bool { return m.isCancelled }

func (m meetingFields) IsMeetingInvitation() bool { return m.isOrganizer == shared.Some(false) }

func (m meetingFields) CanRespond() bool { return m.IsMeetingInvitation() && !m.isCancelled }

// meetingPatch is the meeting part of a sparse provider update. An omitted
// attendee list leaves the cached attendees unchanged, and an empty one clears
// them.
type meetingPatch struct {
	isOrganizer       optionalValue[bool]
	organizer         optionalValue[Participant]
	attendees         []Attendee
	attendeesSet      bool
	myResponse        optionalValue[ResponseStatus]
	responseRequested optionalValue[bool]
	isCancelled       shared.Option[bool]
}

func (p *meetingPatch) SetIsOrganizer(isOrganizer shared.Option[bool]) {
	p.isOrganizer = setOptional(isOrganizer)
}

func (p *meetingPatch) SetOrganizer(organizer shared.Option[Participant]) {
	p.organizer = setOptional(organizer)
}

func (p *meetingPatch) SetAttendees(attendees []Attendee) {
	p.attendees, p.attendeesSet = slices.Clone(attendees), true
}

func (p *meetingPatch) SetMyResponse(response shared.Option[ResponseStatus]) {
	p.myResponse = setOptional(response)
}

func (p *meetingPatch) SetResponseRequested(requested shared.Option[bool]) {
	p.responseRequested = setOptional(requested)
}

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
