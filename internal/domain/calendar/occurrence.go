package calendar

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

var (
	ErrInvalidViewRange        = errors.New("calendar view bounds must be non-empty and ordered")
	ErrInvalidOccurrenceTime   = errors.New("calendar occurrence bounds must be non-empty and ordered")
	ErrIncompleteNewOccurrence = errors.New("a new calendar occurrence is missing required time fields")
	ErrInvalidSeriesMembership = errors.New("a recurring occurrence needs a series master and a single event has none")
)

type OccurrenceKind int

const (
	OccurrenceSingle OccurrenceKind = iota
	// OccurrenceSeriesInstance inherits from its series template.
	OccurrenceSeriesInstance
	// OccurrenceSeriesException is part of a series but carries its own values.
	OccurrenceSeriesException
)

// seriesMembership is an occurrence's kind and series master. A single event has
// no master, and every series occurrence has one.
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

// ViewRange is a fixed view's half-open bounds, as UTC instants and local dates.
//
// The instants are sent to the provider and scope its delta cursor. The dates
// keep the user's local week for filtering all-day events.
type ViewRange struct {
	start, end                  time.Time
	startDate, endDateExclusive Date
}

// NewViewRange requires non-empty bounds and instants with the UTC offset.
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

func (r ViewRange) Start() time.Time { return r.start }

func (r ViewRange) End() time.Time { return r.end }

func (r ViewRange) StartDate() Date { return r.startDate }

func (r ViewRange) EndDateExclusive() Date { return r.endDateExclusive }

func (r ViewRange) Equal(other ViewRange) bool {
	return r.start.Equal(other.start) &&
		r.end.Equal(other.end) &&
		r.startDate == other.startDate &&
		r.endDateExclusive == other.endDateExclusive
}

func (ViewRange) String() string { return "ViewRange(" + shared.Redacted + ")" }

