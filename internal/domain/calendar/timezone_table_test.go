package calendar

import (
	"testing"
	"time"
	_ "time/tzdata" // Hermetic zone database for the table test.
)

func TestTimeZoneTableResolvesEveryIANAName(t *testing.T) {
	t.Parallel()
	for windows, iana := range windowsToIANA {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%q maps to unloadable %q: %v", windows, iana, err)
		}
	}
	for iana, windows := range ianaToWindowsExtra {
		if _, ok := canonicalZoneKey(windows); !ok {
			t.Errorf("extra mapping %q names an unknown Windows zone %q", iana, windows)
		}
	}
}
