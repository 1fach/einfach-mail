package calendar

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"einfach-mail/internal/domain/shared"
)

var (
	ErrInvalidSeriesMaster            = errors.New("calendar series master must have a title, a time, and a recurrence")
	ErrInvalidSeriesMasterUpdateDraft = errors.New(
		"calendar series update must contain a title, an ordered range, and a recurrence that matches it")
)

type SeriesMasterInput struct {
	Reference             ViewReference
	ID                    shared.EventID
	Subject               string
	Time                  OccurrenceTime
	OriginalStartTimeZone shared.Option[string]
	OriginalEndTimeZone   shared.Option[string]
	Recurrence            Recurrence
	Reminder              shared.Option[Reminder]
	OnlineMeeting         bool
	OnlineMeetingProvider shared.Option[OnlineMeetingProvider]
	Attendees             []Attendee
}

// SeriesMaster is the editable record of a recurring series: the schedule of its
// first occurrence, its recurrence, and the values every occurrence inherits. It
// is never shown as an occurrence.
type SeriesMaster struct {
	reference             ViewReference
	id                    shared.EventID
	subject               string
	time                  OccurrenceTime
	originalStartTimeZone shared.Option[string]
	originalEndTimeZone   shared.Option[string]
	recurrence            Recurrence
	reminder              shared.Option[Reminder]
	onlineMeeting         bool
	onlineMeetingProvider shared.Option[OnlineMeetingProvider]
	attendees             []Attendee
}

func NewSeriesMaster(input SeriesMasterInput) (SeriesMaster, error) {
	subject, ok := normalizedEventSubject(input.Subject)
	attendees, attendeesErr := NormalizeAttendees(input.Attendees)
	if !ok || attendeesErr != nil || input.Time == (OccurrenceTime{}) || input.Recurrence.IsZero() {
		return SeriesMaster{}, ErrInvalidSeriesMaster
	}
	return SeriesMaster{
		reference:             input.Reference,
		id:                    input.ID,
		subject:               subject,
		time:                  input.Time,
		originalStartTimeZone: input.OriginalStartTimeZone,
		originalEndTimeZone:   input.OriginalEndTimeZone,
		recurrence:            input.Recurrence,
		reminder:              input.Reminder,
		onlineMeeting:         input.OnlineMeeting,
		onlineMeetingProvider: input.OnlineMeetingProvider,
		attendees:             attendees,
	}, nil
}

func (m SeriesMaster) Reference() ViewReference { return m.reference }

func (m SeriesMaster) ID() shared.EventID { return m.id }

func (m SeriesMaster) Subject() string { return m.subject }

func (m SeriesMaster) Time() OccurrenceTime { return m.time }

func (m SeriesMaster) OriginalStartTimeZone() shared.Option[string] { return m.originalStartTimeZone }

func (m SeriesMaster) OriginalEndTimeZone() shared.Option[string] { return m.originalEndTimeZone }

func (m SeriesMaster) Recurrence() Recurrence { return m.recurrence }

func (m SeriesMaster) Reminder() shared.Option[Reminder] { return m.reminder }

func (m SeriesMaster) IsOnlineMeeting() bool { return m.onlineMeeting }

func (m SeriesMaster) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return m.onlineMeetingProvider
}

func (m SeriesMaster) Attendees() []Attendee { return slices.Clone(m.attendees) }

func (SeriesMaster) String() string { return "SeriesMaster(" + shared.Redacted + ")" }

func (m SeriesMaster) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }

type VersionedSeriesMaster struct {
	master  SeriesMaster
	version EventVersion
}

func NewVersionedSeriesMaster(master SeriesMaster, version EventVersion) VersionedSeriesMaster {
	return VersionedSeriesMaster{master: master, version: version}
}

func (v VersionedSeriesMaster) Master() SeriesMaster { return v.master }

func (v VersionedSeriesMaster) Version() EventVersion { return v.version }

func (VersionedSeriesMaster) String() string { return "VersionedSeriesMaster(" + shared.Redacted + ")" }

func (v VersionedSeriesMaster) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, v.String())
}

// TimedSeriesMasterUpdateInput holds what a user entered for the series' first
// occurrence, with the UTC instants the application resolved.
type TimedSeriesMasterUpdateInput struct {
	Subject    string
	LocalStart LocalDateTime
	LocalEnd   LocalDateTime
	TimeZone   string
	Start      time.Time
	End        time.Time
	Recurrence Recurrence
}

