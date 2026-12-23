package calendar

import (
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/shared"
)

var ErrIncompleteSeriesTemplate = errors.New("a new recurring series template is missing its all-day flag")

// SeriesTemplate holds the fields every occurrence inherits from its series
// master. A series master is never an event on its own.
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

func (t SeriesTemplate) Subject() shared.Option[string] { return t.subject }

func (t SeriesTemplate) Location() shared.Option[string] { return t.location }

func (t SeriesTemplate) IsAllDay() bool { return t.allDay }

// OriginalStartTimeZone and OriginalEndTimeZone return the provider's
// identifiers unmapped.
func (t SeriesTemplate) OriginalStartTimeZone() shared.Option[string] { return t.originalStartTimeZone }

func (t SeriesTemplate) OriginalEndTimeZone() shared.Option[string] { return t.originalEndTimeZone }

func (t SeriesTemplate) Reminder() shared.Option[Reminder] { return t.reminder }

func (t SeriesTemplate) IsOnlineMeeting() bool { return t.onlineMeeting }

func (t SeriesTemplate) OnlineMeetingProvider() shared.Option[OnlineMeetingProvider] {
	return t.onlineMeetingProvider
}

// Instance returns ErrInvalidOccurrenceTime unless the instants form a non-empty
// UTC range. For an all-day series they must also be UTC midnights.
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

func (t SeriesTemplate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// SeriesTemplatePatch is a sparse update to a series template. The zero value
// changes nothing. Setting a field to None clears it.
type SeriesTemplatePatch struct {
	subject               optionalValue[string]
	location              optionalValue[string]
	allDay                shared.Option[bool]
	originalStartTimeZone optionalValue[string]
	originalEndTimeZone   optionalValue[string]
	details               eventDetailsPatch
	meetingPatch
}

func (p *SeriesTemplatePatch) SetSubject(subject shared.Option[string]) {
	p.subject = setOptional(subject)
}

func (p *SeriesTemplatePatch) SetLocation(location shared.Option[string]) {
	p.location = setOptional(location)
}

func (p *SeriesTemplatePatch) SetIsAllDay(allDay bool) { p.allDay = shared.Some(allDay) }

func (p *SeriesTemplatePatch) SetOriginalStartTimeZone(timeZone shared.Option[string]) {
	p.originalStartTimeZone = setOptional(timeZone)
}

func (p *SeriesTemplatePatch) SetOriginalEndTimeZone(timeZone shared.Option[string]) {
	p.originalEndTimeZone = setOptional(timeZone)
}

func (p *SeriesTemplatePatch) SetReminder(reminder shared.Option[Reminder]) {
	p.details.setReminder(reminder)
}

func (p *SeriesTemplatePatch) SetReminderMinutesIfOn(reminder Reminder) {
	p.details.setReminderMinutesIfOn(reminder)
}

// SetOnlineMeeting with false also clears the provider, unless
// SetOnlineMeetingProvider sets one.
func (p *SeriesTemplatePatch) SetOnlineMeeting(onlineMeeting bool) {
	p.details.onlineMeeting = shared.Some(onlineMeeting)
}

func (p *SeriesTemplatePatch) SetOnlineMeetingProvider(provider shared.Option[OnlineMeetingProvider]) {
	p.details.onlineMeetingProvider = setOptional(provider)
}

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

func (p SeriesTemplatePatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

// SeriesInstance is one occurrence of a series, over the half-open range from
// start to end.
type SeriesInstance struct {
	masterID   shared.EventID
	start, end time.Time
}

// NewSeriesInstance requires start before end, both with the UTC offset.
func NewSeriesInstance(masterID shared.EventID, start, end time.Time) (SeriesInstance, error) {
	if !start.Before(end) || !hasUTCOffset(start) || !hasUTCOffset(end) {
		return SeriesInstance{}, ErrInvalidOccurrenceTime
	}
	return SeriesInstance{masterID: masterID, start: start.UTC(), end: end.UTC()}, nil
}

func (i SeriesInstance) MasterID() shared.EventID { return i.masterID }

func (i SeriesInstance) Start() time.Time { return i.start }

func (i SeriesInstance) End() time.Time { return i.end }

func (SeriesInstance) String() string { return "SeriesInstance(" + shared.Redacted + ")" }

func (i SeriesInstance) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, i.String()) }
