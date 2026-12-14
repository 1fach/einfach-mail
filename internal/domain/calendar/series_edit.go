package calendar

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrInvalidSeriesMaster reports a series master without a valid subject, time, or recurrence.
	ErrInvalidSeriesMaster = errors.New("calendar series master must have a title, a time, and a recurrence")
	// ErrInvalidSeriesMasterUpdateDraft reports a series update with an invalid title, time, or recurrence.
	ErrInvalidSeriesMasterUpdateDraft = errors.New(
		"calendar series update must contain a title, an ordered range, and a recurrence that matches it")
)

// SeriesMasterInput is the provider values of a recurring series master.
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

// SeriesMaster is the editable record of a recurring series: the schedule of
// its first occurrence, its recurrence, and the values every occurrence
// inherits. It is never shown as an occurrence.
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

// NewSeriesMaster validates the provider values of a series master. The
// subject is trimmed.
//
// It returns ErrInvalidSeriesMaster for a blank or control-containing
// subject, an unset time, a zero recurrence, or attendees that
// NormalizeAttendees rejects.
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

// Reference returns the account and view that scope this master.
func (m SeriesMaster) Reference() ViewReference { return m.reference }

// ID returns the provider-issued series master identifier.
func (m SeriesMaster) ID() shared.EventID { return m.id }

// Subject returns the trimmed series subject.
func (m SeriesMaster) Subject() string { return m.subject }

// Time returns the UTC range or all-day dates of the series' first occurrence.
func (m SeriesMaster) Time() OccurrenceTime { return m.time }

// OriginalStartTimeZone returns the series start time-zone identifier without mapping it.
func (m SeriesMaster) OriginalStartTimeZone() shared.Option[string] { return m.originalStartTimeZone }

// OriginalEndTimeZone returns the series end time-zone identifier without mapping it.
func (m SeriesMaster) OriginalEndTimeZone() shared.Option[string] { return m.originalEndTimeZone }

// Recurrence returns how the series repeats.
func (m SeriesMaster) Recurrence() Recurrence { return m.recurrence }

// Reminder returns the series reminder lead time, or None when it has no reminder.
func (m SeriesMaster) Reminder() shared.Option[Reminder] { return m.reminder }

// IsOnlineMeeting reports whether the series has an online meeting.
func (m SeriesMaster) IsOnlineMeeting() bool { return m.onlineMeeting }

// OnlineMeetingProvider returns the series online meeting provider when the server reported a recognized one.
func (m SeriesMaster) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return m.onlineMeetingProvider
}

// Attendees returns a copy of the invited attendees.
func (m SeriesMaster) Attendees() []Attendee { return slices.Clone(m.attendees) }

