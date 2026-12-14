package calendar

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrInvalidViewRange reports an empty, reversed, or non-UTC calendar view range.
	ErrInvalidViewRange = errors.New("calendar view bounds must be non-empty and ordered")
	// ErrInvalidOccurrenceTime reports an empty, reversed, or non-UTC occurrence range.
	ErrInvalidOccurrenceTime = errors.New("calendar occurrence bounds must be non-empty and ordered")
	// ErrIncompleteNewOccurrence reports a new occurrence without a start, end, or all-day flag.
	ErrIncompleteNewOccurrence = errors.New("a new calendar occurrence is missing required time fields")
	// ErrInvalidSeriesMembership reports an occurrence whose kind and series master disagree.
	ErrInvalidSeriesMembership = errors.New("a recurring occurrence needs a series master and a single event has none")
)

// OccurrenceKind is how an occurrence relates to a recurring series.
type OccurrenceKind int

const (
	// OccurrenceSingle is a one-off event that belongs to no series.
	OccurrenceSingle OccurrenceKind = iota
	// OccurrenceSeriesInstance is an occurrence that inherits from its series template.
	OccurrenceSeriesInstance
	// OccurrenceSeriesException is an occurrence of a series that carries its own values.
	OccurrenceSeriesException
)

// seriesMembership is the kind and series master of an occurrence. A single
// event has no master; every series occurrence has one.
type seriesMembership struct {
	kind     OccurrenceKind
	masterID shared.Option[shared.EventID]
}

func newSeriesMembership(kind OccurrenceKind, masterID shared.Option[shared.EventID]) (seriesMembership, error) {
	validKind := kind >= OccurrenceSingle && kind <= OccurrenceSeriesException
	if !validKind || (kind == OccurrenceSingle) == masterID.IsSome() {
		return seriesMembership{}, ErrInvalidSeriesMembership
	}
	return seriesMembership{kind: kind, masterID: masterID}, nil
}

// ViewRange is a fixed calendar view's UTC instant bounds and local date bounds.
//
// The instant bounds are sent to the provider and scope its delta cursor. The
// date bounds keep the user's local week for all-day event filtering.
type ViewRange struct {
	start, end                  time.Time
	startDate, endDateExclusive Date
}

// NewViewRange creates an ordered, non-empty view range.
//
// It returns ErrInvalidViewRange when either range is empty or reversed, or
// when either instant does not use the UTC offset. Instants are stored in UTC.
func NewViewRange(start, end time.Time, startDate, endDateExclusive Date) (ViewRange, error) {
	ordered := start.Before(end) && startDate.Compare(endDateExclusive) < 0
	if !ordered || !hasUTCOffset(start) || !hasUTCOffset(end) {
		return ViewRange{}, ErrInvalidViewRange
	}
	return ViewRange{
		start:            start.UTC(),
		end:              end.UTC(),
		startDate:        startDate,
		endDateExclusive: endDateExclusive,
	}, nil
}

// Start returns the inclusive UTC start instant sent to the provider.
func (r ViewRange) Start() time.Time { return r.start }

// End returns the exclusive UTC end instant sent to the provider.
func (r ViewRange) End() time.Time { return r.end }

// StartDate returns the first local calendar date included in the view.
func (r ViewRange) StartDate() Date { return r.startDate }

// EndDateExclusive returns the first local calendar date excluded from the view.
func (r ViewRange) EndDateExclusive() Date { return r.endDateExclusive }

// Equal reports whether both ranges have the same instant and date bounds.
func (r ViewRange) Equal(other ViewRange) bool {
	return r.start.Equal(other.start) &&
		r.end.Equal(other.end) &&
		r.startDate == other.startDate &&
		r.endDateExclusive == other.endDateExclusive
}

