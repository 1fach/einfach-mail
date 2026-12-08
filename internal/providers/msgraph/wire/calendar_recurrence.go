package wire

import (
	"slices"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/providers/msgraph/transport"
)

const graphDateLayout = "2006-01-02"

var graphWeekdayNames = [...]string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// WirePatternedRecurrence models Graph's patternedRecurrence object.
//
// Graph fills every field of the pattern and range, so an unused field holds a
// placeholder such as month 0 or endDate 0001-01-01. Decoding reads only the
// fields the pattern and range type use and ignores the rest.
type WirePatternedRecurrence struct {
	Pattern *WireRecurrencePattern `json:"pattern"`
	Range   *WireRecurrenceRange   `json:"range"`
}

// WireRecurrencePattern models Graph's recurrencePattern object.
type WireRecurrencePattern struct {
	Type           string   `json:"type"`
	Interval       int      `json:"interval"`
	DaysOfWeek     []string `json:"daysOfWeek"`
	FirstDayOfWeek string   `json:"firstDayOfWeek"`
	DayOfMonth     int      `json:"dayOfMonth"`
	Month          int      `json:"month"`
	Index          string   `json:"index"`
}

// WireRecurrenceRange models Graph's recurrenceRange object.
type WireRecurrenceRange struct {
	Type                string `json:"type"`
	StartDate           string `json:"startDate"`
	EndDate             string `json:"endDate"`
	NumberOfOccurrences int    `json:"numberOfOccurrences"`
	RecurrenceTimeZone  string `json:"recurrenceTimeZone"`
}

// toDomain maps the recurrence through the domain constructors, which hold
// the interval, count, and date rules. Anything Graph sends that the domain
// does not model fails closed as an invalid record.
func (r WirePatternedRecurrence) toDomain() (calendar.Recurrence, error) {
	if r.Pattern == nil || r.Range == nil {
		return calendar.Recurrence{}, transport.ErrInvalidRecord
	}
	pattern, err := r.Pattern.toDomain()
	if err != nil {
		return calendar.Recurrence{}, err
	}
	span, err := r.Range.toDomain()
	if err != nil {
		return calendar.Recurrence{}, err
	}
	recurrence, err := calendar.NewRecurrence(pattern, span)
	if err != nil {
		return calendar.Recurrence{}, transport.ErrInvalidRecord
	}
	return recurrence, nil
}

func (p WireRecurrencePattern) toDomain() (calendar.RecurrencePattern, error) {
	index := calendar.RecurrenceWeekIndex(p.Index)
	var (
		pattern calendar.RecurrencePattern
		days    []time.Weekday
		err     error
	)
	// Only the types that use daysOfWeek read it, as Graph fills the others
	// with placeholders.
	switch calendar.RecurrencePatternType(p.Type) {
	case calendar.RecurrenceWeekly, calendar.RecurrenceRelativeMonthly, calendar.RecurrenceRelativeYearly:
		if days, err = parseGraphWeekdays(p.DaysOfWeek); err != nil {
			return calendar.RecurrencePattern{}, err
		}
	}
	switch calendar.RecurrencePatternType(p.Type) {
	case calendar.RecurrenceDaily:
		pattern, err = calendar.NewDailyRecurrencePattern(p.Interval)
	case calendar.RecurrenceWeekly:
		first, ok := parseGraphWeekday(p.FirstDayOfWeek)
		if !ok {
			return calendar.RecurrencePattern{}, transport.ErrInvalidRecord
		}
		pattern, err = calendar.NewWeeklyRecurrencePattern(p.Interval, days, first)
	case calendar.RecurrenceAbsoluteMonthly:
		pattern, err = calendar.NewAbsoluteMonthlyRecurrencePattern(p.Interval, p.DayOfMonth)
	case calendar.RecurrenceRelativeMonthly:
		pattern, err = calendar.NewRelativeMonthlyRecurrencePattern(p.Interval, index, days)
	case calendar.RecurrenceAbsoluteYearly:
		pattern, err = calendar.NewAbsoluteYearlyRecurrencePattern(p.Interval, p.Month, p.DayOfMonth)
	case calendar.RecurrenceRelativeYearly:
		pattern, err = calendar.NewRelativeYearlyRecurrencePattern(p.Interval, p.Month, index, days)
	default:
		return calendar.RecurrencePattern{}, transport.ErrInvalidRecord
	}
	if err != nil {
		return calendar.RecurrencePattern{}, transport.ErrInvalidRecord
	}
	return pattern, nil
}

func (r WireRecurrenceRange) toDomain() (calendar.RecurrenceRange, error) {
	startDate, err := parseGraphDate(r.StartDate)
	if err != nil {
		return calendar.RecurrenceRange{}, err
	}
	var span calendar.RecurrenceRange
	switch calendar.RecurrenceRangeType(r.Type) {
	case calendar.RecurrenceRangeNoEnd:
		span, err = calendar.NewNoEndRecurrenceRange(startDate, r.RecurrenceTimeZone)
	case calendar.RecurrenceRangeEndDate:
		var endDate calendar.Date
		if endDate, err = parseGraphDate(r.EndDate); err != nil {
			return calendar.RecurrenceRange{}, err
		}
		span, err = calendar.NewEndDateRecurrenceRange(startDate, endDate, r.RecurrenceTimeZone)
	case calendar.RecurrenceRangeNumbered:
		span, err = calendar.NewNumberedRecurrenceRange(startDate, r.NumberOfOccurrences, r.RecurrenceTimeZone)
	default:
		return calendar.RecurrenceRange{}, transport.ErrInvalidRecord
	}
	if err != nil {
		return calendar.RecurrenceRange{}, transport.ErrInvalidRecord
	}
	return span, nil
}

func parseGraphDate(value string) (calendar.Date, error) {
	parsed, err := time.Parse(graphDateLayout, value)
	if err != nil {
		return calendar.Date{}, transport.ErrInvalidRecord
	}
	return calendar.DateOf(parsed), nil
}

func parseGraphWeekday(name string) (time.Weekday, bool) {
	index := slices.Index(graphWeekdayNames[:], name)
	return time.Weekday(index), index >= 0
}

func parseGraphWeekdays(names []string) ([]time.Weekday, error) {
	days := make([]time.Weekday, 0, len(names))
	for _, name := range names {
		day, ok := parseGraphWeekday(name)
		if !ok {
			return nil, transport.ErrInvalidRecord
		}
		days = append(days, day)
	}
	return days, nil
}

// wireRecurrenceOut is the patternedRecurrence of a write payload. Only the
// fields the pattern and range type use are sent.
type wireRecurrenceOut struct {
	Pattern wirePatternOut `json:"pattern"`
	Range   wireRangeOut   `json:"range"`
}

type wirePatternOut struct {
	Type           string   `json:"type"`
	Interval       int      `json:"interval"`
	DaysOfWeek     []string `json:"daysOfWeek,omitempty"`
	FirstDayOfWeek string   `json:"firstDayOfWeek,omitempty"`
	DayOfMonth     int      `json:"dayOfMonth,omitempty"`
	Month          int      `json:"month,omitempty"`
	Index          string   `json:"index,omitempty"`
}

type wireRangeOut struct {
	Type                string `json:"type"`
	StartDate           string `json:"startDate"`
	EndDate             string `json:"endDate,omitempty"`
	NumberOfOccurrences int    `json:"numberOfOccurrences,omitempty"`
	RecurrenceTimeZone  string `json:"recurrenceTimeZone"`
}

func encodeRecurrence(recurrence calendar.Recurrence) wireRecurrenceOut {
	pattern, span := recurrence.Pattern(), recurrence.Range()
	out := wireRecurrenceOut{
		Pattern: wirePatternOut{
			Type:       string(pattern.Type()),
			Interval:   pattern.Interval(),
			DayOfMonth: pattern.DayOfMonth(),
			Month:      pattern.Month(),
			Index:      string(pattern.Index()),
		},
		Range: wireRangeOut{
			Type:               string(span.Type()),
			StartDate:          span.StartDate().String(),
			RecurrenceTimeZone: span.TimeZone(),
		},
	}
	for _, day := range pattern.DaysOfWeek() {
		out.Pattern.DaysOfWeek = append(out.Pattern.DaysOfWeek, graphWeekdayNames[day])
	}
	if pattern.Type() == calendar.RecurrenceWeekly {
		out.Pattern.FirstDayOfWeek = graphWeekdayNames[pattern.FirstDayOfWeek()]
	}
	if endDate, ok := span.EndDate(); ok {
		out.Range.EndDate = endDate.String()
	}
	if occurrences, ok := span.Occurrences(); ok {
		out.Range.NumberOfOccurrences = occurrences
	}
	return out
}
