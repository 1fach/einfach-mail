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

// ScheduleSyncAge schedules the next UI redraw when the relative age text for
// lastSync changes, using the view's clock, without building a label.
func ScheduleSyncAge(lastSync time.Time) {
	c := ui.Current()
	if !lastSync.IsZero() {
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(nextAgeChange(c.Now(), lastSync))
	}
}

// SyncAge builds text that tells how long ago lastSync was, and refreshes
// itself at the moment the text would change, using the view's clock, so a
// window left open stays right without polling.
func SyncAge(lastSync time.Time) ui.Element {
	c := ui.Current()
	now := c.Now()
	ScheduleSyncAge(lastSync)
	return ui.Text(RelativeAge(now, lastSync))
}