func (ViewRange) String() string { return "ViewRange(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r ViewRange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// ViewReference is an account-scoped view of one calendar over a fixed range.
// The zero calendar identifier means the account's primary calendar.
type ViewReference struct {
	accountID  shared.AccountID
	viewRange  ViewRange
	calendarID shared.Option[CalendarID]
}

// NewViewReference creates a view of the account's primary calendar.
func NewViewReference(accountID shared.AccountID, viewRange ViewRange) ViewReference {
	return ViewReference{accountID: accountID, viewRange: viewRange}
}

// NewCalendarViewReference creates a view of one secondary calendar.
func NewCalendarViewReference(accountID shared.AccountID, calendarID CalendarID, viewRange ViewRange) ViewReference {
	return ViewReference{accountID: accountID, viewRange: viewRange, calendarID: shared.Some(calendarID)}
}

// CalendarID returns the secondary calendar, or None for the primary calendar.
func (r ViewReference) CalendarID() shared.Option[CalendarID] { return r.calendarID }

// IsPrimaryCalendar reports whether the view is of the account's primary calendar.
func (r ViewReference) IsPrimaryCalendar() bool { return !r.calendarID.IsSome() }

// ForCalendar returns the same account and range for a secondary calendar.
func (r ViewReference) ForCalendar(id CalendarID) ViewReference {
	r.calendarID = shared.Some(id)
	return r
}

// AccountID returns the account that scopes this view.
func (r ViewReference) AccountID() shared.AccountID { return r.accountID }

// Range returns the fixed instant and local date bounds of this view.
func (r ViewReference) Range() ViewRange { return r.viewRange }

// Equal reports whether both references name the same account, calendar, and range.
func (r ViewReference) Equal(other ViewReference) bool {
	return r.accountID == other.accountID && r.calendarID == other.calendarID && r.viewRange.Equal(other.viewRange)
}

func (ViewReference) String() string { return "ViewReference(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r ViewReference) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// OccurrenceTime is either a half-open range of UTC instants or a half-open
// range of all-day calendar dates.
type OccurrenceTime struct {
	allDay                      bool
	start, end                  time.Time
	startDate, endDateExclusive Date
}

// NewTimedOccurrence creates a non-empty timed range stored in UTC.
//
// It returns ErrInvalidOccurrenceTime when start is not before end or either
// instant does not use the UTC offset.
func NewTimedOccurrence(start, end time.Time) (OccurrenceTime, error) {
	if !start.Before(end) || !hasUTCOffset(start) || !hasUTCOffset(end) {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	return OccurrenceTime{start: start.UTC(), end: end.UTC()}, nil
}

// NewAllDayOccurrence creates a non-empty all-day date range.
//
// It returns ErrInvalidOccurrenceTime when start is not before endExclusive.
func NewAllDayOccurrence(start, endExclusive Date) (OccurrenceTime, error) {
	if start.Compare(endExclusive) >= 0 {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	return OccurrenceTime{allDay: true, startDate: start, endDateExclusive: endExclusive}, nil
}

// IsAllDay reports whether the occurrence is a date range.
func (t OccurrenceTime) IsAllDay() bool { return t.allDay }

// Timed returns the inclusive start and exclusive end instants of a timed occurrence.
func (t OccurrenceTime) Timed() (start, end time.Time, ok bool) {
	return t.start, t.end, !t.allDay
}

// AllDay returns the first occupied and first unoccupied dates of an all-day occurrence.
func (t OccurrenceTime) AllDay() (start, endExclusive Date, ok bool) {
	return t.startDate, t.endDateExclusive, t.allDay
}

// Overlaps reports whether the occurrence overlaps the exact instant or date bounds of viewRange.
func (t OccurrenceTime) Overlaps(viewRange ViewRange) bool {
	if t.allDay {
		return t.startDate.Compare(viewRange.endDateExclusive) < 0 &&
			t.endDateExclusive.Compare(viewRange.startDate) > 0
	}
	return t.start.Before(viewRange.end) && t.end.After(viewRange.start)
}

// Equal reports whether both values are the same timed or all-day range.
func (t OccurrenceTime) Equal(other OccurrenceTime) bool {
	if t.allDay != other.allDay {
		return false
	}
	if t.allDay {
		return t.startDate == other.startDate && t.endDateExclusive == other.endDateExclusive
	}
	return t.start.Equal(other.start) && t.end.Equal(other.end)
}

func (t OccurrenceTime) String() string {
	if t.allDay {
		return "AllDay(" + shared.Redacted + ")"
	}
	return "Timed(" + shared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (t OccurrenceTime) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// hasUTCOffset reports a zero offset by checking the offset value rather than
// the location name, so any zero-offset zone counts as UTC.
func hasUTCOffset(t time.Time) bool {
	_, offset := t.Zone()
	return offset == 0
}

func buildOccurrenceTime(start, end time.Time, allDay bool) (OccurrenceTime, error) {
	if !hasUTCOffset(start) || !hasUTCOffset(end) {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	if !allDay {
		return NewTimedOccurrence(start, end)
	}
	start, end = start.UTC(), end.UTC()
	if !isMidnight(start) || !isMidnight(end) {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	return NewAllDayOccurrence(DateOf(start), DateOf(end))
}

func isMidnight(t time.Time) bool {
	return t.Equal(DateOf(t).MidnightUTC())
}

// optionalValue is one optional field of a sparse provider update: unchanged,
// set to a value, or cleared.
type optionalValue[T any] struct {
	value shared.Option[T]
	set   bool
}

func setOptional[T any](value shared.Option[T]) optionalValue[T] {
	return optionalValue[T]{value: value, set: true}
}

func (f optionalValue[T]) applyTo(target *shared.Option[T]) {
	if f.set {
		*target = f.value
	}
}

func (f optionalValue[T]) String() string {
	switch {
	case !f.set:
		return "unchanged"
	case f.value.IsSome():
		return shared.Redacted
	default:
		return "cleared"
	}
}

// eventDetailsPatch is the reminder and online meeting part of a sparse
// provider update, shared by occurrences and series templates.
type eventDetailsPatch struct {
	reminder optionalValue[Reminder]
	// reminderOnlyIfOn limits reminder to replacing the lead time of a
	// reminder that is already on, for sparse deltas that carry the lead
	// time without the on/off flag.
	reminderOnlyIfOn      bool
	onlineMeeting         shared.Option[bool]
	onlineMeetingProvider optionalValue[OnlineMeetingProvider]
}

func (p *eventDetailsPatch) setReminder(reminder shared.Option[Reminder]) {
	p.reminder, p.reminderOnlyIfOn = setOptional(reminder), false
}

func (p *eventDetailsPatch) setReminderMinutesIfOn(reminder Reminder) {
	p.reminder, p.reminderOnlyIfOn = setOptional(shared.Some(reminder)), true
}

// applyTo applies the changed fields. A meeting turned off drops its provider
// unless the patch sets one, and a provider never outlives its meeting.
func (p eventDetailsPatch) applyTo(
	reminder *shared.Option[Reminder],
	onlineMeeting *bool,
	provider *shared.Option[OnlineMeetingProvider],
) {
	if !p.reminderOnlyIfOn || reminder.IsSome() {
		p.reminder.applyTo(reminder)
	}
	if online, ok := p.onlineMeeting.Get(); ok {
		*onlineMeeting = online
		if !online {
			*provider = shared.None[OnlineMeetingProvider]()
		}
	}
	p.onlineMeetingProvider.applyTo(provider)
	if !*onlineMeeting {
		*provider = shared.None[OnlineMeetingProvider]()
	}
}

// newValues returns the fields of a new record: a reminder lead time alone
// does not turn a reminder on.
func (p eventDetailsPatch) newValues() (shared.Option[Reminder], bool, shared.Option[OnlineMeetingProvider]) {
	var (
		reminder      shared.Option[Reminder]
		onlineMeeting bool
		provider      shared.Option[OnlineMeetingProvider]
	)
	p.applyTo(&reminder, &onlineMeeting, &provider)
	return reminder, onlineMeeting, provider
}

func (p eventDetailsPatch) String() string {
	return fmt.Sprintf(
		"reminder: %v, is_online_meeting: %v, online_meeting_provider: %v",
		p.reminder,
		p.onlineMeeting,
		p.onlineMeetingProvider,
	)
}

// OccurrencePatch is a sparse provider update to one calendar occurrence.
//
// The zero value changes nothing. Setting a field to None clears it.
type OccurrencePatch struct {
	subject               optionalValue[string]
	location              optionalValue[string]
	time                  shared.Option[OccurrenceTimePatch]
	originalStartTimeZone optionalValue[string]
	originalEndTimeZone   optionalValue[string]
	details               eventDetailsPatch
	meetingPatch
	series shared.Option[seriesMembership]
}

// SetSeriesInstance marks the occurrence as an instance of the series masterID.
func (p *OccurrencePatch) SetSeriesInstance(masterID shared.EventID) {
	p.series = shared.Some(seriesMembership{kind: OccurrenceSeriesInstance, masterID: shared.Some(masterID)})
}

// SetSeriesException marks the occurrence as an exception of the series masterID.
func (p *OccurrencePatch) SetSeriesException(masterID shared.EventID) {
	p.series = shared.Some(seriesMembership{kind: OccurrenceSeriesException, masterID: shared.Some(masterID)})
}

// ClearSeriesMembership marks the occurrence as a single event.
func (p *OccurrencePatch) ClearSeriesMembership() {
	p.series = shared.Some(seriesMembership{})
}

// SetSubject sets or clears the occurrence subject.
func (p *OccurrencePatch) SetSubject(subject shared.Option[string]) {
	p.subject = setOptional(subject)
}

// SetLocation sets or clears the occurrence location.
func (p *OccurrencePatch) SetLocation(location shared.Option[string]) {
	p.location = setOptional(location)
}

// SetTime replaces the occurrence's changed time fields.
func (p *OccurrencePatch) SetTime(timePatch OccurrenceTimePatch) {
	p.time = shared.Some(timePatch)
}

// SetOriginalStartTimeZone sets or clears the original start time-zone identifier.
func (p *OccurrencePatch) SetOriginalStartTimeZone(timeZone shared.Option[string]) {
	p.originalStartTimeZone = setOptional(timeZone)
}

// SetOriginalEndTimeZone sets or clears the original end time-zone identifier.
func (p *OccurrencePatch) SetOriginalEndTimeZone(timeZone shared.Option[string]) {
	p.originalEndTimeZone = setOptional(timeZone)
}

// SetReminder sets or clears the occurrence reminder.
func (p *OccurrencePatch) SetReminder(reminder shared.Option[Reminder]) {
	p.details.setReminder(reminder)
}

// SetReminderMinutesIfOn replaces the reminder lead time only when the
// occurrence already has a reminder, and leaves a missing reminder unchanged.
func (p *OccurrencePatch) SetReminderMinutesIfOn(reminder Reminder) {
	p.details.setReminderMinutesIfOn(reminder)
}

// SetOnlineMeeting sets whether the occurrence is an online meeting. Turning
// it off clears the provider unless SetOnlineMeetingProvider also sets one.
func (p *OccurrencePatch) SetOnlineMeeting(onlineMeeting bool) {
	p.details.onlineMeeting = shared.Some(onlineMeeting)
}

// SetOnlineMeetingProvider sets or clears the online meeting provider.
func (p *OccurrencePatch) SetOnlineMeetingProvider(provider shared.Option[OnlineMeetingProvider]) {
	p.details.onlineMeetingProvider = setOptional(provider)
}

// ApplyTo applies the changed fields to a cached occurrence.
//
// It returns ErrInvalidOccurrenceTime, and leaves occurrence unchanged, when
// the changed time fields do not form a non-empty UTC range. All-day bounds
// must be UTC midnight.
func (p OccurrencePatch) ApplyTo(occurrence *Occurrence) error {
	if timePatch, ok := p.time.Get(); ok {
		updated, err := timePatch.applyTo(occurrence.time)
		if err != nil {
			return err
		}
		occurrence.time = updated
	}
	p.subject.applyTo(&occurrence.subject)
	p.location.applyTo(&occurrence.location)
	p.originalStartTimeZone.applyTo(&occurrence.originalStartTimeZone)
	p.originalEndTimeZone.applyTo(&occurrence.originalEndTimeZone)
	p.details.applyTo(&occurrence.reminder, &occurrence.onlineMeeting, &occurrence.onlineMeetingProvider)
	p.meetingPatch.applyTo(&occurrence.meetingFields)
	if membership, ok := p.series.Get(); ok {
		occurrence.kind, occurrence.seriesMasterID = membership.kind, membership.masterID
	}
	return nil
}

// NewOccurrence creates an occurrence from a patch returned for a new event.
//
// It returns ErrIncompleteNewOccurrence when the patch omits the start, end,
// or all-day flag, and ErrInvalidOccurrenceTime when those fields do not form
// a non-empty UTC range. All-day bounds must be UTC midnight.
func (p OccurrencePatch) NewOccurrence(reference ViewReference, id shared.EventID) (Occurrence, error) {
	timePatch, ok := p.time.Get()
	if !ok {
		return Occurrence{}, ErrIncompleteNewOccurrence
	}
	occurrenceTime, err := timePatch.complete()
	if err != nil {
		return Occurrence{}, err
	}
	reminder, onlineMeeting, provider := p.details.newValues()
	membership, _ := p.series.Get()
	return Occurrence{
		kind:                  membership.kind,
		seriesMasterID:        membership.masterID,
		reference:             reference,
		id:                    id,
		subject:               p.subject.value,
		location:              p.location.value,
		time:                  occurrenceTime,
		originalStartTimeZone: p.originalStartTimeZone.value,
		originalEndTimeZone:   p.originalEndTimeZone.value,
		reminder:              reminder,
		onlineMeeting:         onlineMeeting,
		onlineMeetingProvider: provider,
		meetingFields:         p.meetingPatch.newFields(),
	}, nil
}

func (p OccurrencePatch) String() string {
	timeText := "None"
	if p.time.IsSome() {
		timeText = shared.Redacted
	}
	membership, _ := p.series.Get()
	return fmt.Sprintf(
		"OccurrencePatch{subject: %v, location: %v, time: %s, original_start_time_zone: %v, "+
			"original_end_time_zone: %v, %v, %s, series_master_id: %s}",
		p.subject,
		p.location,
		timeText,
		p.originalStartTimeZone,
		p.originalEndTimeZone,
		p.details,
		p.meetingPatch.describe(),
		redactedIfSome(membership.masterID),
	)
}

// Format prints the redacted form for every verb.
func (p OccurrencePatch) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// OccurrenceTimePatch is the changed fields of a provider's occurrence time update.
// The zero value changes nothing.
type OccurrenceTimePatch struct {
	start, end shared.Option[time.Time]
	allDay     shared.Option[bool]
}

// SetStart sets a changed start instant, which must use the UTC offset.
func (p *OccurrenceTimePatch) SetStart(start time.Time) { p.start = shared.Some(start) }

// SetEnd sets a changed end instant, which must use the UTC offset.
func (p *OccurrenceTimePatch) SetEnd(end time.Time) { p.end = shared.Some(end) }

// SetIsAllDay sets whether the changed range represents all-day dates.
func (p *OccurrenceTimePatch) SetIsAllDay(allDay bool) { p.allDay = shared.Some(allDay) }

func (p OccurrenceTimePatch) complete() (OccurrenceTime, error) {
	start, hasStart := p.start.Get()
	end, hasEnd := p.end.Get()
	allDay, hasAllDay := p.allDay.Get()
	if !hasStart || !hasEnd || !hasAllDay {
		return OccurrenceTime{}, ErrIncompleteNewOccurrence
	}
	return buildOccurrenceTime(start, end, allDay)
}

func (p OccurrenceTimePatch) applyTo(current OccurrenceTime) (OccurrenceTime, error) {
	currentStart, currentEnd := current.start, current.end
	if current.allDay {
		currentStart = current.startDate.MidnightUTC()
		currentEnd = current.endDateExclusive.MidnightUTC()
	}
	start, hasStart := p.start.Get()
	if !hasStart {
		start = currentStart
	}
	end, hasEnd := p.end.Get()
	if !hasEnd {
		end = currentEnd
	}
	allDay, hasAllDay := p.allDay.Get()
	if !hasAllDay {
		allDay = current.allDay
	}
	return buildOccurrenceTime(start, end, allDay)
}

func (p OccurrenceTimePatch) String() string {
	redactedIfSet := func(set bool) string {
		if set {
			return "Some(" + shared.Redacted + ")"
		}
		return "None"
	}
	return fmt.Sprintf(
		"OccurrenceTimePatch{start: %s, end: %s, is_all_day: %v}",
		redactedIfSet(p.start.IsSome()),
		redactedIfSet(p.end.IsSome()),
		p.allDay,
	)
}

// Format prints the redacted form for every verb.
func (p OccurrenceTimePatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

// Occurrence is one provider-independent occurrence in an account's primary
// calendar view. OccurrencePatch.NewOccurrence creates one.
type Occurrence struct {
	kind                  OccurrenceKind
	seriesMasterID        shared.Option[shared.EventID]
	reference             ViewReference
	id                    shared.EventID
	subject               shared.Option[string]
	location              shared.Option[string]
	time                  OccurrenceTime
	originalStartTimeZone shared.Option[string]
	originalEndTimeZone   shared.Option[string]
	reminder              shared.Option[Reminder]
	onlineMeeting         bool
	onlineMeetingProvider shared.Option[OnlineMeetingProvider]
	meetingFields
}

// Kind returns whether the occurrence is a single event or part of a recurring series.
func (o Occurrence) Kind() OccurrenceKind { return o.kind }

// SeriesMasterID returns the series master of a recurring occurrence, or None for a single event.
func (o Occurrence) SeriesMasterID() shared.Option[shared.EventID] { return o.seriesMasterID }

// IsRecurring reports whether the occurrence belongs to a recurring series.
func (o Occurrence) IsRecurring() bool { return o.kind != OccurrenceSingle }

// WithSeriesMembership returns a copy of the occurrence in the given series role.
//
// It returns ErrInvalidSeriesMembership unless a single event has no series
// master and every series occurrence has one.
func (o Occurrence) WithSeriesMembership(
	kind OccurrenceKind,
	masterID shared.Option[shared.EventID],
) (Occurrence, error) {
	membership, err := newSeriesMembership(kind, masterID)
	if err != nil {
		return Occurrence{}, err
	}
	o.kind, o.seriesMasterID = membership.kind, membership.masterID
	return o, nil
}

// Reference returns the account and fixed view range that scope this occurrence.
func (o Occurrence) Reference() ViewReference { return o.reference }

// ID returns the provider-issued event identifier.
func (o Occurrence) ID() shared.EventID { return o.id }

// Subject returns the optional subject supplied by the provider.
func (o Occurrence) Subject() shared.Option[string] { return o.subject }

// Location returns the optional location supplied by the provider.
func (o Occurrence) Location() shared.Option[string] { return o.location }

// Time returns the timed instant range or all-day date range.
func (o Occurrence) Time() OccurrenceTime { return o.time }

// OriginalStartTimeZone returns the original start time-zone identifier without mapping it.
func (o Occurrence) OriginalStartTimeZone() shared.Option[string] { return o.originalStartTimeZone }

// OriginalEndTimeZone returns the original end time-zone identifier without mapping it.
func (o Occurrence) OriginalEndTimeZone() shared.Option[string] { return o.originalEndTimeZone }

// Reminder returns the reminder lead time, or None when the event has no reminder.
func (o Occurrence) Reminder() shared.Option[Reminder] { return o.reminder }

// IsOnlineMeeting reports whether the event has an online meeting.
func (o Occurrence) IsOnlineMeeting() bool { return o.onlineMeeting }

// OnlineMeetingProvider returns the online meeting's provider when the server
// reported a recognized one.
func (o Occurrence) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return o.onlineMeetingProvider
}

// OverlapsView reports whether this occurrence intersects its referenced view range.
func (o Occurrence) OverlapsView() bool { return o.time.Overlaps(o.reference.viewRange) }

func (o Occurrence) String() string {
	return fmt.Sprintf(
		"Occurrence{reference: %[1]s, id: %[1]s, subject: %[2]s, location: %[3]s, time: %[1]s, "+
			"original_start_time_zone: %[4]s, original_end_time_zone: %[5]s, series_master_id: %[6]s}",
		shared.Redacted,
		redactedIfSome(o.subject),
		redactedIfSome(o.location),
		redactedIfSome(o.originalStartTimeZone),
		redactedIfSome(o.originalEndTimeZone),
		redactedIfSome(o.seriesMasterID),
	)
}

func redactedIfSome[T any](value shared.Option[T]) string {
	if value.IsSome() {
		return "Some(" + shared.Redacted + ")"
	}
	return "None"
}

// Format prints the redacted form for every verb.
func (o Occurrence) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, o.String()) }
