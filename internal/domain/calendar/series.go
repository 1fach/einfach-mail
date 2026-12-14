package calendar

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

// ErrIncompleteSeriesTemplate reports a new recurring-series template without its all-day flag.
var ErrIncompleteSeriesTemplate = errors.New("a new recurring series template is missing its all-day flag")

// SeriesTemplate holds the fields every occurrence of a recurring series
// inherits from its master record. A series master is never an event on its own.
type SeriesTemplate struct {
	subject               shared.Option[string]
	location              shared.Option[string]
	allDay                bool
	originalStartTimeZone shared.Option[string]
	originalEndTimeZone   shared.Option[string]
	reminder              shared.Option[Reminder]
	onlineMeeting         bool
	onlineMeetingProvider shared.Option[OnlineMeetingProvider]
	meetingFields
}

// Subject returns the optional series subject.
func (t SeriesTemplate) Subject() shared.Option[string] { return t.subject }

// Location returns the optional series location.
func (t SeriesTemplate) Location() shared.Option[string] { return t.location }

// IsAllDay reports whether every occurrence of the series is an all-day event.
func (t SeriesTemplate) IsAllDay() bool { return t.allDay }

// OriginalStartTimeZone returns the series start time-zone identifier without mapping it.
func (t SeriesTemplate) OriginalStartTimeZone() shared.Option[string] { return t.originalStartTimeZone }

// OriginalEndTimeZone returns the series end time-zone identifier without mapping it.
func (t SeriesTemplate) OriginalEndTimeZone() shared.Option[string] { return t.originalEndTimeZone }

// Reminder returns the series reminder lead time, or None when it has no reminder.
func (t SeriesTemplate) Reminder() shared.Option[Reminder] { return t.reminder }

// IsOnlineMeeting reports whether every occurrence of the series has an online meeting.
func (t SeriesTemplate) IsOnlineMeeting() bool { return t.onlineMeeting }

// OnlineMeetingProvider returns the series online meeting provider when the
// server reported a recognized one.
func (t SeriesTemplate) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return t.onlineMeetingProvider
}

// Instance creates the occurrence of the series at the provider-supplied instants.
//
// It returns ErrInvalidOccurrenceTime when the instants do not form a non-empty
// UTC range, or are not UTC midnights for an all-day series.
func (t SeriesTemplate) Instance(
	reference ViewReference,
	id shared.EventID,
	instance SeriesInstance,
) (Occurrence, error) {
	occurrenceTime, err := buildOccurrenceTime(instance.start, instance.end, t.allDay)
	if err != nil {
		return Occurrence{}, err
	}
	return Occurrence{
		kind:                  OccurrenceSeriesInstance,
		seriesMasterID:        shared.Some(instance.masterID),
		reference:             reference,
		id:                    id,
		subject:               t.subject,
		location:              t.location,
		time:                  occurrenceTime,
		originalStartTimeZone: t.originalStartTimeZone,
		originalEndTimeZone:   t.originalEndTimeZone,
		reminder:              t.reminder,
		onlineMeeting:         t.onlineMeeting,
		onlineMeetingProvider: t.onlineMeetingProvider,
		meetingFields:         t.meetingFields,
	}, nil
}