func (r ViewRange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// ViewReference is an account-scoped view of one calendar over a fixed range.
// No calendar identifier means the account's primary calendar.
type ViewReference struct {
	accountID  shared.AccountID
	viewRange  ViewRange
	calendarID shared.Option[CalendarID]
}

// NewViewReference creates a view of the account's primary calendar.
func NewViewReference(accountID shared.AccountID, viewRange ViewRange) ViewReference {
	return ViewReference{accountID: accountID, viewRange: viewRange}
}

func NewCalendarViewReference(accountID shared.AccountID, calendarID CalendarID, viewRange ViewRange) ViewReference {
	return ViewReference{accountID: accountID, viewRange: viewRange, calendarID: shared.Some(calendarID)}
}

func (r ViewReference) CalendarID() shared.Option[CalendarID] { return r.calendarID }

func (r ViewReference) IsPrimaryCalendar() bool { return !r.calendarID.IsSome() }

func (r ViewReference) ForCalendar(id CalendarID) ViewReference {
	r.calendarID = shared.Some(id)
	return r
}

func (r ViewReference) AccountID() shared.AccountID { return r.accountID }

func (r ViewReference) Range() ViewRange { return r.viewRange }

func (r ViewReference) Equal(other ViewReference) bool {
	return r.accountID == other.accountID && r.calendarID == other.calendarID && r.viewRange.Equal(other.viewRange)
}

func (ViewReference) String() string { return "ViewReference(" + shared.Redacted + ")" }

func (r ViewReference) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// OccurrenceTime is a half-open range of either UTC instants or all-day dates.
type OccurrenceTime struct {
	allDay                      bool
	start, end                  time.Time
	startDate, endDateExclusive Date
}

// NewTimedOccurrence returns ErrInvalidOccurrenceTime unless start is before end
// and both use the UTC offset.
func NewTimedOccurrence(start, end time.Time) (OccurrenceTime, error) {
	if !start.Before(end) || !hasUTCOffset(start) || !hasUTCOffset(end) {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	return OccurrenceTime{start: start.UTC(), end: end.UTC()}, nil
}

func NewAllDayOccurrence(start, endExclusive Date) (OccurrenceTime, error) {
	if start.Compare(endExclusive) >= 0 {
		return OccurrenceTime{}, ErrInvalidOccurrenceTime
	}
	return OccurrenceTime{allDay: true, startDate: start, endDateExclusive: endExclusive}, nil
}

func (t OccurrenceTime) IsAllDay() bool { return t.allDay }

func (t OccurrenceTime) Timed() (start, end time.Time, ok bool) {
	return t.start, t.end, !t.allDay
}

func (t OccurrenceTime) AllDay() (start, endExclusive Date, ok bool) {
	return t.startDate, t.endDateExclusive, t.allDay
}

func (t OccurrenceTime) Overlaps(viewRange ViewRange) bool {
	if t.allDay {
		return t.startDate.Compare(viewRange.endDateExclusive) < 0 &&
			t.endDateExclusive.Compare(viewRange.startDate) > 0
	}
	return t.start.Before(viewRange.end) && t.end.After(viewRange.start)
}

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

func (t OccurrenceTime) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// hasUTCOffset checks the offset rather than the location name, so any
// zero-offset zone counts as UTC.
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

// optionalValue is a sparse update field: unchanged, set, or cleared.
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

// applyTo applies the changed fields. Turning a meeting off drops its provider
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

// newValues returns the fields of a new record. A reminder lead time alone does
// not turn a reminder on.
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

// OccurrencePatch is a sparse update to one occurrence. The zero value changes
// nothing. Setting a field to None clears it.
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

func (p *OccurrencePatch) SetSeriesInstance(masterID shared.EventID) {
	p.series = shared.Some(seriesMembership{kind: OccurrenceSeriesInstance, masterID: shared.Some(masterID)})
}

func (p *OccurrencePatch) SetSeriesException(masterID shared.EventID) {
	p.series = shared.Some(seriesMembership{kind: OccurrenceSeriesException, masterID: shared.Some(masterID)})
}

func (p *OccurrencePatch) ClearSeriesMembership() {
	p.series = shared.Some(seriesMembership{})
}

func (p *OccurrencePatch) SetSubject(subject shared.Option[string]) {
	p.subject = setOptional(subject)
}

func (p *OccurrencePatch) SetLocation(location shared.Option[string]) {
	p.location = setOptional(location)
}

func (p *OccurrencePatch) SetTime(timePatch OccurrenceTimePatch) {
	p.time = shared.Some(timePatch)
}

func (p *OccurrencePatch) SetOriginalStartTimeZone(timeZone shared.Option[string]) {
	p.originalStartTimeZone = setOptional(timeZone)
}

func (p *OccurrencePatch) SetOriginalEndTimeZone(timeZone shared.Option[string]) {
	p.originalEndTimeZone = setOptional(timeZone)
}

func (p *OccurrencePatch) SetReminder(reminder shared.Option[Reminder]) {
	p.details.setReminder(reminder)
}

func (p *OccurrencePatch) SetReminderMinutesIfOn(reminder Reminder) {
	p.details.setReminderMinutesIfOn(reminder)
}

// SetOnlineMeeting with false also clears the provider, unless
// SetOnlineMeetingProvider sets one.
func (p *OccurrencePatch) SetOnlineMeeting(onlineMeeting bool) {
	p.details.onlineMeeting = shared.Some(onlineMeeting)
}

func (p *OccurrencePatch) SetOnlineMeetingProvider(provider shared.Option[OnlineMeetingProvider]) {
	p.details.onlineMeetingProvider = setOptional(provider)
}

// ApplyTo returns ErrInvalidOccurrenceTime, and leaves occurrence unchanged,
// when the changed time fields do not form a non-empty UTC range. All-day bounds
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

// NewOccurrence returns ErrIncompleteNewOccurrence when the patch omits the
// start, end, or all-day flag. It returns ErrInvalidOccurrenceTime when those do
// not form a non-empty UTC range. All-day bounds must be UTC midnight.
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

func (p OccurrencePatch) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// OccurrenceTimePatch holds changed time fields. The zero value changes nothing,
// and instants must use the UTC offset.
type OccurrenceTimePatch struct {
	start, end shared.Option[time.Time]
	allDay     shared.Option[bool]
}

// SetStart needs a start with the UTC offset, as SetEnd does for the end.
func (p *OccurrenceTimePatch) SetStart(start time.Time) { p.start = shared.Some(start) }

func (p *OccurrenceTimePatch) SetEnd(end time.Time) { p.end = shared.Some(end) }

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

func (p OccurrenceTimePatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

// Occurrence is created by OccurrencePatch.NewOccurrence.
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

func (o Occurrence) Kind() OccurrenceKind { return o.kind }

func (o Occurrence) SeriesMasterID() shared.Option[shared.EventID] { return o.seriesMasterID }

func (o Occurrence) IsRecurring() bool { return o.kind != OccurrenceSingle }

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

func (o Occurrence) Reference() ViewReference { return o.reference }

func (o Occurrence) ID() shared.EventID { return o.id }

func (o Occurrence) Subject() shared.Option[string] { return o.subject }

func (o Occurrence) Location() shared.Option[string] { return o.location }

func (o Occurrence) Time() OccurrenceTime { return o.time }

// OriginalStartTimeZone and OriginalEndTimeZone return the provider's
// identifiers unmapped.
func (o Occurrence) OriginalStartTimeZone() shared.Option[string] { return o.originalStartTimeZone }

func (o Occurrence) OriginalEndTimeZone() shared.Option[string] { return o.originalEndTimeZone }

func (o Occurrence) Reminder() shared.Option[Reminder] { return o.reminder }

func (o Occurrence) IsOnlineMeeting() bool { return o.onlineMeeting }

// OnlineMeetingProvider is none unless the server reported a recognized one.
func (o Occurrence) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return o.onlineMeetingProvider
}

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

func (o Occurrence) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, o.String()) }
