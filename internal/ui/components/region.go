package components

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// RegionOf returns the regional formats the window writes dates and times in,
// as MyGo's own date and time pickers read them: the user's first weekday and
// hour cycle, or those CLDR gives the window's language where the system names
// none. Read it each frame, so a change in the system's settings shows.
func RegionOf() i18n.Region {
	c := ui.Current()
	// TODO(mygo 1.0): c.Region() returns a ui.Reader[i18n.Region] in 1.0: read it with Get in a binding to follow it
	region := c.Region()
	if region.HourCycle == 12 || region.HourCycle == 24 {
		return region
	}
	lang := c.Locale()
	if lang == "" {
		lang = "en"
	}
	return i18n.RegionFor(lang)
}

// ClockLayout returns the time layout of an hour cycle: "3:04 PM" for 12 and
// "15:04" for 24, which is also what an unknown cycle writes.
func ClockLayout(hourCycle int) string {
	if hourCycle == 12 {
		return "3:04 PM"
	}
	return "15:04"
}
