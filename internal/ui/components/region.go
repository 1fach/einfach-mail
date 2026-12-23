package components

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// RegionOf gives the formats MyGo's date and time pickers use: the system's
// first weekday and hour cycle, or CLDR's for the window's language. Read it in
// a binding, which follows the system's settings.
func RegionOf() i18n.Region {
	c := ui.Current()
	region := c.Region().Get()
	if region.HourCycle == 12 || region.HourCycle == 24 {
		return region
	}
	lang := c.Locale()
	if lang == "" {
		lang = "en"
	}
	return i18n.RegionFor(lang)
}

func ClockLayout(hourCycle int) string {
	if hourCycle == 12 {
		return "3:04 PM"
	}
	return "15:04"
}
