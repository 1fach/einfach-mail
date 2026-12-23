package components

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// RelativeAge writes how long ago lastSync was at now, as "less than a minute
// ago", "5 min ago", "3 hr ago" or "2 days ago". A lastSync in the future, as
// a clock that moved back leaves, reads as just now. The zero time reads as
// "never".
func RelativeAge(now, lastSync time.Time) string {
	if lastSync.IsZero() {
		return "never"
	}
	elapsed := max(now.Sub(lastSync), 0)
	switch {
	case elapsed < time.Minute:
		return "less than a minute ago"
	case elapsed < time.Hour:
		return fmt.Sprintf("%d min ago", elapsed/time.Minute)
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%d hr ago", elapsed/time.Hour)
	case elapsed < 2*24*time.Hour:
		return "1 day ago"
	default:
		return fmt.Sprintf("%d days ago", elapsed/(24*time.Hour))
	}
}

// nextAgeChange returns how long until RelativeAge's text changes.
func nextAgeChange(now, lastSync time.Time) time.Duration {
	elapsed := max(now.Sub(lastSync), 0)
	var unit time.Duration
	switch {
	case elapsed < time.Hour:
		unit = time.Minute
	case elapsed < 24*time.Hour:
		unit = time.Hour
	default:
		unit = 24 * time.Hour
	}
	return unit - elapsed%unit
}

// SyncAgeText returns a function giving [RelativeAge] of lastSync now. Call
// SyncAgeText once in a view and the function it returns in bindings, which then
// run again at the moment the text changes, so a window left open stays right
// without polling. lastSync is followed.
func SyncAgeText(lastSync func() time.Time) func() string {
	c := ui.Current()
	follow := wakeAfter(func() time.Duration {
		if at := lastSync(); !at.IsZero() {
			return nextAgeChange(c.Now(), at)
		}
		return 0
	})
	return func() string {
		follow()
		return RelativeAge(c.Now(), lastSync())
	}
}

// SyncAge builds text that tells how long ago lastSync was, and keeps it right.
func SyncAge(lastSync func() time.Time) ui.Element {
	return ui.Text(SyncAgeText(lastSync))
}