// SeriesMasterUpdateDraft is what is submitted for a series update.
//
// A schedule draft keeps the local wall-clock values and their zone, so the
// provider can keep the series' local time across daylight saving changes. A
// template draft keeps the source's schedule untouched.
type SeriesMasterUpdateDraft struct {
	subject              string
	time                 OccurrenceTime
	localStart, localEnd LocalDateTime
	timeZone             string
	recurrence           Recurrence
	reminder             ReminderSetting
	onlineMeeting        OnlineMeetingSetting
	// attendeesSpecified separates "leave the attendees alone" from "invite
	// exactly these attendees", which may be none.
	attendeesSpecified bool
	attendees          []Attendee
}

// NewTimedSeriesMasterUpdateDraft requires a recurrence that starts on the local
// start date in input.TimeZone.
func NewTimedSeriesMasterUpdateDraft(input TimedSeriesMasterUpdateInput) (SeriesMasterUpdateDraft, error) {
	subject, ok := normalizedEventSubject(input.Subject)
	occurrenceTime, err := NewTimedOccurrence(input.Start, input.End)
	span := input.Recurrence.Range()
	if !ok || err != nil || input.LocalStart.Compare(input.LocalEnd) >= 0 || input.Recurrence.IsZero() ||
		span.StartDate() != input.LocalStart.date || span.TimeZone() != input.TimeZone ||
		!validRecurrenceTimeZone(input.TimeZone) || input.TimeZone == "Local" {
		return SeriesMasterUpdateDraft{}, ErrInvalidSeriesMasterUpdateDraft
	}
	return SeriesMasterUpdateDraft{
		subject:    subject,
		time:       occurrenceTime,
		localStart: input.LocalStart,
		localEnd:   input.LocalEnd,
		timeZone:   input.TimeZone,
		recurrence: input.Recurrence,
	}, nil
}

// NewAllDaySeriesMasterUpdateDraft covers the half-open date range start to
// endExclusive. The recurrence must start on start, in UTC.
func NewAllDaySeriesMasterUpdateDraft(
	subject string,
	start, endExclusive Date,
	recurrence Recurrence,
) (SeriesMasterUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	occurrenceTime, err := NewAllDayOccurrence(start, endExclusive)
	span := recurrence.Range()
	if !ok || err != nil || recurrence.IsZero() || span.StartDate() != start || span.TimeZone() != allDayTimeZone.value {
		return SeriesMasterUpdateDraft{}, ErrInvalidSeriesMasterUpdateDraft
	}
	return SeriesMasterUpdateDraft{
		subject:    normalized,
		time:       occurrenceTime,
		localStart: LocalDateTime{date: start},
		localEnd:   LocalDateTime{date: endExclusive},
		timeZone:   allDayTimeZone.value,
		recurrence: recurrence,
	}, nil
}

// NewSeriesMasterTemplateUpdateDraft changes only the subject and optional
// details. It keeps the source's schedule and recurrence as the server holds
// them.
func NewSeriesMasterTemplateUpdateDraft(source SeriesMaster, subject string) (SeriesMasterUpdateDraft, error) {
	normalized, ok := normalizedEventSubject(subject)
	if !ok {
		return SeriesMasterUpdateDraft{}, ErrInvalidSeriesMasterUpdateDraft
	}
	return SeriesMasterUpdateDraft{
		subject:    normalized,
		time:       source.time,
		timeZone:   source.recurrence.span.timeZone,
		recurrence: source.recurrence,
	}, nil
}

func (d SeriesMasterUpdateDraft) Subject() string { return d.subject }

func (d SeriesMasterUpdateDraft) Time() OccurrenceTime { return d.time }

// LocalStart and LocalEnd are set only on a schedule draft.
func (d SeriesMasterUpdateDraft) LocalStart() LocalDateTime { return d.localStart }

func (d SeriesMasterUpdateDraft) LocalEnd() LocalDateTime { return d.localEnd }

func (d SeriesMasterUpdateDraft) TimeZone() string { return d.timeZone }

func (d SeriesMasterUpdateDraft) Recurrence() Recurrence { return d.recurrence }

func (d SeriesMasterUpdateDraft) Reminder() ReminderSetting { return d.reminder }

func (d SeriesMasterUpdateDraft) OnlineMeeting() OnlineMeetingSetting { return d.onlineMeeting }

func (d SeriesMasterUpdateDraft) WithReminder(reminder ReminderSetting) SeriesMasterUpdateDraft {
	d.reminder = reminder
	return d
}

