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
	// ErrInvalidEventCreationID reports a persisted creation identifier that is not a UUID.
	ErrInvalidEventCreationID = errors.New("calendar creation identifier must be a UUID")
	// ErrInvalidEventTimeZone reports an empty, oversized, or malformed time-zone identifier.
	ErrInvalidEventTimeZone = errors.New("calendar event time zone must be a non-empty identifier")
	// ErrInvalidEventCreation reports a creation whose endpoints fall outside its view.
	ErrInvalidEventCreation = errors.New("calendar event endpoints must fit the selected view")
	// ErrInvalidEventDraft reports a draft with an invalid title or an unordered time or date range.
	ErrInvalidEventDraft = errors.New("calendar event draft must contain a title and an ordered time or date range")
)

const maxTimeZoneIDBytes = 255

// normalizedEventSubject trims the subject and reports false when it is blank
// or contains a control character.
func normalizedEventSubject(raw string) (string, bool) {
	subject := strings.TrimSpace(raw)
	if subject == "" || strings.ContainsFunc(subject, unicode.IsControl) {
		return "", false
	}
	return subject, true
}

// EventCreationID is a stable identifier for one event creation operation.
//
// It stays unchanged while the application recovers the same unresolved
// creation; providers use it in their recovery mechanisms.
type EventCreationID struct{ uuid shared.UUID }

// NewEventCreationID creates a random identifier for a new user-requested operation.
func NewEventCreationID() EventCreationID {
	return EventCreationID{uuid: shared.NewRandomUUID()}
}

// ParseEventCreationID parses a persisted operation identifier.
//
// It returns ErrInvalidEventCreationID when value is not a UUID.
func ParseEventCreationID(value string) (EventCreationID, error) {
	uuid, err := shared.ParseUUID(value)
	if err != nil {
		return EventCreationID{}, ErrInvalidEventCreationID
	}
	return EventCreationID{uuid: uuid}, nil
}

// UUID returns the UUID used by the provider and the encrypted cache.
func (id EventCreationID) UUID() shared.UUID { return id.uuid }

func (id EventCreationID) String() string { return "EventCreationID(" + id.uuid.String() + ")" }

// TimeZoneID is the source time-zone identifier of the local schedule a user entered.
type TimeZoneID struct{ value string }

// NewTimeZoneID validates a time-zone identifier without normalizing it.
//
// It returns ErrInvalidEventTimeZone when value is empty, longer than 255
// bytes, or contains a control or whitespace character.
func NewTimeZoneID(value string) (TimeZoneID, error) {
	malformed := strings.ContainsFunc(value, func(character rune) bool {
		return unicode.IsControl(character) || unicode.Is(unicode.White_Space, character)
	})
	if value == "" || len(value) > maxTimeZoneIDBytes || malformed {
		return TimeZoneID{}, ErrInvalidEventTimeZone
	}
	return TimeZoneID{value: value}, nil
}

// Value returns the identifier exactly as captured for the draft.
func (z TimeZoneID) Value() string { return z.value }

func (TimeZoneID) String() string { return "TimeZoneID(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (z TimeZoneID) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, z.String()) }

// TimedEventInput is the values a user entered for a one-off timed event,
// with the UTC instants the application resolved them to.
type TimedEventInput struct {
	Subject    string
	LocalStart LocalDateTime
	LocalEnd   LocalDateTime
	TimeZone   TimeZoneID
	Start      time.Time
	End        time.Time
}

// EventDraft is a one-off event's source local schedule and resolved range.
//
// The source values keep what the user entered. For a timed event the range
// is the unambiguous UTC instant range sent to the provider and used by the
// cache. For an all-day event it is the date range, which no zone converts.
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

// NewTimedEventDraft creates a valid one-off timed event draft.
//
// It returns ErrInvalidEventDraft for a blank or control-containing subject,
// unordered local values, or a UTC range that is empty, reversed, or not
// expressed with the UTC offset. The subject is trimmed.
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

// allDayTimeZone is the zone an all-day draft names: Graph needs the midnight
// start and end of an all-day event in one zone, and UTC is the zone it
// returns them in.
var allDayTimeZone = TimeZoneID{value: "UTC"}

// NewAllDayEventDraft creates a valid one-off all-day event draft over the
// half-open date range start to endExclusive, so a one-day event ends on the
// next date. Its local values are the midnights of both dates, in UTC.
//
// It returns ErrInvalidEventDraft for a blank or control-containing subject
// or an empty or reversed date range. The subject is trimmed.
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

// Subject returns the trimmed user-entered subject.
func (d EventDraft) Subject() string { return d.subject }

// LocalStart returns the user-entered local start date and time.
func (d EventDraft) LocalStart() LocalDateTime { return d.localStart }

// LocalEnd returns the user-entered local end date and time.
func (d EventDraft) LocalEnd() LocalDateTime { return d.localEnd }

// TimeZone returns the source zone used to resolve the local schedule.
func (d EventDraft) TimeZone() TimeZoneID { return d.timeZone }

// Time returns the resolved UTC timed range, or the all-day date range.
func (d EventDraft) Time() OccurrenceTime { return d.time }

// Reminder returns the requested reminder, unspecified unless WithReminder set it.
func (d EventDraft) Reminder() ReminderSetting { return d.reminder }

// OnlineMeeting returns the requested online meeting, unspecified unless
// WithOnlineMeeting set it.
func (d EventDraft) OnlineMeeting() OnlineMeetingSetting { return d.onlineMeeting }

// WithReminder returns a copy of the draft that requests reminder.
func (d EventDraft) WithReminder(reminder ReminderSetting) EventDraft {
	d.reminder = reminder
	return d
}

// WithOnlineMeeting returns a copy of the draft that requests onlineMeeting.
func (d EventDraft) WithOnlineMeeting(onlineMeeting OnlineMeetingSetting) EventDraft {
	d.onlineMeeting = onlineMeeting
	return d
}

// WithRecurrence returns a copy of the draft that repeats as recurrence.
//
// It returns ErrInvalidRecurrence unless recurrence starts on the draft's
// local start date and fixes the local time in the draft's own zone. An
// all-day draft's zone is UTC.
func (d EventDraft) WithRecurrence(recurrence Recurrence) (EventDraft, error) {
	span := recurrence.Range()
	if recurrence.IsZero() || span.StartDate() != d.localStart.date || span.TimeZone() != d.timeZone.value {
		return EventDraft{}, ErrInvalidRecurrence
	}
	d.recurrence = shared.Some(recurrence)
	return d, nil
}

// WithAttendees returns a copy of the draft that invites attendees. A later
// duplicate address is dropped, ignoring case.
//
// It returns ErrTooManyAttendees or ErrInvalidAttendee for a list that
// NormalizeAttendees rejects.
func (d EventDraft) WithAttendees(attendees []Attendee) (EventDraft, error) {
	normalized, err := NormalizeAttendees(attendees)
	if err != nil {
		return EventDraft{}, err
	}
	d.attendees = normalized
	return d, nil
}

// Attendees returns a copy of the invited attendees.
func (d EventDraft) Attendees() []Attendee { return slices.Clone(d.attendees) }

// Recurrence returns how the draft repeats, or None for a one-off event.
func (d EventDraft) Recurrence() shared.Option[Recurrence] { return d.recurrence }

// IsRecurring reports whether the draft creates a recurring series.
func (d EventDraft) IsRecurring() bool { return d.recurrence.IsSome() }

func (EventDraft) String() string { return "EventDraft(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (d EventDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// EventCreation is a one-off event creation scoped to an account's calendar view.
type EventCreation struct {
	id            EventCreationID
	view          ViewReference
	draft         EventDraft
	legacyPending bool
}

// NewEventCreation creates an operation with a new ID whose endpoints fit view.
//
// It returns ErrInvalidEventCreation when either local endpoint date or
// resolved UTC endpoint falls outside the view.
func NewEventCreation(view ViewReference, draft EventDraft) (EventCreation, error) {
	return RestoreEventCreation(NewEventCreationID(), view, draft)
}

// RestoreEventCreation restores a pending operation after validating its
// endpoints against view. It keeps id so the provider can identify the same
// operation during recovery.
//
// It returns ErrInvalidEventCreation when either local endpoint date or
// resolved UTC endpoint falls outside the view.
func RestoreEventCreation(id EventCreationID, view ViewReference, draft EventDraft) (EventCreation, error) {
	if !draftFitsView(draft, view.viewRange) {
		return EventCreation{}, ErrInvalidEventCreation
	}
	return EventCreation{id: id, view: view, draft: draft}, nil
}

// RestoreLegacyPendingEventCreation restores a pending operation written
// before creations were bounded to the selected view.
//
// Persistence uses it only for markers migrated from the older format. New
// operations must use NewEventCreation or RestoreEventCreation.
func RestoreLegacyPendingEventCreation(id EventCreationID, view ViewReference, draft EventDraft) EventCreation {
	return EventCreation{id: id, view: view, draft: draft, legacyPending: true}
}

// ID returns the stable identifier used to recover this operation.
func (c EventCreation) ID() EventCreationID { return c.id }

// View returns the exact account and week this operation belongs to.
func (c EventCreation) View() ViewReference { return c.view }

// Draft returns the user-entered event draft.
func (c EventCreation) Draft() EventDraft { return c.draft }

// IsLegacyPending reports whether this operation came from the earlier unbounded format.
func (c EventCreation) IsLegacyPending() bool { return c.legacyPending }

func (EventCreation) String() string { return "EventCreation(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (c EventCreation) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// draftFitsView reports whether the draft lies inside the view. A timed draft
// has both local endpoint dates in the view's dates and its UTC range starting
// at or after the view start and ending before the view end. An all-day draft
// has its dates inside the view's dates; its exclusive end may be the view's
// exclusive end.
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

// PendingEventCreation is an event creation retained because its result or
// local cleanup still needs resolution.
type PendingEventCreation struct {
	creation EventCreation
	rejected bool
}

// UnresolvedEventCreation is a request that may have reached the provider, or
// whose accepted event is not cached yet.
func UnresolvedEventCreation(creation EventCreation) PendingEventCreation {
	return PendingEventCreation{creation: creation}
}

// RejectedEventCreation is a request the provider rejected; only local marker cleanup remains.
func RejectedEventCreation(creation EventCreation) PendingEventCreation {
	return PendingEventCreation{creation: creation, rejected: true}
}

// Creation returns the operation retained for resolution.
func (p PendingEventCreation) Creation() EventCreation { return p.creation }

// IsRejected reports whether the provider rejected the request.
func (p PendingEventCreation) IsRejected() bool { return p.rejected }

func (p PendingEventCreation) String() string {
	if p.rejected {
		return fmt.Sprintf("Rejected(%v)", p.creation)
	}
	return fmt.Sprintf("Unresolved(%v)", p.creation)
}

// Format prints the redacted form for every verb.
func (p PendingEventCreation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}