func (SeriesMaster) String() string { return "SeriesMaster(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (m SeriesMaster) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }

// VersionedSeriesMaster is a series master paired with the provider version
// captured when it was loaded.
type VersionedSeriesMaster struct {
	master  SeriesMaster
	version EventVersion
}

// NewVersionedSeriesMaster pairs a series master with its provider version.
func NewVersionedSeriesMaster(master SeriesMaster, version EventVersion) VersionedSeriesMaster {
	return VersionedSeriesMaster{master: master, version: version}
}

// Master returns the series master paired with the provider version.
func (v VersionedSeriesMaster) Master() SeriesMaster { return v.master }

// Version returns the provider version captured with the master values.
func (v VersionedSeriesMaster) Version() EventVersion { return v.version }

func (VersionedSeriesMaster) String() string { return "VersionedSeriesMaster(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (v VersionedSeriesMaster) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, v.String())
}

// TimedSeriesMasterUpdateInput is the values a user entered for a timed
// series' first occurrence, with the UTC instants the application resolved
// them to.
type TimedSeriesMasterUpdateInput struct {
	Subject    string
	LocalStart LocalDateTime
	LocalEnd   LocalDateTime
	TimeZone   string
	Start      time.Time
	End        time.Time
	Recurrence Recurrence
}

// SeriesMasterUpdateDraft is the subject, schedule, recurrence, and optional
// reminder and online meeting submitted for a series update.
//
// A schedule draft keeps the local wall-clock values and the zone they were
// entered in, so the provider can keep the series' local time across daylight
// saving changes. A template draft keeps the source's schedule untouched.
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

// NewTimedSeriesMasterUpdateDraft creates a timed schedule draft.
//
// It returns ErrInvalidSeriesMasterUpdateDraft for a blank or
// control-containing subject, unordered local values, an invalid UTC range,
// or a recurrence that does not start on the local start date in TimeZone.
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

// NewAllDaySeriesMasterUpdateDraft creates an all-day schedule draft over the
// half-open date range start to endExclusive.
//
// It returns ErrInvalidSeriesMasterUpdateDraft for a blank or
// control-containing subject, an empty or reversed date range, or a
// recurrence that does not start on start in UTC.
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

// NewSeriesMasterTemplateUpdateDraft creates a draft that changes only the
// subject and optional details, and keeps the source's schedule and
// recurrence exactly as the server holds them.
//
// It returns ErrInvalidSeriesMasterUpdateDraft for a blank or
// control-containing subject.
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

// Subject returns the requested subject.
func (d SeriesMasterUpdateDraft) Subject() string { return d.subject }

// Time returns the requested UTC range or all-day dates of the first occurrence.
func (d SeriesMasterUpdateDraft) Time() OccurrenceTime { return d.time }

// LocalStart returns the user-entered local start of a schedule draft.
func (d SeriesMasterUpdateDraft) LocalStart() LocalDateTime { return d.localStart }

// LocalEnd returns the user-entered local end of a schedule draft.
func (d SeriesMasterUpdateDraft) LocalEnd() LocalDateTime { return d.localEnd }

// TimeZone returns the zone of the series' local schedule, unmapped.
func (d SeriesMasterUpdateDraft) TimeZone() string { return d.timeZone }

// Recurrence returns the requested recurrence.
func (d SeriesMasterUpdateDraft) Recurrence() Recurrence { return d.recurrence }

// Reminder returns the requested reminder, unspecified unless WithReminder set it.
func (d SeriesMasterUpdateDraft) Reminder() ReminderSetting { return d.reminder }

// OnlineMeeting returns the requested online meeting, unspecified unless WithOnlineMeeting set it.
func (d SeriesMasterUpdateDraft) OnlineMeeting() OnlineMeetingSetting { return d.onlineMeeting }

// WithReminder returns a copy of the draft that requests reminder.
func (d SeriesMasterUpdateDraft) WithReminder(reminder ReminderSetting) SeriesMasterUpdateDraft {
	d.reminder = reminder
	return d
}

// WithOnlineMeeting returns a copy of the draft that requests onlineMeeting.
func (d SeriesMasterUpdateDraft) WithOnlineMeeting(onlineMeeting OnlineMeetingSetting) SeriesMasterUpdateDraft {
	d.onlineMeeting = onlineMeeting
	return d
}

// WithAttendees returns a copy of the draft that asks for exactly these
// attendees. Without it an update leaves the attendees unchanged.
//
// It returns ErrTooManyAttendees or ErrInvalidAttendee for a list that
// NormalizeAttendees rejects.
func (d SeriesMasterUpdateDraft) WithAttendees(attendees []Attendee) (SeriesMasterUpdateDraft, error) {
	normalized, err := NormalizeAttendees(attendees)
	if err != nil {
		return SeriesMasterUpdateDraft{}, err
	}
	d.attendeesSpecified, d.attendees = true, normalized
	return d, nil
}

// AttendeesSpecified reports whether the draft asks for a set of attendees.
func (d SeriesMasterUpdateDraft) AttendeesSpecified() bool { return d.attendeesSpecified }

// Attendees returns a copy of the requested attendees.
func (d SeriesMasterUpdateDraft) Attendees() []Attendee { return slices.Clone(d.attendees) }

// matches reports whether master holds the draft's values. sameRecurrence
// decides whether the recurrences agree: exact for change detection, and
// zone-tolerant for confirming a provider's reply.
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

// Format prints the redacted form for every verb.
func (d SeriesMasterUpdateDraft) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, d.String())
}

// SeriesMasterUpdate is a requested update based on a provider-versioned series master.
type SeriesMasterUpdate struct {
	source VersionedSeriesMaster
	draft  SeriesMasterUpdateDraft
}

// NewSeriesMasterUpdate creates an update when the subject, schedule,
// recurrence, reminder, or online meeting changed.
//
// It returns ErrNoEventChanges when the requested values equal the captured master.
func NewSeriesMasterUpdate(source VersionedSeriesMaster, draft SeriesMasterUpdateDraft) (SeriesMasterUpdate, error) {
	if draft.matches(source.master, Recurrence.Equal) {
		return SeriesMasterUpdate{}, ErrNoEventChanges
	}
	return SeriesMasterUpdate{source: source, draft: draft}, nil
}

// Source returns the versioned series master being changed.
func (u SeriesMasterUpdate) Source() VersionedSeriesMaster { return u.source }

// Draft returns the requested series values.
func (u SeriesMasterUpdate) Draft() SeriesMasterUpdateDraft { return u.draft }

// ChangesAttendees reports whether the update invites a different set of
// attendees than the captured series has, which sends invitations or updates.
func (u SeriesMasterUpdate) ChangesAttendees() bool {
	return u.draft.attendeesSpecified && !AttendeesEqualTarget(u.source.master.attendees, u.draft.attendees)
}

// ChangesSchedule reports whether the update changes the first occurrence's
// time or the recurrence, which makes the cached occurrences stale.
func (u SeriesMasterUpdate) ChangesSchedule() bool {
	master := u.source.master
	return !master.time.Equal(u.draft.time) || !master.recurrence.Equal(u.draft.recurrence)
}

// Confirms reports whether master is the captured series, in the same
// account and view, with everything the update requested.
func (u SeriesMasterUpdate) Confirms(master SeriesMaster) bool {
	return u.isCapturedMaster(master) && u.draft.matches(master, Recurrence.MatchesConfirmed)
}

// ConfirmsWithoutOnlineMeeting reports whether master is the captured series
// with everything the update requested except an online meeting the server
// declined to add, as an organization policy can do without failing the write.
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

// Format prints the redacted form for every verb.
func (u SeriesMasterUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }
