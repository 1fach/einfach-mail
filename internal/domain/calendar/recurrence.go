package calendar

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

// ErrInvalidRecurrence reports a recurrence pattern or range whose values are
// out of bounds or inconsistent with its type.
var ErrInvalidRecurrence = errors.New("calendar recurrence must be a valid pattern and range")

const (
	// MinRecurrenceInterval is the smallest number of days, weeks, months, or years between occurrences.
	MinRecurrenceInterval = 1
	// MaxRecurrenceInterval is the largest number of days, weeks, months, or years between occurrences.
	MaxRecurrenceInterval = 999
	// MinRecurrenceOccurrences is the smallest occurrence count of a numbered range.
	MinRecurrenceOccurrences = 1
	// MaxRecurrenceOccurrences is the largest occurrence count of a numbered range.
	MaxRecurrenceOccurrences = 999
)

// RecurrencePatternType is how often a recurring series repeats. The values
// are the Microsoft Graph patternedRecurrence pattern types.
type RecurrencePatternType string

const (
	// RecurrenceDaily repeats every interval days.
	RecurrenceDaily RecurrencePatternType = "daily"
	// RecurrenceWeekly repeats on chosen weekdays every interval weeks.
	RecurrenceWeekly RecurrencePatternType = "weekly"
	// RecurrenceAbsoluteMonthly repeats on one day of the month every interval months.
	RecurrenceAbsoluteMonthly RecurrencePatternType = "absoluteMonthly"
	// RecurrenceRelativeMonthly repeats on the nth weekday of the month every interval months.
	RecurrenceRelativeMonthly RecurrencePatternType = "relativeMonthly"
	// RecurrenceAbsoluteYearly repeats on one date every interval years.
	RecurrenceAbsoluteYearly RecurrencePatternType = "absoluteYearly"
	// RecurrenceRelativeYearly repeats on the nth weekday of one month every interval years.
	RecurrenceRelativeYearly RecurrencePatternType = "relativeYearly"
)

// RecurrenceWeekIndex is which weekday of a month a relative pattern selects.
type RecurrenceWeekIndex string

const (
	// WeekIndexFirst selects the first matching weekday of the month.
	WeekIndexFirst RecurrenceWeekIndex = "first"
	// WeekIndexSecond selects the second matching weekday of the month.
	WeekIndexSecond RecurrenceWeekIndex = "second"
	// WeekIndexThird selects the third matching weekday of the month.
	WeekIndexThird RecurrenceWeekIndex = "third"
	// WeekIndexFourth selects the fourth matching weekday of the month.
	WeekIndexFourth RecurrenceWeekIndex = "fourth"
	// WeekIndexLast selects the last matching weekday of the month.
	WeekIndexLast RecurrenceWeekIndex = "last"
)

func (i RecurrenceWeekIndex) valid() bool {
	switch i {
	case WeekIndexFirst, WeekIndexSecond, WeekIndexThird, WeekIndexFourth, WeekIndexLast:
		return true
	default:
		return false
	}
}

func validWeekday(day time.Weekday) bool { return day >= time.Sunday && day <= time.Saturday }

func validInterval(interval int) bool {
	return interval >= MinRecurrenceInterval && interval <= MaxRecurrenceInterval
}

// weekdaySet holds weekdays as one bit each, which sorts and deduplicates
// them and keeps patterns comparable with ==.
type weekdaySet uint8

// newWeekdaySet returns the set of days, or false when there are none or one
// is not a weekday.
func newWeekdaySet(days []time.Weekday) (weekdaySet, bool) {
	var set weekdaySet
	for _, day := range days {
		if !validWeekday(day) {
			return 0, false
		}
		set |= 1 << day
	}
	return set, set != 0
}

// days returns the weekdays in order from Sunday.
func (s weekdaySet) days() []time.Weekday {
	var days []time.Weekday
	for day := time.Sunday; day <= time.Saturday; day++ {
		if s&(1<<day) != 0 {
			days = append(days, day)
		}
	}
	return days
}

// maxDaysInMonth is the most days month ever has, counting February in a leap year.
func maxDaysInMonth(month int) int {
	return time.Date(2028, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// RecurrencePattern is how a recurring series repeats, as one of the six
// Microsoft Graph pattern types with the fields that type needs.
type RecurrencePattern struct {
	kind           RecurrencePatternType
	interval       int
	daysOfWeek     weekdaySet
	firstDayOfWeek time.Weekday
	dayOfMonth     int
	month          int
	index          RecurrenceWeekIndex
}

// NewDailyRecurrencePattern repeats every interval days.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999.
func NewDailyRecurrencePattern(interval int) (RecurrencePattern, error) {
	if !validInterval(interval) {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{kind: RecurrenceDaily, interval: interval}, nil
}

// NewWeeklyRecurrencePattern repeats on days every interval weeks, with weeks
// starting on firstDayOfWeek. Days are sorted and deduplicated.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999, days holds at
// least one weekday, and firstDayOfWeek is a weekday.
func NewWeeklyRecurrencePattern(
	interval int,
	days []time.Weekday,
	firstDayOfWeek time.Weekday,
) (RecurrencePattern, error) {
	weekdays, ok := newWeekdaySet(days)
	if !validInterval(interval) || !ok || !validWeekday(firstDayOfWeek) {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{
		kind: RecurrenceWeekly, interval: interval, daysOfWeek: weekdays, firstDayOfWeek: firstDayOfWeek,
	}, nil
}

// NewAbsoluteMonthlyRecurrencePattern repeats on dayOfMonth every interval months.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999 and dayOfMonth is 1 to 31.
func NewAbsoluteMonthlyRecurrencePattern(interval, dayOfMonth int) (RecurrencePattern, error) {
	if !validInterval(interval) || dayOfMonth < 1 || dayOfMonth > 31 {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{kind: RecurrenceAbsoluteMonthly, interval: interval, dayOfMonth: dayOfMonth}, nil
}

// NewRelativeMonthlyRecurrencePattern repeats on the index-th of days every interval months.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999, index is
// known, and days holds at least one weekday.
func NewRelativeMonthlyRecurrencePattern(
	interval int,
	index RecurrenceWeekIndex,
	days []time.Weekday,
) (RecurrencePattern, error) {
	weekdays, ok := newWeekdaySet(days)
	if !validInterval(interval) || !index.valid() || !ok {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{
		kind: RecurrenceRelativeMonthly, interval: interval, index: index, daysOfWeek: weekdays,
	}, nil
}

// NewAbsoluteYearlyRecurrencePattern repeats on dayOfMonth of month every interval years.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999, month is 1 to
// 12, and dayOfMonth exists in month; February 29 is allowed.
func NewAbsoluteYearlyRecurrencePattern(interval, month, dayOfMonth int) (RecurrencePattern, error) {
	if !validInterval(interval) || month < 1 || month > 12 || dayOfMonth < 1 || dayOfMonth > maxDaysInMonth(month) {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{
		kind: RecurrenceAbsoluteYearly, interval: interval, month: month, dayOfMonth: dayOfMonth,
	}, nil
}

// NewRelativeYearlyRecurrencePattern repeats on the index-th of days in month every interval years.
//
// It returns ErrInvalidRecurrence unless interval is 1 to 999, month is 1 to
// 12, index is known, and days holds at least one weekday.
func NewRelativeYearlyRecurrencePattern(
	interval, month int,
	index RecurrenceWeekIndex,
	days []time.Weekday,
) (RecurrencePattern, error) {
	weekdays, ok := newWeekdaySet(days)
	if !validInterval(interval) || month < 1 || month > 12 || !index.valid() || !ok {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{
		kind: RecurrenceRelativeYearly, interval: interval, month: month, index: index, daysOfWeek: weekdays,
	}, nil
}

// Type returns the pattern type; the zero pattern has an empty type.
func (p RecurrencePattern) Type() RecurrencePatternType { return p.kind }

// Interval returns the number of days, weeks, months, or years between occurrences.
func (p RecurrencePattern) Interval() int { return p.interval }

// DaysOfWeek returns the weekdays, in order from Sunday, of a weekly or relative pattern.
func (p RecurrencePattern) DaysOfWeek() []time.Weekday { return p.daysOfWeek.days() }

// FirstDayOfWeek returns the first day of the week of a weekly pattern.
func (p RecurrencePattern) FirstDayOfWeek() time.Weekday { return p.firstDayOfWeek }

// DayOfMonth returns the day of the month of an absolute pattern.
func (p RecurrencePattern) DayOfMonth() int { return p.dayOfMonth }

// Month returns the month, 1 to 12, of a yearly pattern.
func (p RecurrencePattern) Month() int { return p.month }

// Index returns which weekday of the month a relative pattern selects.
func (p RecurrencePattern) Index() RecurrenceWeekIndex { return p.index }

// IsZero reports whether p is the zero value, which is not a valid pattern.
func (p RecurrencePattern) IsZero() bool { return p.kind == "" }

// Equal reports whether both patterns repeat identically.
func (p RecurrencePattern) Equal(other RecurrencePattern) bool { return p == other }

func (RecurrencePattern) String() string { return "RecurrencePattern(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (p RecurrencePattern) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// RecurrenceRangeType is when a recurring series ends. The values are the
// Microsoft Graph patternedRecurrence range types.
type RecurrenceRangeType string

const (
	// RecurrenceRangeNoEnd repeats forever.
	RecurrenceRangeNoEnd RecurrenceRangeType = "noEnd"
	// RecurrenceRangeEndDate repeats until an end date.
	RecurrenceRangeEndDate RecurrenceRangeType = "endDate"
	// RecurrenceRangeNumbered repeats a fixed number of times.
	RecurrenceRangeNumbered RecurrenceRangeType = "numbered"
)

// validRecurrenceTimeZone accepts an IANA or Windows zone name. Windows names
// such as "W. Europe Standard Time" hold plain spaces that TimeZoneID rejects.
func validRecurrenceTimeZone(zone string) bool {
	if zone == "" || len(zone) > maxTimeZoneIDBytes || strings.TrimSpace(zone) != zone {
		return false
	}
	return !strings.ContainsFunc(zone, func(character rune) bool {
		return unicode.IsControl(character) || (unicode.IsSpace(character) && character != ' ')
	})
}

// RecurrenceRange is the dates a recurring series covers and the zone in which
// the series' local wall-clock time stays fixed.
type RecurrenceRange struct {
	kind        RecurrenceRangeType
	startDate   Date
	endDate     Date
	occurrences int
	timeZone    string
}

func newRecurrenceRange(kind RecurrenceRangeType, startDate Date, timeZone string) (RecurrenceRange, error) {
	if startDate.IsZero() || !validRecurrenceTimeZone(timeZone) {
		return RecurrenceRange{}, ErrInvalidRecurrence
	}
	return RecurrenceRange{kind: kind, startDate: startDate, timeZone: timeZone}, nil
}

// NewNoEndRecurrenceRange repeats from startDate forever.
//
// It returns ErrInvalidRecurrence for a zero date or a time-zone name that is
// empty, longer than 255 bytes, or holds control or non-space whitespace characters.
func NewNoEndRecurrenceRange(startDate Date, timeZone string) (RecurrenceRange, error) {
	return newRecurrenceRange(RecurrenceRangeNoEnd, startDate, timeZone)
}

// NewEndDateRecurrenceRange repeats from startDate until endDate, inclusive.
//
// It returns ErrInvalidRecurrence when endDate is before startDate, plus the
// cases of NewNoEndRecurrenceRange.
func NewEndDateRecurrenceRange(startDate, endDate Date, timeZone string) (RecurrenceRange, error) {
	recurrenceRange, err := newRecurrenceRange(RecurrenceRangeEndDate, startDate, timeZone)
	if err != nil || endDate.Compare(startDate) < 0 {
		return RecurrenceRange{}, ErrInvalidRecurrence
	}
	recurrenceRange.endDate = endDate
	return recurrenceRange, nil
}

// NewNumberedRecurrenceRange repeats from startDate for a fixed number of occurrences.
//
// It returns ErrInvalidRecurrence unless occurrences is 1 to 999, plus the
// cases of NewNoEndRecurrenceRange.
func NewNumberedRecurrenceRange(startDate Date, occurrences int, timeZone string) (RecurrenceRange, error) {
	recurrenceRange, err := newRecurrenceRange(RecurrenceRangeNumbered, startDate, timeZone)
	if err != nil || occurrences < MinRecurrenceOccurrences || occurrences > MaxRecurrenceOccurrences {
		return RecurrenceRange{}, ErrInvalidRecurrence
	}
	recurrenceRange.occurrences = occurrences
	return recurrenceRange, nil
}

// Type returns the range type; the zero range has an empty type.
func (r RecurrenceRange) Type() RecurrenceRangeType { return r.kind }

// StartDate returns the local date of the first occurrence.
func (r RecurrenceRange) StartDate() Date { return r.startDate }

// EndDate returns the last local date of an end-date range.
func (r RecurrenceRange) EndDate() (Date, bool) { return r.endDate, r.kind == RecurrenceRangeEndDate }

// Occurrences returns the occurrence count of a numbered range.
func (r RecurrenceRange) Occurrences() (int, bool) {
	return r.occurrences, r.kind == RecurrenceRangeNumbered
}

// TimeZone returns the zone name that fixes the series' local wall-clock time, unmapped.
func (r RecurrenceRange) TimeZone() string { return r.timeZone }

// IsZero reports whether r is the zero value, which is not a valid range.
func (r RecurrenceRange) IsZero() bool { return r.kind == "" }

// Equal reports whether both ranges cover the same dates in the same zone.
func (r RecurrenceRange) Equal(other RecurrenceRange) bool { return r == other }

func (RecurrenceRange) String() string { return "RecurrenceRange(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r RecurrenceRange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// Recurrence is a recurring series' pattern and range.
type Recurrence struct {
	pattern RecurrencePattern
	span    RecurrenceRange
}

// NewRecurrence combines a pattern and a range.
//
// It returns ErrInvalidRecurrence when either is the zero value.
func NewRecurrence(pattern RecurrencePattern, span RecurrenceRange) (Recurrence, error) {
	if pattern.IsZero() || span.IsZero() {
		return Recurrence{}, ErrInvalidRecurrence
	}
	return Recurrence{pattern: pattern, span: span}, nil
}

// Pattern returns how the series repeats.
func (r Recurrence) Pattern() RecurrencePattern { return r.pattern }

// Range returns the dates and zone the series covers.
func (r Recurrence) Range() RecurrenceRange { return r.span }

// IsZero reports whether r is the zero value, which is not a valid recurrence.
func (r Recurrence) IsZero() bool { return r.pattern.IsZero() }

// Equal reports whether both recurrences repeat identically over the same range.
func (r Recurrence) Equal(other Recurrence) bool {
	return r.pattern.Equal(other.pattern) && r.span.Equal(other.span)
}

// MatchesConfirmed reports whether other is the same recurrence as r once a
// provider has stored it. It differs from Equal only in the zone, where an IANA
// name and its Windows time zone ID count as the same, because Microsoft Graph
// returns Windows IDs for series written with IANA names.
func (r Recurrence) MatchesConfirmed(other Recurrence) bool {
	return r.pattern.Equal(other.pattern) &&
		r.span.kind == other.span.kind &&
		r.span.startDate == other.span.startDate &&
		r.span.endDate == other.span.endDate &&
		r.span.occurrences == other.span.occurrences &&
		SameTimeZone(r.span.timeZone, other.span.timeZone)
}

func (Recurrence) String() string { return "Recurrence(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r Recurrence) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }
