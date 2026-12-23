package wire

import (
	"strings"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
)

func IANAForWindows(windowsID string) (string, bool) {
	return domaincalendar.IANAForWindowsTimeZone(windowsID)
}

func WindowsForIANA(iana string) (string, bool) {
	return domaincalendar.WindowsTimeZoneForIANA(iana)
}

// ResolveLocation returns the first resolvable zone among candidates, which
// may be Windows IDs (StartTimeZone.Id, StartTimeZoneId, ...), IANA names, or
// "tzone://Microsoft/Utc". Unknown values such as "Customized Time Zone" are
// skipped. UTC is the final fallback, so a view never aborts on a zone.
func ResolveLocation(candidates ...string) *time.Location {
	for _, candidate := range candidates {
		if loc, ok := resolveZone(strings.TrimSpace(candidate)); ok {
			return loc
		}
	}
	return time.UTC
}

func resolveZone(id string) (*time.Location, bool) {
	if strings.EqualFold(id, "tzone://Microsoft/Utc") {
		return time.UTC, true
	}
	loc, _, ok := domaincalendar.LoadTimeZoneLocation(id)
	return loc, ok
}
