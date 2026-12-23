package calendar

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

var ErrInvalidRecurrence = errors.New("calendar recurrence must be a valid pattern and range")

const (
	MinRecurrenceInterval    = 1
	MaxRecurrenceInterval    = 999
	MinRecurrenceOccurrences = 1
	MaxRecurrenceOccurrences = 999
)

// RecurrencePatternType values are the Microsoft Graph patternedRecurrence
// pattern types.
type RecurrencePatternType string

const (
	RecurrenceDaily           RecurrencePatternType = "daily"
	RecurrenceWeekly          RecurrencePatternType = "weekly"
	RecurrenceAbsoluteMonthly RecurrencePatternType = "absoluteMonthly"
	RecurrenceRelativeMonthly RecurrencePatternType = "relativeMonthly"
	RecurrenceAbsoluteYearly  RecurrencePatternType = "absoluteYearly"
	RecurrenceRelativeYearly  RecurrencePatternType = "relativeYearly"
)

// RecurrenceWeekIndex is which matching weekday of a month a relative pattern
// selects.
type RecurrenceWeekIndex string

const (
	WeekIndexFirst  RecurrenceWeekIndex = "first"
	WeekIndexSecond RecurrenceWeekIndex = "second"
	WeekIndexThird  RecurrenceWeekIndex = "third"
	WeekIndexFourth RecurrenceWeekIndex = "fourth"
	WeekIndexLast   RecurrenceWeekIndex = "last"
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

// weekdaySet holds one bit per weekday. That sorts and deduplicates days and
// keeps patterns comparable with ==.
type weekdaySet uint8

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

func (s weekdaySet) days() []time.Weekday {
	var days []time.Weekday
	for day := time.Sunday; day <= time.Saturday; day++ {
		if s&(1<<day) != 0 {
			days = append(days, day)
		}
	}
	return days
}

// maxDaysInMonth uses a leap year, so February has 29 days.
func maxDaysInMonth(month int) int {
	return time.Date(2028, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

type RecurrencePattern struct {
	kind           RecurrencePatternType
	interval       int
	daysOfWeek     weekdaySet
	firstDayOfWeek time.Weekday
	dayOfMonth     int
	month          int
	index          RecurrenceWeekIndex
}

func NewDailyRecurrencePattern(interval int) (RecurrencePattern, error) {
	if !validInterval(interval) {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{kind: RecurrenceDaily, interval: interval}, nil
}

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

func NewAbsoluteMonthlyRecurrencePattern(interval, dayOfMonth int) (RecurrencePattern, error) {
	if !validInterval(interval) || dayOfMonth < 1 || dayOfMonth > 31 {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{kind: RecurrenceAbsoluteMonthly, interval: interval, dayOfMonth: dayOfMonth}, nil
}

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

// NewAbsoluteYearlyRecurrencePattern allows February 29.
func NewAbsoluteYearlyRecurrencePattern(interval, month, dayOfMonth int) (RecurrencePattern, error) {
	if !validInterval(interval) || month < 1 || month > 12 || dayOfMonth < 1 || dayOfMonth > maxDaysInMonth(month) {
		return RecurrencePattern{}, ErrInvalidRecurrence
	}
	return RecurrencePattern{
		kind: RecurrenceAbsoluteYearly, interval: interval, month: month, dayOfMonth: dayOfMonth,
	}, nil
}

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

func (p RecurrencePattern) Type() RecurrencePatternType { return p.kind }

func (p RecurrencePattern) Interval() int { return p.interval }

// DaysOfWeek returns the weekdays in order from Sunday.
func (p RecurrencePattern) DaysOfWeek() []time.Weekday { return p.daysOfWeek.days() }

func (p RecurrencePattern) FirstDayOfWeek() time.Weekday { return p.firstDayOfWeek }

func (p RecurrencePattern) DayOfMonth() int { return p.dayOfMonth }

func (p RecurrencePattern) Month() int { return p.month }

func (p RecurrencePattern) Index() RecurrenceWeekIndex { return p.index }

func (p RecurrencePattern) IsZero() bool { return p.kind == "" }

func (p RecurrencePattern) Equal(other RecurrencePattern) bool { return p == other }

func (RecurrencePattern) String() string { return "RecurrencePattern(" + shared.Redacted + ")" }

func (p RecurrencePattern) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// RecurrenceRangeType values are the Microsoft Graph patternedRecurrence range
// types.
type RecurrenceRangeType string

const (
	RecurrenceRangeNoEnd    RecurrenceRangeType = "noEnd"
	RecurrenceRangeEndDate  RecurrenceRangeType = "endDate"
	RecurrenceRangeNumbered RecurrenceRangeType = "numbered"
)

// validRecurrenceTimeZone accepts IANA and Windows zone names. Windows names
// such as "W. Europe Standard Time" hold spaces, which TimeZoneID rejects.
func validRecurrenceTimeZone(zone string) bool {
	if zone == "" || len(zone) > maxTimeZoneIDBytes || strings.TrimSpace(zone) != zone {
		return false
	}
	return !strings.ContainsFunc(zone, func(character rune) bool {
		return unicode.IsControl(character) || (unicode.IsSpace(character) && character != ' ')
	})
}

// RecurrenceRange is the dates a series covers and the zone in which its local
// wall-clock time stays fixed.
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

func NewNoEndRecurrenceRange(startDate Date, timeZone string) (RecurrenceRange, error) {
	return newRecurrenceRange(RecurrenceRangeNoEnd, startDate, timeZone)
}

// NewEndDateRecurrenceRange includes endDate.
func NewEndDateRecurrenceRange(startDate, endDate Date, timeZone string) (RecurrenceRange, error) {
	recurrenceRange, err := newRecurrenceRange(RecurrenceRangeEndDate, startDate, timeZone)
	if err != nil || endDate.Compare(startDate) < 0 {
		return RecurrenceRange{}, ErrInvalidRecurrence
	}
	recurrenceRange.endDate = endDate
	return recurrenceRange, nil
}

func NewNumberedRecurrenceRange(startDate Date, occurrences int, timeZone string) (RecurrenceRange, error) {
	recurrenceRange, err := newRecurrenceRange(RecurrenceRangeNumbered, startDate, timeZone)
	if err != nil || occurrences < MinRecurrenceOccurrences || occurrences > MaxRecurrenceOccurrences {
		return RecurrenceRange{}, ErrInvalidRecurrence
	}
	recurrenceRange.occurrences = occurrences
	return recurrenceRange, nil
}

func (r RecurrenceRange) Type() RecurrenceRangeType { return r.kind }

func (r RecurrenceRange) StartDate() Date { return r.startDate }

func (r RecurrenceRange) EndDate() (Date, bool) { return r.endDate, r.kind == RecurrenceRangeEndDate }

func (r RecurrenceRange) Occurrences() (int, bool) {
	return r.occurrences, r.kind == RecurrenceRangeNumbered
}

// TimeZone returns the zone name unmapped.
func (r RecurrenceRange) TimeZone() string { return r.timeZone }

func (r RecurrenceRange) IsZero() bool { return r.kind == "" }

func (r RecurrenceRange) Equal(other RecurrenceRange) bool { return r == other }

func (RecurrenceRange) String() string { return "RecurrenceRange(" + shared.Redacted + ")" }

func (r RecurrenceRange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

type Recurrence struct {
	pattern RecurrencePattern
	span    RecurrenceRange
}

func NewRecurrence(pattern RecurrencePattern, span RecurrenceRange) (Recurrence, error) {
	if pattern.IsZero() || span.IsZero() {
		return Recurrence{}, ErrInvalidRecurrence
	}
	return Recurrence{pattern: pattern, span: span}, nil
}

func (r Recurrence) Pattern() RecurrencePattern { return r.pattern }

func (r Recurrence) Range() RecurrenceRange { return r.span }

func (r Recurrence) IsZero() bool { return r.pattern.IsZero() }

func (r Recurrence) Equal(other Recurrence) bool {
	return r.pattern.Equal(other.pattern) && r.span.Equal(other.span)
}

// MatchesConfirmed is like Equal, but treats an IANA zone name and its Windows
// time zone ID as the same. Microsoft Graph returns Windows IDs for series
// written with IANA names.
func (r Recurrence) MatchesConfirmed(other Recurrence) bool {
	return r.pattern.Equal(other.pattern) &&
		r.span.kind == other.span.kind &&
		r.span.startDate == other.span.startDate &&
		r.span.endDate == other.span.endDate &&
		r.span.occurrences == other.span.occurrences &&
		SameTimeZone(r.span.timeZone, other.span.timeZone)
}

func (Recurrence) String() string { return "Recurrence(" + shared.Redacted + ")" }

func (r Recurrence) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }
