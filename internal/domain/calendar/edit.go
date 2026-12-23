package calendar

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

var (
	ErrInvalidEventVersion     = errors.New("calendar event version must be bounded and control-free")
	ErrInvalidEventUpdateDraft = errors.New("calendar event update must contain a title and an ordered UTC or date range")
	ErrNoEventChanges          = errors.New("calendar event update must change at least one value")
)

const maxEventVersionBytes = 4096

// EventVersion is the opaque provider version captured when an event was loaded.
type EventVersion struct{ value string }

// NewEventVersion does not normalize value. It returns ErrInvalidEventVersion
// for an empty value, one over 4,096 bytes, or one with a control character.
func NewEventVersion(value string) (EventVersion, error) {
	if value == "" || len(value) > maxEventVersionBytes || strings.ContainsFunc(value, unicode.IsControl) {
		return EventVersion{}, ErrInvalidEventVersion
	}
	return EventVersion{value: value}, nil
}

func (v EventVersion) Value() string { return v.value }

func (EventVersion) String() string { return "EventVersion(" + shared.Redacted + ")" }

func (v EventVersion) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, v.String()) }

type VersionedEvent struct {
	occurrence Occurrence
	version    EventVersion
}

func NewVersionedEvent(occurrence Occurrence, version EventVersion) VersionedEvent {
	return VersionedEvent{occurrence: occurrence, version: version}
}

func (e VersionedEvent) Occurrence() Occurrence { return e.occurrence }

func (e VersionedEvent) Version() EventVersion { return e.version }

func (VersionedEvent) String() string { return "VersionedEvent(" + shared.Redacted + ")" }

func (e VersionedEvent) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, e.String()) }

type EventUpdateDraft struct {
	subject       string
	time          OccurrenceTime
	reminder      ReminderSetting
	onlineMeeting OnlineMeetingSetting
	// attendeesSpecified separates "leave the attendees alone" from "invite
	// exactly these attendees", which may be none.
	attendeesSpecified bool
	attendees          []Attendee
}

// NewTimedEventUpdateDraft trims subject. The range must be ordered, with UTC
// endpoints.
func NewTimedEventUpdateDraft(subject string, start, end time.Time) (EventUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	occurrenceTime, err := NewTimedOccurrence(start, end)
	if err != nil {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	return EventUpdateDraft{subject: normalized, time: occurrenceTime}, nil
}

// NewAllDayEventUpdateDraft trims subject and covers the half-open date range
// start to endExclusive.
func NewAllDayEventUpdateDraft(subject string, start, endExclusive Date) (EventUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	occurrenceTime, err := NewAllDayOccurrence(start, endExclusive)
	if err != nil {
		return EventUpdateDraft{}, ErrInvalidEventUpdateDraft
	}
	return EventUpdateDraft{subject: normalized, time: occurrenceTime}, nil
}

func (d EventUpdateDraft) Subject() string { return d.subject }

func (d EventUpdateDraft) Time() OccurrenceTime { return d.time }

func (d EventUpdateDraft) Reminder() ReminderSetting { return d.reminder }

func (d EventUpdateDraft) OnlineMeeting() OnlineMeetingSetting { return d.onlineMeeting }

func (d EventUpdateDraft) WithReminder(reminder ReminderSetting) EventUpdateDraft {
	d.reminder = reminder
	return d
}

func (d EventUpdateDraft) WithOnlineMeeting(onlineMeeting OnlineMeetingSetting) EventUpdateDraft {
	d.onlineMeeting = onlineMeeting
	return d
}

// WithAttendees asks for exactly these attendees. Without it, an update leaves
// the attendees unchanged.
func (d EventUpdateDraft) WithAttendees(attendees []Attendee) (EventUpdateDraft, error) {
	normalized, err := NormalizeAttendees(attendees)
	if err != nil {
		return EventUpdateDraft{}, err
	}
	d.attendeesSpecified, d.attendees = true, normalized
	return d, nil
}

func (d EventUpdateDraft) AttendeesSpecified() bool { return d.attendeesSpecified }

func (d EventUpdateDraft) Attendees() []Attendee { return slices.Clone(d.attendees) }

func (d EventUpdateDraft) matches(occurrence Occurrence) bool {
	return d.matchesExceptOnlineMeeting(occurrence) && d.onlineMeeting.Matches(occurrence.onlineMeeting)
}

func (d EventUpdateDraft) matchesExceptOnlineMeeting(occurrence Occurrence) bool {
	return occurrence.subject == shared.Some(d.subject) &&
		occurrence.time.Equal(d.time) &&
		d.reminder.Matches(occurrence.reminder) &&
		(!d.attendeesSpecified || AttendeesMatch(d.attendees, occurrence.attendees))
}

func (EventUpdateDraft) String() string { return "EventUpdateDraft(" + shared.Redacted + ")" }

func (d EventUpdateDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

type EventUpdate struct {
	source VersionedEvent
	draft  EventUpdateDraft
}

// NewEventUpdate returns ErrNoEventChanges when the requested values equal the
// captured event.
func NewEventUpdate(source VersionedEvent, draft EventUpdateDraft) (EventUpdate, error) {
	if draft.matches(source.occurrence) {
		return EventUpdate{}, ErrNoEventChanges
	}
	return EventUpdate{source: source, draft: draft}, nil
}

func (u EventUpdate) Source() VersionedEvent { return u.source }

func (u EventUpdate) Draft() EventUpdateDraft { return u.draft }

// ChangesAttendees reports whether the update changes who is invited, which
// sends invitations or updates.
func (u EventUpdate) ChangesAttendees() bool {
	return u.draft.attendeesSpecified && !AttendeesEqualTarget(u.source.occurrence.attendees, u.draft.attendees)
}

// Confirms reports whether event is the captured event, in the same account and
// view, with everything the update requested.
func (u EventUpdate) Confirms(event Occurrence) bool {
	return u.isCapturedEvent(event) && u.draft.matches(event)
}

// ConfirmsWithoutOnlineMeeting is like Confirms, but for an event without the
// requested online meeting. The server may decline to add one, for example by
// organization policy, without failing the write.
func (u EventUpdate) ConfirmsWithoutOnlineMeeting(event Occurrence) bool {
	return u.isCapturedEvent(event) &&
		u.draft.matchesExceptOnlineMeeting(event) &&
		u.draft.onlineMeeting.Kind() == OnlineMeetingOn &&
		!event.onlineMeeting
}

func (u EventUpdate) isCapturedEvent(event Occurrence) bool {
	captured := u.source.occurrence
	return event.reference.Equal(captured.reference) && event.id == captured.id
}

func (EventUpdate) String() string { return "EventUpdate(" + shared.Redacted + ")" }

func (u EventUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }
