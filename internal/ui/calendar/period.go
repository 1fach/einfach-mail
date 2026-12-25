package calendar

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const utcZoneLabel = "UTC"

// fallbackDate lies in the first full week and month of the Unix epoch,
// whatever day the week starts on. Its period is used when no other can be
// represented.
var fallbackDate = components.Date{Year: 1970, Month: time.January, Day: 8}

type PeriodKind int

const (
	PeriodDay PeriodKind = iota
	PeriodWorkWeek
	PeriodWeek
	PeriodMonth
)

// periodLabels are in PeriodKind order.
var periodLabels = []string{"Day", "Work week", "Week", "Month"}

func (k PeriodKind) String() string { return periodLabels[k] }

var periodNames = []string{"day", "work week", "week", "month"}

func (k PeriodKind) noun() string { return periodNames[k] }

const workWeekDays = 5

// startOf takes a work week from the Monday of date's Monday-first week, so a
// weekend belongs to the work week just ended.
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

// shift keeps a month's day, or takes the last day of a shorter month, so the
// person stays near where they were.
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

// CalendarPeriod holds the fixed view reference that the workflow syncs and
// caches for exactly its days.
type CalendarPeriod struct {
	kind  PeriodKind
	start components.Date
	first time.Weekday
	zone  zoneChoice
	view  domaincalendar.ViewReference
}

// zoneChoice's label is the IANA name that events created in the zone carry.
type zoneChoice struct {
	location    *time.Location
	label       string
	utcFallback bool
}

// periodForZone falls back to UTC for a zone without an IANA name, so that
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

// newCalendarPeriod needs start to be the first day of a period of kind.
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

func (p CalendarPeriod) WithStart(start components.Date) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), p.kind, start, p.zone, p.first)
}

func (p CalendarPeriod) Containing(date components.Date, first time.Weekday) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), p.kind, p.kind.startOf(date, first), p.zone, first)
}

func (p CalendarPeriod) OfKind(kind PeriodKind, date components.Date) (CalendarPeriod, bool) {
	return newCalendarPeriod(p.view.AccountID(), kind, kind.startOf(date, p.first), p.zone, p.first)
}

func (p CalendarPeriod) Kind() PeriodKind { return p.kind }

func (p CalendarPeriod) Start() components.Date { return p.start }

func (p CalendarPeriod) FirstWeekday() time.Weekday { return p.first }

func (p CalendarPeriod) Zone() *time.Location { return p.zone.location }

func (p CalendarPeriod) ZoneLabel() string { return p.zone.label }

func (p CalendarPeriod) IsUTCFallback() bool { return p.zone.utcFallback }

func (p CalendarPeriod) View() domaincalendar.ViewReference { return p.view }

func (p CalendarPeriod) Days() []components.Date {
	days := make([]components.Date, p.kind.length(p.start))
	for i := range days {
		days[i] = p.start.AddDays(i)
	}
	return days
}

func (p CalendarPeriod) Last() components.Date { return p.start.AddDays(p.kind.length(p.start) - 1) }

func (p CalendarPeriod) miniMonth() components.Date {
	if p.kind == PeriodWeek || p.kind == PeriodWorkWeek {
		return monthOfWeek(p.start)
	}
	return firstOfMonth(p.start)
}

func (p CalendarPeriod) Contains(date components.Date) bool {
	return compareDates(p.start, date) <= 0 && compareDates(date, p.Last()) <= 0
}

// viewForDays runs from local midnight to local midnight, so a period across a
// daylight-saving change is an hour shorter or longer.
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

// ianaZoneName handles the system zone, which Go names "Local": its IANA name
// comes from TZ or the /etc/localtime link.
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

func weekStart(date components.Date, first time.Weekday) components.Date {
	offset := (int(weekday(date)) - int(first) + 7) % 7
	return date.AddDays(-offset)
}

func weekday(date components.Date) time.Weekday { return noonUTC(date).Weekday() }

func noonUTC(date components.Date) time.Time {
	return time.Date(date.Year, date.Month, date.Day, 12, 0, 0, 0, time.UTC)
}

// localMidnight is the first instant of the local day of date. Every view and
// the range it asks for take the start of a day from here. A clock change at
// midnight moves it. The day starts at 01:00 when 00:00 is skipped, and at the
// first 00:00 when it comes twice. A day that is skipped whole starts where the
// next one does.
func localMidnight(date components.Date, zone *time.Location) time.Time {
	// time.Date cannot say it. For a repeated 00:00 it may name the second one,
	// and for a skipped 00:00 an instant of the day before. No zone is a day
	// away from UTC, so the day starts within a day of its UTC midnight.
	from := time.Date(date.Year, date.Month, date.Day, 0, 0, 0, 0, time.UTC).Add(-24 * time.Hour)
	const searched = 48 * 60 * 60
	seconds := sort.Search(searched, func(i int) bool {
		local := components.DateOf(from.Add(time.Duration(i) * time.Second).In(zone))
		return compareDates(local, date) >= 0
	})
	return from.Add(time.Duration(seconds) * time.Second).In(zone)
}

func compareDates(a, b components.Date) int { return noonUTC(a).Compare(noonUTC(b)) }

func dateKey(date components.Date) string {
	return fmt.Sprintf("%04d-%02d-%02d", date.Year, int(date.Month), date.Day)
}

func toDomainDate(date components.Date) (domaincalendar.Date, error) {
	return domaincalendar.NewDate(date.Year, date.Month, date.Day)
}

func fromDomainDate(date domaincalendar.Date) components.Date {
	return components.Date{Year: date.Year(), Month: date.Month(), Day: date.Day()}
}

func firstOfMonth(date components.Date) components.Date {
	return components.Date{Year: date.Year, Month: date.Month, Day: 1}
}

func addMonths(date components.Date, months int) components.Date {
	return components.DateOf(time.Date(date.Year, date.Month+time.Month(months), 1, 12, 0, 0, 0, time.UTC))
}

func daysInMonth(date components.Date) int {
	return time.Date(date.Year, date.Month+1, 0, 12, 0, 0, 0, time.UTC).Day()
}
