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
	ErrInvalidEventCreationID = errors.New("calendar creation identifier must be a UUID")
	ErrInvalidEventTimeZone   = errors.New("calendar event time zone must be a non-empty identifier")
	ErrInvalidEventCreation   = errors.New("calendar event endpoints must fit the selected view")
	ErrInvalidEventDraft      = errors.New("calendar event draft must contain a title and an ordered time or date range")
)

const maxTimeZoneIDBytes = 255

func normalizedEventSubject(raw string) (string, bool) {
	subject := strings.TrimSpace(raw)
	if subject == "" || strings.ContainsFunc(subject, unicode.IsControl) {
		return "", false
	}
	return subject, true
}

// EventCreationID identifies one event creation. It stays unchanged while the
// application recovers the same unresolved creation, and providers use it to
// recover.
type EventCreationID struct{ uuid shared.UUID }

func NewEventCreationID() EventCreationID {
	return EventCreationID{uuid: shared.NewRandomUUID()}
}

func ParseEventCreationID(value string) (EventCreationID, error) {
	uuid, err := shared.ParseUUID(value)
	if err != nil {
		return EventCreationID{}, ErrInvalidEventCreationID
	}
	return EventCreationID{uuid: uuid}, nil
}

func (id EventCreationID) UUID() shared.UUID { return id.uuid }

func (id EventCreationID) String() string { return "EventCreationID(" + id.uuid.String() + ")" }

// TimeZoneID is the zone of the local schedule a user entered.
type TimeZoneID struct{ value string }

// NewTimeZoneID validates value without normalizing it.
func NewTimeZoneID(value string) (TimeZoneID, error) {
	malformed := strings.ContainsFunc(value, func(character rune) bool {
		return unicode.IsControl(character) || unicode.Is(unicode.White_Space, character)
	})
	if value == "" || len(value) > maxTimeZoneIDBytes || malformed {
		return TimeZoneID{}, ErrInvalidEventTimeZone
	}
	return TimeZoneID{value: value}, nil
}

func (z TimeZoneID) Value() string { return z.value }

func (TimeZoneID) String() string { return "TimeZoneID(" + shared.Redacted + ")" }

func (z TimeZoneID) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, z.String()) }

// TimedEventInput holds what a user entered for a one-off timed event, with the
// UTC instants the application resolved.
type TimedEventInput struct {
	Subject    string
	LocalStart LocalDateTime
	LocalEnd   LocalDateTime
	TimeZone   TimeZoneID
	Start      time.Time
	End        time.Time
}

// EventDraft is a one-off event's local schedule and resolved range.
//
// The source values keep what the user entered. A timed event's range is the
// unambiguous UTC instants sent to the provider and used by the cache. An
// all-day event's range is dates, which no zone converts.
type EventDraft struct {
	subject              string
	localStart, localEnd LocalDateTime
	timeZone             TimeZoneID
	time                 OccurrenceTime
	reminder             ReminderSetting
	onlineMeeting        OnlineMeetingSetting
	recurrence           shared.Option[Recurrence]
	attendees            []Attendee
}

// NewTimedEventDraft trims the subject. It returns ErrInvalidEventDraft for a
// blank subject or one with control characters, for unordered local values, and
// for a UTC range that is empty, reversed, or not in UTC.
func NewTimedEventDraft(input TimedEventInput) (EventDraft, error) {
	subject, ok := normalizedEventSubject(input.Subject)
	if !ok || input.LocalStart.Compare(input.LocalEnd) >= 0 {
		return EventDraft{}, ErrInvalidEventDraft
	}
	occurrenceTime, err := NewTimedOccurrence(input.Start, input.End)
	if err != nil {
		return EventDraft{}, ErrInvalidEventDraft
	}
	return EventDraft{
		subject:    subject,
		localStart: input.LocalStart,
		localEnd:   input.LocalEnd,
		timeZone:   input.TimeZone,
		time:       occurrenceTime,
	}, nil
}

// allDayTimeZone is UTC because Graph needs the midnight start and end of an
// all-day event in one zone, and UTC is the zone it returns them in.
var allDayTimeZone = TimeZoneID{value: "UTC"}

// NewAllDayEventDraft covers the half-open date range start to endExclusive, so
// a one-day event ends on the next date. Its local values are the UTC midnights
// of both dates.
//
// It trims the subject. It returns ErrInvalidEventDraft for a blank subject or
// one with control characters, and for an empty or reversed date range.
func NewAllDayEventDraft(subject string, start, endExclusive Date) (EventDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return EventDraft{}, ErrInvalidEventDraft
	}
	occurrenceTime, err := NewAllDayOccurrence(start, endExclusive)
	if err != nil {
		return EventDraft{}, ErrInvalidEventDraft
	}
	return EventDraft{
		subject:    normalized,
		localStart: LocalDateTime{date: start},
		localEnd:   LocalDateTime{date: endExclusive},
		timeZone:   allDayTimeZone,
		time:       occurrenceTime,
	}, nil
}

func (d EventDraft) Subject() string { return d.subject }

func (d EventDraft) LocalStart() LocalDateTime { return d.localStart }

func (d EventDraft) LocalEnd() LocalDateTime { return d.localEnd }

func (d EventDraft) TimeZone() TimeZoneID { return d.timeZone }

func (d EventDraft) Time() OccurrenceTime { return d.time }

func (d EventDraft) Reminder() ReminderSetting { return d.reminder }

func (d EventDraft) OnlineMeeting() OnlineMeetingSetting { return d.onlineMeeting }

func (d EventDraft) WithReminder(reminder ReminderSetting) EventDraft {
	d.reminder = reminder
	return d
}

func (d EventDraft) WithOnlineMeeting(onlineMeeting OnlineMeetingSetting) EventDraft {
	d.onlineMeeting = onlineMeeting
	return d
}

// WithRecurrence returns ErrInvalidRecurrence unless recurrence starts on the
// draft's local start date and fixes the local time in the draft's own zone. An
// all-day draft's zone is UTC.
func (d EventDraft) WithRecurrence(recurrence Recurrence) (EventDraft, error) {
	span := recurrence.Range()
	if recurrence.IsZero() || span.StartDate() != d.localStart.date || span.TimeZone() != d.timeZone.value {
		return EventDraft{}, ErrInvalidRecurrence
	}
	d.recurrence = shared.Some(recurrence)
	return d, nil
}

// WithAttendees drops a later duplicate address, ignoring case. It returns
// ErrTooManyAttendees or ErrInvalidAttendee for a list NormalizeAttendees
// rejects.
func (d EventDraft) WithAttendees(attendees []Attendee) (EventDraft, error) {
	normalized, err := NormalizeAttendees(attendees)
	if err != nil {
		return EventDraft{}, err
	}
	d.attendees = normalized
	return d, nil
}

func (d EventDraft) Attendees() []Attendee { return slices.Clone(d.attendees) }

func (d EventDraft) Recurrence() shared.Option[Recurrence] { return d.recurrence }

func (d EventDraft) IsRecurring() bool { return d.recurrence.IsSome() }

func (EventDraft) String() string { return "EventDraft(" + shared.Redacted + ")" }

func (d EventDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

type EventCreation struct {
	id            EventCreationID
	view          ViewReference
	draft         EventDraft
	legacyPending bool
}

// NewEventCreation returns ErrInvalidEventCreation when a local endpoint date or
// a resolved UTC endpoint falls outside view.
func NewEventCreation(view ViewReference, draft EventDraft) (EventCreation, error) {
	return RestoreEventCreation(NewEventCreationID(), view, draft)
}

// RestoreEventCreation restores a pending operation with the same checks as
// NewEventCreation. It keeps id so the provider can identify the operation
// during recovery.
func RestoreEventCreation(id EventCreationID, view ViewReference, draft EventDraft) (EventCreation, error) {
	if !draftFitsView(draft, view.viewRange) {
		return EventCreation{}, ErrInvalidEventCreation
	}
	return EventCreation{id: id, view: view, draft: draft}, nil
}

// RestoreLegacyPendingEventCreation restores a marker migrated from the older
// format, which was not bounded to a view. Only persistence may use it.
func RestoreLegacyPendingEventCreation(id EventCreationID, view ViewReference, draft EventDraft) EventCreation {
	return EventCreation{id: id, view: view, draft: draft, legacyPending: true}
}

func (c EventCreation) ID() EventCreationID { return c.id }

func (c EventCreation) View() ViewReference { return c.view }

func (c EventCreation) Draft() EventDraft { return c.draft }

func (c EventCreation) IsLegacyPending() bool { return c.legacyPending }

func (EventCreation) String() string { return "EventCreation(" + shared.Redacted + ")" }

func (c EventCreation) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// draftFitsView lets an all-day draft's exclusive end equal the view's exclusive
// end. A timed draft must end before the view end.
func draftFitsView(draft EventDraft, viewRange ViewRange) bool {
	if startDate, endExclusive, allDay := draft.time.AllDay(); allDay {
		return viewRange.startDate.Compare(startDate) <= 0 && endExclusive.Compare(viewRange.endDateExclusive) <= 0
	}
	dateFits := func(date Date) bool {
		return viewRange.startDate.Compare(date) <= 0 && date.Compare(viewRange.endDateExclusive) < 0
	}
	start, end, _ := draft.time.Timed()
	return dateFits(draft.localStart.date) &&
		dateFits(draft.localEnd.date) &&
		!start.Before(viewRange.start) &&
		end.Before(viewRange.end)
}

// PendingEventCreation is a creation whose result or local cleanup still needs
// resolution.
type PendingEventCreation struct {
	creation EventCreation
	rejected bool
}

// UnresolvedEventCreation is a request that may have reached the provider, or
// whose accepted event is not cached yet.
func UnresolvedEventCreation(creation EventCreation) PendingEventCreation {
	return PendingEventCreation{creation: creation}
}

// RejectedEventCreation needs only local marker cleanup.
func RejectedEventCreation(creation EventCreation) PendingEventCreation {
	return PendingEventCreation{creation: creation, rejected: true}
}

func (p PendingEventCreation) Creation() EventCreation { return p.creation }

func (p PendingEventCreation) IsRejected() bool { return p.rejected }

func (p PendingEventCreation) String() string {
	if p.rejected {
		return fmt.Sprintf("Rejected(%v)", p.creation)
	}
	return fmt.Sprintf("Unresolved(%v)", p.creation)
}

func (p PendingEventCreation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}