func (SeriesTemplate) String() string { return "SeriesTemplate(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (t SeriesTemplate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// SeriesTemplatePatch is a sparse provider update to a recurring series template.
//
// The zero value changes nothing. Setting a field to None clears it.
type SeriesTemplatePatch struct {
	subject               optionalValue[string]
	location              optionalValue[string]
	allDay                shared.Option[bool]
	originalStartTimeZone optionalValue[string]
	originalEndTimeZone   optionalValue[string]
	details               eventDetailsPatch
	meetingPatch
}

// SetSubject sets or clears the series subject.
func (p *SeriesTemplatePatch) SetSubject(subject shared.Option[string]) {
	p.subject = setOptional(subject)
}

// SetLocation sets or clears the series location.
func (p *SeriesTemplatePatch) SetLocation(location shared.Option[string]) {
	p.location = setOptional(location)
}

// SetIsAllDay sets whether the series' occurrences are all-day events.
func (p *SeriesTemplatePatch) SetIsAllDay(allDay bool) { p.allDay = shared.Some(allDay) }

// SetOriginalStartTimeZone sets or clears the series start time-zone identifier.
func (p *SeriesTemplatePatch) SetOriginalStartTimeZone(timeZone shared.Option[string]) {
	p.originalStartTimeZone = setOptional(timeZone)
}

// SetOriginalEndTimeZone sets or clears the series end time-zone identifier.
func (p *SeriesTemplatePatch) SetOriginalEndTimeZone(timeZone shared.Option[string]) {
	p.originalEndTimeZone = setOptional(timeZone)
}

// SetReminder sets or clears the series reminder.
func (p *SeriesTemplatePatch) SetReminder(reminder shared.Option[Reminder]) {
	p.details.setReminder(reminder)
}

// SetReminderMinutesIfOn replaces the reminder lead time only when the series
// already has a reminder, and leaves a missing reminder unchanged.
func (p *SeriesTemplatePatch) SetReminderMinutesIfOn(reminder Reminder) {
	p.details.setReminderMinutesIfOn(reminder)
}

// SetOnlineMeeting sets whether the series' occurrences are online meetings.
// Turning it off clears the provider unless SetOnlineMeetingProvider also sets one.
func (p *SeriesTemplatePatch) SetOnlineMeeting(onlineMeeting bool) {
	p.details.onlineMeeting = shared.Some(onlineMeeting)
}

// SetOnlineMeetingProvider sets or clears the series online meeting provider.
func (p *SeriesTemplatePatch) SetOnlineMeetingProvider(provider shared.Option[OnlineMeetingProvider]) {
	p.details.onlineMeetingProvider = setOptional(provider)
}

// ApplyTo applies the changed fields to a cached template.
func (p SeriesTemplatePatch) ApplyTo(template *SeriesTemplate) {
	if allDay, ok := p.allDay.Get(); ok {
		template.allDay = allDay
	}
	p.subject.applyTo(&template.subject)
	p.location.applyTo(&template.location)
	p.originalStartTimeZone.applyTo(&template.originalStartTimeZone)
	p.originalEndTimeZone.applyTo(&template.originalEndTimeZone)
	p.details.applyTo(&template.reminder, &template.onlineMeeting, &template.onlineMeetingProvider)
	p.meetingPatch.applyTo(&template.meetingFields)
}

// NewTemplate creates a template from a patch returned for a new series.
//
// It returns ErrIncompleteSeriesTemplate when the patch omits the all-day flag.
func (p SeriesTemplatePatch) NewTemplate() (SeriesTemplate, error) {
	allDay, ok := p.allDay.Get()
	if !ok {
		return SeriesTemplate{}, ErrIncompleteSeriesTemplate
	}
	reminder, onlineMeeting, provider := p.details.newValues()
	return SeriesTemplate{
		reminder:              reminder,
		onlineMeeting:         onlineMeeting,
		onlineMeetingProvider: provider,
		subject:               p.subject.value,
		location:              p.location.value,
		allDay:                allDay,
		originalStartTimeZone: p.originalStartTimeZone.value,
		originalEndTimeZone:   p.originalEndTimeZone.value,
		meetingFields:         p.meetingPatch.newFields(),
	}, nil
}

func (p SeriesTemplatePatch) String() string {
	return fmt.Sprintf(
		"SeriesTemplatePatch{subject: %v, location: %v, is_all_day: %v, original_start_time_zone: %v, "+
			"original_end_time_zone: %v, %v, %s}",
		p.subject,
		p.location,
		p.allDay,
		p.originalStartTimeZone,
		p.originalEndTimeZone,
		p.details,
		p.meetingPatch.describe(),
	)
}

// Format prints the redacted form for every verb.
func (p SeriesTemplatePatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

// SeriesInstance is the sparse provider record of one occurrence of a recurring
// series: the series master it belongs to and the instants it occupies.
type SeriesInstance struct {
	masterID   shared.EventID
	start, end time.Time
}

// NewSeriesInstance creates a series instance from UTC instants.
//
// It returns ErrInvalidOccurrenceTime when start is not before end or either
// instant does not use the UTC offset.
func NewSeriesInstance(masterID shared.EventID, start, end time.Time) (SeriesInstance, error) {
	if !start.Before(end) || !hasUTCOffset(start) || !hasUTCOffset(end) {
		return SeriesInstance{}, ErrInvalidOccurrenceTime
	}
	return SeriesInstance{masterID: masterID, start: start.UTC(), end: end.UTC()}, nil
}

// MasterID returns the identifier of the series master that owns this instance.
func (i SeriesInstance) MasterID() shared.EventID { return i.masterID }

// Start returns the inclusive UTC start instant.
func (i SeriesInstance) Start() time.Time { return i.start }

// End returns the exclusive UTC end instant.
func (i SeriesInstance) End() time.Time { return i.end }

func (SeriesInstance) String() string { return "SeriesInstance(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (i SeriesInstance) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, i.String()) }
