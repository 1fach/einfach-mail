package wire

import (
	"testing"
	"time"
	_ "time/tzdata" // Hermetic zone database for the mapping tests.
)

func TestTimeZoneMapping(t *testing.T) {
	t.Parallel()
	if iana, ok := IANAForWindows("W. Europe Standard Time"); !ok || iana != "Europe/Berlin" {
		t.Fatalf("IANAForWindows = %q, %v", iana, ok)
	}
	tests := map[string]string{
		"Europe/Berlin":    "W. Europe Standard Time",
		"Europe/Amsterdam": "W. Europe Standard Time",
		"America/New_York": "Eastern Standard Time",
		"Asia/Kamchatka":   "Russia Time Zone 11",
		"Etc/GMT+2":        "UTC-02",
		"UTC":              "UTC",
	}
	for iana, want := range tests {
		if got, ok := WindowsForIANA(iana); !ok || got != want {
			t.Errorf("WindowsForIANA(%q) = %q, %v; want %q", iana, got, ok, want)
		}
	}
}

func TestTimeZoneTable_ResolvesEveryIANAName(t *testing.T) {
	t.Parallel()
	for windows, iana := range windowsToIANA {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%q maps to unloadable %q: %v", windows, iana, err)
		}
	}
}

func TestResolveLocation_FallbackChain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		candidates []string
		want       string
	}{
		{name: "first windows id", candidates: []string{"Tokyo Standard Time", "Pacific Standard Time"}, want: "Asia/Tokyo"},
		{name: "skips customized zone", candidates: []string{"Customized Time Zone", "", "Eastern Standard Time"}, want: "America/New_York"},
		{name: "microsoft utc", candidates: []string{"tzone://Microsoft/Utc"}, want: "UTC"},
		{name: "iana name accepted", candidates: []string{"Europe/Paris"}, want: "Europe/Paris"},
		{name: "nothing resolvable", candidates: []string{"Customized Time Zone"}, want: "UTC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ResolveLocation(tt.candidates...).String(); got != tt.want {
				t.Fatalf("ResolveLocation = %q, want %q", got, tt.want)
			}
		})
	}
}
