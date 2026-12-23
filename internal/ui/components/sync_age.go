package components

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// RelativeAge reads a lastSync in the future, as a clock that moved back
// leaves, as just now, and the zero time as "never".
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

// SyncAgeText follows lastSync. Call it once in a view and the returned
// function in bindings, which run again when the text changes, without polling.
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

func SyncAge(lastSync func() time.Time) ui.Element {
	return ui.Text(SyncAgeText(lastSync))
}
