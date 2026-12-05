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

// utcZoneLabel names the zone of a week shown in UTC.
const utcZoneLabel = "UTC"

// fallbackDate lies in the first full week of the Unix epoch, whatever day the
// week starts on. Its week is used when no other week can be represented.
var fallbackDate = components.Date{Year: 1970, Month: time.January, Day: 8}

// CalendarWeek is one seven-day week of an account in a time zone, starting on
// a weekday the region chooses, with the fixed view reference that the
// workflow syncs and caches.
type CalendarWeek struct {
	start components.Date
	first time.Weekday
	zone  zoneChoice
	view  domaincalendar.ViewReference
}

// zoneChoice is the zone a week is measured in and the IANA name events
// created in it carry.
type zoneChoice struct {
	location    *time.Location
	label       string
	utcFallback bool
}

// weekForZone returns the week containing date in zone, which starts on first.
// A zone without an IANA name falls back to UTC so that every created event
// names a zone the provider understands.
func weekForZone(
	accountID domainshared.AccountID,
	date components.Date,
	zone *time.Location,
	first time.Weekday,
) CalendarWeek {
	utc := zoneChoice{location: time.UTC, label: utcZoneLabel, utcFallback: true}
	choice := utc
	if label, ok := ianaZoneName(zone); ok {
		choice = zoneChoice{location: zone, label: label}
	}
	if week, ok := newCalendarWeek(accountID, weekStart(date, first), choice, first); ok {
		return week
	}
	week, _ := newCalendarWeek(accountID, weekStart(fallbackDate, first), utc, first)
	return week
}

// newCalendarWeek builds the week that starts on start, which must fall on
// first.
func newCalendarWeek(
	accountID domainshared.AccountID,
	start components.Date,
	zone zoneChoice,
	first time.Weekday,
) (CalendarWeek, bool) {
	if weekday(start) != first {
		return CalendarWeek{}, false
	}
	view, ok := viewForWeek(accountID, start, zone.location)
	if !ok {
		return CalendarWeek{}, false
	}
	return CalendarWeek{start: start, first: first, zone: zone, view: view}, true
}

// WithStart returns the week of the same account, zone and first weekday that
// starts on start.
func (w CalendarWeek) WithStart(start components.Date) (CalendarWeek, bool) {
	return newCalendarWeek(w.view.AccountID(), start, w.zone, w.first)
}

// Containing returns the week of the same account and zone that contains date
// and starts on first, which may differ from this week's first weekday when
// the region changed.
func (w CalendarWeek) Containing(date components.Date, first time.Weekday) (CalendarWeek, bool) {
	return newCalendarWeek(w.view.AccountID(), weekStart(date, first), w.zone, first)
}

// Start returns the date that starts the week.
func (w CalendarWeek) Start() components.Date { return w.start }

// FirstWeekday returns the weekday the week starts on.
func (w CalendarWeek) FirstWeekday() time.Weekday { return w.first }

// Zone returns the time zone the week's days are measured in.
func (w CalendarWeek) Zone() *time.Location { return w.zone.location }

// ZoneLabel returns the IANA name of the week's zone.
func (w CalendarWeek) ZoneLabel() string { return w.zone.label }

// IsUTCFallback reports whether the system zone was unavailable and the week
// is shown in UTC instead.
func (w CalendarWeek) IsUTCFallback() bool { return w.zone.utcFallback }

// View returns the fixed view reference of the week.
func (w CalendarWeek) View() domaincalendar.ViewReference { return w.view }

// Days returns the seven dates of the week, first day first.
func (w CalendarWeek) Days() [7]components.Date {
	var days [7]components.Date
	for i := range days {
		days[i] = w.start.AddDays(i)
	}
	return days
}

// Contains reports whether date is one of the week's seven days.
func (w CalendarWeek) Contains(date components.Date) bool {
	return compareDates(w.start, date) <= 0 && compareDates(date, w.start.AddDays(7)) < 0
}

// viewForWeek returns the view of the seven local days that start on start.
// Its instants are the local midnights of start and of the day after the
// week's last, so a
// week across a daylight-saving change is an hour shorter or longer.
func viewForWeek(
	accountID domainshared.AccountID,
	start components.Date,
	zone *time.Location,
) (domaincalendar.ViewReference, bool) {
	end := start.AddDays(7)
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
