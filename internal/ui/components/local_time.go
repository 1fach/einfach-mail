package components

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

// Date is a calendar date with no time of day and no time zone, as an all-day
// event has. It never shifts with the viewer's zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf returns the calendar date t shows in its own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// AddDays returns the date n days after d, or before it for a negative n.
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 12, 0, 0, 0, time.UTC))
}

// weekday returns the day of the week of d.
func (d Date) weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Weekday()
}

// LocalClock is the local calendar a person reads dates in: a time zone and
// the moment that counts as now in it. Read one in each binding that formats
// dates ([ClockOf]), so labels such as "Today" are right in a window that stays
// open past midnight and tests need no real clock.
type LocalClock struct {
	zone   *time.Location
	pinned time.Time
	// hourCycle is 12 or 24; any other value writes 24-hour times.
	hourCycle int
}

// SystemClock returns a clock in the system time zone that reads the current
// time on every call. The zone is UTC when the system names none.
func SystemClock() LocalClock { return LocalClock{zone: time.Local} }

// ClockAt returns a clock in zone that always reports now. A nil zone is UTC.
func ClockAt(zone *time.Location, now time.Time) LocalClock {
	if zone == nil {
		zone = time.UTC
	}
	return LocalClock{zone: zone, pinned: now}
}

// ClockOf returns the clock of the window in zone: its current time
// (Context.Now), which a headless tester moves with Advance, and the hour cycle
// of its region ([RegionOf]). Call ClockOf once in a view and the function it
// returns in bindings, which then run again at midnight and when the region
// changes, for as long as the view lasts.
func ClockOf(zone *time.Location) func() LocalClock {
	c := ui.Current()
	follow := wakeAfter(func() time.Duration { return ClockAt(zone, c.Now()).UntilNextDay() })
	return func() LocalClock {
		follow()
		clock := ClockAt(zone, c.Now())
		clock.hourCycle = RegionOf().HourCycle
		return clock
	}
}

// wakeAfter returns a function that a binding calls to run again once the time
// that wait gives has passed, and then again each time. wait is followed, and 0
// or less stops the wait. The timer goes with the view that made it.
func wakeAfter(wait func() time.Duration) (follow func()) {
	c := ui.Current()
	woken := ui.NewSignal(0)
	remaining := func() time.Duration {
		woken.Get()
		return wait()
	}
	ui.WatchFunc(remaining, func(d, _ time.Duration) {
		if d > 0 {
			ui.OnCleanup(c.After(d, func() { woken.Set(woken.Peek() + 1) }))
		}
	}, nil)
	return func() { woken.Get() }
}

// Zone returns the clock's time zone.
func (k LocalClock) Zone() *time.Location {
	if k.zone == nil {
		return time.UTC
	}
	return k.zone
}

// Now returns the current instant in the clock's zone.
func (k LocalClock) Now() time.Time {
	if k.pinned.IsZero() {
		return time.Now().In(k.Zone())
	}
	return k.pinned.In(k.Zone())
}

// Today returns the date that counts as today.
func (k LocalClock) Today() Date { return DateOf(k.Now()) }

// UntilNextDay returns how long until the date that counts as today changes.
func (k LocalClock) UntilNextDay() time.Duration {
	now := k.Now()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, k.Zone())
	return next.Sub(now)
}

// In returns the wall-clock reading of an instant in the clock's zone.
func (k LocalClock) In(instant time.Time) time.Time { return instant.In(k.Zone()) }

// FormatTime writes the time of day of an instant in the clock's zone in its
// hour cycle: "09:30" on a 24-hour clock, "9:30 AM" on a 12-hour one.
func (k LocalClock) FormatTime(instant time.Time) string {
	return k.In(instant).Format(ClockLayout(k.hourCycle))
}

// FormatInstant writes an instant in the clock's zone: its day label and its
// time, such as "Today, 09:30" or "Thu 3 Dec, 21:05" (or "Today, 9:30 AM" on a
// 12-hour clock).
func (k LocalClock) FormatInstant(instant time.Time) string {
	local := k.In(instant)
	return k.DayLabel(DateOf(local)) + ", " + local.Format(ClockLayout(k.hourCycle))
}

// FormatAllDay writes the date of an all-day item, such as "Today" or
// "Thu 3 Dec". The date is read as it is, in no zone, so it never shifts a day
// whatever zone the clock is in.
func (k LocalClock) FormatAllDay(d Date) string { return k.DayLabel(d) }

// DayLabel names a date relative to today: "Yesterday", "Today" or
// "Tomorrow", else the weekday and date, with the year when it is not the
// current one.
func (k LocalClock) DayLabel(d Date) string {
	today := k.Today()
	switch d {
	case today:
		return "Today"
	case today.AddDays(-1):
		return "Yesterday"
	case today.AddDays(1):
		return "Tomorrow"
	}
	label := d.weekday().String()[:3] + " " + strconv.Itoa(d.Day) + " " + d.Month.String()[:3]
	if d.Year != today.Year {
		label += " " + strconv.Itoa(d.Year)
	}
	return label
}
