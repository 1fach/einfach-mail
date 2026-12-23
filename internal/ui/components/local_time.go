package components

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

// Date has no time of day or zone, as for an all-day event, so it never shifts
// with the viewer's zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 12, 0, 0, 0, time.UTC))
}

func (d Date) weekday() time.Weekday {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Weekday()
}

// LocalClock is a time zone and the moment that counts as now. Read one in each
// binding that formats dates ([ClockOf]), so "Today" stays right past midnight.
type LocalClock struct {
	zone   *time.Location
	pinned time.Time
	// hourCycle is 12 or 24. Any other value writes 24-hour times.
	hourCycle int
}

// SystemClock uses the system time zone, or UTC when the system names none.
func SystemClock() LocalClock { return LocalClock{zone: time.Local} }

// ClockAt always reports now. A nil zone is UTC.
func ClockAt(zone *time.Location, now time.Time) LocalClock {
	if zone == nil {
		zone = time.UTC
	}
	return LocalClock{zone: zone, pinned: now}
}

// ClockOf follows the window's time, which a headless tester moves with
// Advance. Call it once in a view and the returned function in bindings, which
// run again at midnight and when the region changes.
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

// wakeAfter returns a function that a binding calls to run again each time the
// duration from wait passes. wait is followed, and 0 or less stops the wait.
// The timer ends with the view.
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

func (k LocalClock) Zone() *time.Location {
	if k.zone == nil {
		return time.UTC
	}
	return k.zone
}

func (k LocalClock) Now() time.Time {
	if k.pinned.IsZero() {
		return time.Now().In(k.Zone())
	}
	return k.pinned.In(k.Zone())
}

func (k LocalClock) Today() Date { return DateOf(k.Now()) }

func (k LocalClock) UntilNextDay() time.Duration {
	now := k.Now()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, k.Zone())
	return next.Sub(now)
}

func (k LocalClock) In(instant time.Time) time.Time { return instant.In(k.Zone()) }

func (k LocalClock) FormatTime(instant time.Time) string {
	return k.In(instant).Format(ClockLayout(k.hourCycle))
}

func (k LocalClock) FormatInstant(instant time.Time) string {
	local := k.In(instant)
	return k.DayLabel(DateOf(local)) + ", " + local.Format(ClockLayout(k.hourCycle))
}

func (k LocalClock) FormatAllDay(d Date) string { return k.DayLabel(d) }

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