func (d SeriesMasterUpdateDraft) WithOnlineMeeting(onlineMeeting OnlineMeetingSetting) SeriesMasterUpdateDraft {
	d.onlineMeeting = onlineMeeting
	return d
}

// WithAttendees asks for exactly these attendees. Without it, an update leaves
// the attendees unchanged.
func (d SeriesMasterUpdateDraft) WithAttendees(attendees []Attendee) (SeriesMasterUpdateDraft, error) {
	normalized, err := NormalizeAttendees(attendees)
	if err != nil {
		return SeriesMasterUpdateDraft{}, err
	}
	d.attendeesSpecified, d.attendees = true, normalized
	return d, nil
}

func (d SeriesMasterUpdateDraft) AttendeesSpecified() bool { return d.attendeesSpecified }

func (d SeriesMasterUpdateDraft) Attendees() []Attendee { return slices.Clone(d.attendees) }

// matches reports whether master holds the draft's values. sameRecurrence is
// exact for change detection and zone-tolerant for confirming a provider's
// reply.
func (d SeriesMasterUpdateDraft) matches(master SeriesMaster, sameRecurrence func(a, b Recurrence) bool) bool {
	return d.matchesExceptOnlineMeeting(master, sameRecurrence) && d.onlineMeeting.Matches(master.onlineMeeting)
}

func (d SeriesMasterUpdateDraft) matchesExceptOnlineMeeting(
	master SeriesMaster,
	sameRecurrence func(a, b Recurrence) bool,
) bool {
	return master.subject == d.subject &&
		master.time.Equal(d.time) &&
		sameRecurrence(master.recurrence, d.recurrence) &&
		d.reminder.Matches(master.reminder) &&
		(!d.attendeesSpecified || AttendeesMatch(d.attendees, master.attendees))
}

func (SeriesMasterUpdateDraft) String() string {
	return "SeriesMasterUpdateDraft(" + shared.Redacted + ")"
}

func (d SeriesMasterUpdateDraft) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, d.String())
}

type SeriesMasterUpdate struct {
	source VersionedSeriesMaster
	draft  SeriesMasterUpdateDraft
}

// NewSeriesMasterUpdate returns ErrNoEventChanges when the requested values
// equal the captured master.
func NewSeriesMasterUpdate(source VersionedSeriesMaster, draft SeriesMasterUpdateDraft) (SeriesMasterUpdate, error) {
	if draft.matches(source.master, Recurrence.Equal) {
		return SeriesMasterUpdate{}, ErrNoEventChanges
	}
	return SeriesMasterUpdate{source: source, draft: draft}, nil
}

func (u SeriesMasterUpdate) Source() VersionedSeriesMaster { return u.source }

func (u SeriesMasterUpdate) Draft() SeriesMasterUpdateDraft { return u.draft }

// ChangesAttendees reports whether the update changes who is invited, which
// sends invitations or updates.
func (u SeriesMasterUpdate) ChangesAttendees() bool {
	return u.draft.attendeesSpecified && !AttendeesEqualTarget(u.source.master.attendees, u.draft.attendees)
}

// ChangesSchedule reports whether the update changes the first occurrence's time
// or the recurrence, which makes cached occurrences stale.
func (u SeriesMasterUpdate) ChangesSchedule() bool {
	master := u.source.master
	return !master.time.Equal(u.draft.time) || !master.recurrence.Equal(u.draft.recurrence)
}

// Confirms reports whether master is the captured series, in the same account
// and view, with everything the update requested.
func (u SeriesMasterUpdate) Confirms(master SeriesMaster) bool {
	return u.isCapturedMaster(master) && u.draft.matches(master, Recurrence.MatchesConfirmed)
}

// ConfirmsWithoutOnlineMeeting is like Confirms, but for a series without the
// requested online meeting. The server may decline to add one, for example by
// organization policy, without failing the write.
func (u SeriesMasterUpdate) ConfirmsWithoutOnlineMeeting(master SeriesMaster) bool {
	return u.isCapturedMaster(master) &&
		u.draft.matchesExceptOnlineMeeting(master, Recurrence.MatchesConfirmed) &&
		u.draft.onlineMeeting.Kind() == OnlineMeetingOn &&
		!master.onlineMeeting
}

func (u SeriesMasterUpdate) isCapturedMaster(master SeriesMaster) bool {
	captured := u.source.master
	return master.reference.Equal(captured.reference) && master.id == captured.id
}

func (SeriesMasterUpdate) String() string { return "SeriesMasterUpdate(" + shared.Redacted + ")" }

func (u SeriesMasterUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }
