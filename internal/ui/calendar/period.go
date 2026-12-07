package calendar

import (
	"fmt"
	"os"
	"strings"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// utcZoneLabel names the zone of a period shown in UTC.
const utcZoneLabel = "UTC"

// fallbackDate lies in the first full week and month of the Unix epoch,
// whatever day the week starts on. Its period is used when no other period can
// be represented.
var fallbackDate = components.Date{Year: 1970, Month: time.January, Day: 8}

// PeriodKind is how many days the calendar shows at once.
type PeriodKind int

// Periods, in switcher order.
const (
	PeriodDay PeriodKind = iota
	PeriodWorkWeek
	PeriodWeek
	PeriodMonth
)

// periodLabels are the switcher segments, in PeriodKind order.
var periodLabels = []string{"Day", "Work week", "Week", "Month"}

// String returns the period's switcher label, such as "Work week".
func (k PeriodKind) String() string { return periodLabels[k] }

// periodNames fills the commands and messages that name the period: the
// lower-case noun, as in "Previous work week" and "Rebuild this work week".
var periodNames = []string{"day", "work week", "week", "month"}

// noun returns the period's lower-case name.
func (k PeriodKind) noun() string { return periodNames[k] }

// workWeekDays is the length of the work week, Monday to Friday.
const workWeekDays = 5

// startOf returns the first date of the period of this kind that contains
// date. A week starts on first, a work week on the Monday of date's
// Monday-first week (a weekend belongs to the work week just ended), and a
// month on its first day.
func (k PeriodKind) startOf(date components.Date, first time.Weekday) components.Date {
	switch k {
	case PeriodDay:
		return date
	case PeriodWorkWeek:
		return weekStart(date, time.Monday)
	case PeriodMonth:
		return firstOfMonth(date)
	default:
		return weekStart(date, first)
	}
}

// length returns the number of days of the period of this kind that starts on
// start.
func (k PeriodKind) length(start components.Date) int {
	switch k {
	case PeriodDay:
		return 1
	case PeriodWorkWeek:
		return workWeekDays
	case PeriodMonth:
		return daysInMonth(start)
	default:
		return 7
	}
}

// shift returns date moved by count periods, back for a negative count. A
// month keeps the day of the month, or the month's last day when it is
// shorter, so the person stays near where they were.
func (k PeriodKind) shift(date components.Date, count int) components.Date {
	switch k {
	case PeriodDay:
		return date.AddDays(count)
	case PeriodMonth:
		target := addMonths(date, count)
		target.Day = min(date.Day, daysInMonth(target))
		return target
	default:
		return date.AddDays(7 * count)
	}
}

// CalendarPeriod is the days an account's calendar shows at once, in a time
// zone: one day, the Monday-to-Friday work week, a seven-day week that starts
// on a weekday the region chooses, or a month. It holds the fixed view
// reference that the workflow syncs and caches for exactly those days.
type CalendarPeriod struct {
	kind  PeriodKind
	start components.Date
	first time.Weekday
	zone  zoneChoice
	view  domaincalendar.ViewReference
}

// CalendarWeek is the name the seven-day period had before the calendar
// showed other periods.
type CalendarWeek = CalendarPeriod

// zoneChoice is the zone a period is measured in and the IANA name events
// created in it carry.
type zoneChoice struct {
	location    *time.Location
	label       string
	utcFallback bool
}

// periodForZone returns the period of kind containing date in zone, whose
// weeks start on first. A zone without an IANA name falls back to UTC so that
// every created event names a zone the provider understands.
func periodForZone(
	kind PeriodKind,
	accountID domainshared.AccountID,
	date components.Date,
	zone *time.Location,
	first time.Weekday,
) CalendarPeriod {
	utc := zoneChoice{location: time.UTC, label: utcZoneLabel, utcFallback: true}
	choice := utc
	if label, ok := ianaZoneName(zone); ok {
		choice = zoneChoice{location: zone, label: label}
	}
	if period, ok := newCalendarPeriod(accountID, kind, kind.startOf(date, first), choice, first); ok {
		return period
	}
	period, _ := newCalendarPeriod(accountID, kind, kind.startOf(fallbackDate, first), utc, first)
	return period
}

// newCalendarPeriod builds the period of kind that starts on start, which must
// be the first day of such a period.
func newCalendarPeriod(
	accountID domainshared.AccountID,
	kind PeriodKind,
	start components.Date,
	zone zoneChoice,
	first time.Weekday,
) (CalendarPeriod, bool) {
	if kind.startOf(start, first) != start {
		return CalendarPeriod{}, false
	}
	view, ok := viewForDays(accountID, start, kind.length(start), zone.location)
	if !ok {
		return CalendarPeriod{}, false
	}
	return CalendarPeriod{kind: kind, start: start, first: first, zone: zone, view: view}, true
}

// WithStart returns the period of the same kind, account, zone and first
// weekday that starts on start.
func (p CalendarPeriod) WithStart(start components.Date) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), p.kind, start, p.zone, p.first)
}

// Containing returns the period of the same kind, account and zone that
// contains date, whose weeks start on first. That may differ from this
// period's first weekday when the region changed.
func (p CalendarPeriod) Containing(date components.Date, first time.Weekday) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), p.kind, p.kind.startOf(date, first), p.zone, first)
}

// OfKind returns the period of another kind that contains date.
func (p CalendarPeriod) OfKind(kind PeriodKind, date components.Date) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), kind, kind.startOf(date, p.first), p.zone, p.first)
}

// Kind returns how many days the period covers.
func (p CalendarPeriod) Kind() PeriodKind { return p.kind }

// Start returns the first date of the period.
func (p CalendarPeriod) Start() components.Date { return p.start }

// FirstWeekday returns the weekday weeks start on.
func (p CalendarPeriod) FirstWeekday() time.Weekday { return p.first }

// Zone returns the time zone the period's days are measured in.
func (p CalendarPeriod) Zone() *time.Location { return p.zone.location }

// ZoneLabel returns the IANA name of the period's zone.
func (p CalendarPeriod) ZoneLabel() string { return p.zone.label }

// IsUTCFallback reports whether the system zone was unavailable and the period
// is shown in UTC instead.
func (p CalendarPeriod) IsUTCFallback() bool { return p.zone.utcFallback }

// View returns the fixed view reference of the period.
func (p CalendarPeriod) View() domaincalendar.ViewReference { return p.view }

// Days returns the dates of the period, first day first.
func (p CalendarPeriod) Days() []components.Date {
	days := make([]components.Date, p.kind.length(p.start))
	for i := range days {
		days[i] = p.start.AddDays(i)
	}
	return days
}

// Last returns the last date of the period.
func (p CalendarPeriod) Last() components.Date { return p.start.AddDays(p.kind.length(p.start) - 1) }

// miniMonth returns the first day of the month the mini month shows for the
// period: a week's mostly-covered month, else the month of its first day.
func (p CalendarPeriod) miniMonth() components.Date {
	if p.kind == PeriodWeek || p.kind == PeriodWorkWeek {
		return monthOfWeek(p.start)
	}
	return firstOfMonth(p.start)
}

// Contains reports whether date is one of the period's days.
func (p CalendarPeriod) Contains(date components.Date) bool {
	return compareDates(p.start, date) <= 0 && compareDates(date, p.Last()) <= 0
}

// viewForDays returns the view of the days local days that start on start.
// Its instants are the local midnights of start and of the day after the
// period's last, so a period across a daylight-saving change is an hour
// shorter or longer.
func viewForDays(
	accountID domainshared.AccountID,
	start components.Date,
	days int,
	zone *time.Location,
) (domaincalendar.ViewReference, bool) {
	end := start.AddDays(days)
	startDate, err := toDomainDate(start)
	if err != nil {
		return domaincalendar.ViewReference{}, false
	}
	endDate, err := toDomainDate(end)
	if err != nil {
		return domaincalendar.ViewReference{}, false
	}
	viewRange, err := domaincalendar.NewViewRange(
		localMidnight(start, zone).UTC(),
		localMidnight(end, zone).UTC(),
		startDate,
		endDate,
	)
	if err != nil {
		return domaincalendar.ViewReference{}, false
	}
	return domaincalendar.NewViewReference(accountID, viewRange), true
}

// ianaZoneName returns the IANA name of zone. Go names the system zone
// "Local"; its IANA name then comes from TZ or the /etc/localtime link.
func ianaZoneName(zone *time.Location) (string, bool) {
	if zone == nil {
		return "", false
	}
	if zone != time.Local {
		name := zone.String()
		return name, name != "" && name != "Local"
	}
	if tz := strings.TrimPrefix(os.Getenv("TZ"), ":"); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz, true
		}
	}
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return "", false
	}
	_, after, found := strings.Cut(target, "zoneinfo/")
	return after, found && after != ""
}

// weekStart returns the date on or before date that falls on first.
func weekStart(date components.Date, first time.Weekday) components.Date {
	offset := (int(weekday(date)) - int(first) + 7) % 7
	return date.AddDays(-offset)
}

// weekday returns the day of the week of date.
func weekday(date components.Date) time.Weekday { return noonUTC(date).Weekday() }

// noonUTC returns date at noon UTC, a time that exists on every date.
func noonUTC(date components.Date) time.Time {
	return time.Date(date.Year, date.Month, date.Day, 12, 0, 0, 0, time.UTC)
}

// localMidnight returns the instant date starts in zone.
func localMidnight(date components.Date, zone *time.Location) time.Time {
	return time.Date(date.Year, date.Month, date.Day, 0, 0, 0, 0, zone)
}

// compareDates returns -1, 0, or +1 when a is before, equal to, or after b.
func compareDates(a, b components.Date) int { return noonUTC(a).Compare(noonUTC(b)) }

// dateKey writes date as an ISO 8601 key, such as 2030-01-07.
func dateKey(date components.Date) string {
	return fmt.Sprintf("%04d-%02d-%02d", date.Year, int(date.Month), date.Day)
}

// toDomainDate converts a UI date to the domain's date.
func toDomainDate(date components.Date) (domaincalendar.Date, error) {
	return domaincalendar.NewDate(date.Year, date.Month, date.Day)
}

// fromDomainDate converts a domain date to the UI's date.
func fromDomainDate(date domaincalendar.Date) components.Date {
	return components.Date{Year: date.Year(), Month: date.Month(), Day: date.Day()}
}

// firstOfMonth returns the first day of date's month.
func firstOfMonth(date components.Date) components.Date {
	return components.Date{Year: date.Year, Month: date.Month, Day: 1}
}

// addMonths returns the first day of the month months after date's month.
func addMonths(date components.Date, months int) components.Date {
	return components.DateOf(time.Date(date.Year, date.Month+time.Month(months), 1, 12, 0, 0, 0, time.UTC))
}

// daysInMonth returns the number of days of date's month.
func daysInMonth(date components.Date) int {
	return time.Date(date.Year, date.Month+1, 0, 12, 0, 0, 0, time.UTC).Day()
}
