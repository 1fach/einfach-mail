// Package calendar holds provider-independent calendar occurrence, view,
// creation, and edit values.
//
// Timed values are UTC instants. All-day values are calendar dates that must
// never be time-zone converted. Subjects, locations, time-zone identifiers,
// event IDs, versions, and times are private values; every type that holds
// one implements fmt.Formatter so that fmt output never includes them.
package calendar

import (
	"cmp"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalidDate reports a year, month, and day that name no calendar date.
	ErrInvalidDate = errors.New("calendar date does not exist")
	// ErrInvalidClockTime reports an hour, minute, or second outside a day.
	ErrInvalidClockTime = errors.New("clock time must be within one day")
)

// Date is a calendar date without a time or time zone.
type Date struct {
	year  int
	month time.Month
	day   int
}

// NewDate returns the date, or ErrInvalidDate when it does not exist.
func NewDate(year int, month time.Month, day int) (Date, error) {
	date := DateOf(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
	if date != (Date{year: year, month: month, day: day}) {
		return Date{}, ErrInvalidDate
	}
	return date, nil
}

// DateOf returns the date of t's wall clock in t's own location.
func DateOf(t time.Time) Date {
	year, month, day := t.Date()
	return Date{year: year, month: month, day: day}
}

// Year returns the year.
func (d Date) Year() int { return d.year }

// Month returns the month.
func (d Date) Month() time.Month { return d.month }

// Day returns the day of the month.
func (d Date) Day() int { return d.day }

// IsZero reports whether d is the zero value, which names no calendar date.
func (d Date) IsZero() bool { return d == Date{} }

// Compare returns -1, 0, or +1 when d is before, equal to, or after other.
func (d Date) Compare(other Date) int {
	return cmp.Or(
		cmp.Compare(d.year, other.year),
		cmp.Compare(d.month, other.month),
		cmp.Compare(d.day, other.day),
	)
}

// MidnightUTC returns the instant at which d starts in UTC.
func (d Date) MidnightUTC() time.Time {
	return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC)
}

// String returns the ISO 8601 form, such as 2030-01-07.
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.year, int(d.month), d.day)
}

// LocalDateTime is a wall-clock date and time without a time zone, as a user
// entered it.
type LocalDateTime struct {
	date  Date
	clock time.Duration
}

// NewLocalDateTime returns date at the given wall-clock time.
//
// It returns ErrInvalidClockTime unless hour is 0-23 and minute and second are 0-59.
func NewLocalDateTime(date Date, hour, minute, second int) (LocalDateTime, error) {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 {
		return LocalDateTime{}, ErrInvalidClockTime
	}
	return LocalDateTime{date: date, clock: clockDuration(hour, minute, second)}, nil
}

func clockDuration(hour, minute, second int) time.Duration {
	return time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(second)*time.Second
}

// Date returns the wall-clock date.
func (l LocalDateTime) Date() Date { return l.date }

// Compare returns -1, 0, or +1 when l is before, equal to, or after other.
func (l LocalDateTime) Compare(other LocalDateTime) int {
	return cmp.Or(l.date.Compare(other.date), cmp.Compare(l.clock, other.clock))
}

// AssumeUTC returns the instant whose UTC wall clock equals l.
func (l LocalDateTime) AssumeUTC() time.Time {
	return l.date.MidnightUTC().Add(l.clock)
}

// String returns the ISO 8601 form without a zone, such as 2030-01-07T09:30:00.
func (l LocalDateTime) String() string {
	return l.AssumeUTC().Format("2006-01-02T15:04:05.999999999")
}
