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
		reference:             reference,
		id:                    id,
		subject:               t.subject,
		location:              t.location,
		time:                  occurrenceTime,
		originalStartTimeZone: t.originalStartTimeZone,
		originalEndTimeZone:   t.originalEndTimeZone,
	}, nil
}

func (SeriesTemplate) String() string { return "SeriesTemplate(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (t SeriesTemplate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// SeriesTemplatePatch is a sparse provider update to a recurring series template.
//
// The zero value changes nothing. Setting a field to None clears it.
type SeriesTemplatePatch struct {
	subject               optionalField
	location              optionalField
	allDay                shared.Option[bool]
	originalStartTimeZone optionalField
	originalEndTimeZone   optionalField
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

// ApplyTo applies the changed fields to a cached template.
func (p SeriesTemplatePatch) ApplyTo(template *SeriesTemplate) {
	if allDay, ok := p.allDay.Get(); ok {
		template.allDay = allDay
	}
	p.subject.applyTo(&template.subject)
	p.location.applyTo(&template.location)
	p.originalStartTimeZone.applyTo(&template.originalStartTimeZone)
	p.originalEndTimeZone.applyTo(&template.originalEndTimeZone)
}

// NewTemplate creates a template from a patch returned for a new series.
//
// It returns ErrIncompleteSeriesTemplate when the patch omits the all-day flag.
func (p SeriesTemplatePatch) NewTemplate() (SeriesTemplate, error) {
	allDay, ok := p.allDay.Get()
	if !ok {
		return SeriesTemplate{}, ErrIncompleteSeriesTemplate
	}
	return SeriesTemplate{
		subject:               p.subject.value,
		location:              p.location.value,
		allDay:                allDay,
		originalStartTimeZone: p.originalStartTimeZone.value,
		originalEndTimeZone:   p.originalEndTimeZone.value,
	}, nil
}

func (p SeriesTemplatePatch) String() string {
	return fmt.Sprintf(
		"SeriesTemplatePatch{subject: %v, location: %v, is_all_day: %v, original_start_time_zone: %v, "+
			"original_end_time_zone: %v}",
		p.subject,
		p.location,
		p.allDay,
		p.originalStartTimeZone,
		p.originalEndTimeZone,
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
