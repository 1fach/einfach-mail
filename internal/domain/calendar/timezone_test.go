package calendar_test

import (
	"testing"
	"time"
	_ "time/tzdata" // Hermetic zone database for the mapping tests.

	"einfach-mail/internal/domain/calendar"
)

func TestTimeZoneMapping(t *testing.T) {
	t.Parallel()
	if iana, ok := calendar.IANAForWindowsTimeZone("W. Europe Standard Time"); !ok || iana != "Europe/Berlin" {
		t.Fatalf("IANAForWindowsTimeZone = %q, %v", iana, ok)
	}
	if iana, ok := calendar.IANAForWindowsTimeZone("Coordinated Universal Time"); !ok || iana != "UTC" {
		t.Fatalf("IANAForWindowsTimeZone(UTC) = %q, %v", iana, ok)
	}
	for iana, want := range map[string]string{
		"Europe/Berlin":    "W. Europe Standard Time",
		"Europe/Amsterdam": "W. Europe Standard Time",
		"America/New_York": "Eastern Standard Time",
		"Asia/Kamchatka":   "Russia Time Zone 11",
		"Etc/GMT+2":        "UTC-02",
		"UTC":              "UTC",
	} {
		if got, ok := calendar.WindowsTimeZoneForIANA(iana); !ok || got != want {
			t.Errorf("WindowsTimeZoneForIANA(%q) = %q, %v; want %q", iana, got, ok, want)
		}
	}
	if _, ok := calendar.WindowsTimeZoneForIANA("Mars/Olympus"); ok {
		t.Error("an unknown IANA zone must not map")
	}
}

func TestLoadTimeZoneLocation(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		zone     string
		wantOK   bool
		wantIANA string
	}{
		"iana":                 {"Europe/Berlin", true, "Europe/Berlin"},
		"windows":              {"W. Europe Standard Time", true, "Europe/Berlin"},
		"windows with padding": {"  Eastern Standard Time ", true, "America/New_York"},
		"utc":                  {"UTC", true, "UTC"},
		"windows utc":          {"Coordinated Universal Time", true, "UTC"},
		"unmapped":             {"Customized Time Zone", false, ""},
		"unknown iana":         {"Mars/Olympus", false, ""},
		"empty":                {"", false, ""},
		"blank":                {"   ", false, ""},
		"local":                {"Local", false, ""},
		"control":              {"Europe/\x00Berlin", false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			loc, iana, ok := calendar.LoadTimeZoneLocation(tc.zone)
			if ok != tc.wantOK || iana != tc.wantIANA || (loc != nil) != tc.wantOK {
				t.Fatalf("LoadTimeZoneLocation(%q) = %v, %q, %v; want %q, ok %v", tc.zone, loc, iana, ok, tc.wantIANA, tc.wantOK)
			}
			if ok && loc.String() != tc.wantIANA {
				t.Errorf("location = %q, want %q", loc, tc.wantIANA)
			}
		})
	}
	if loc, _, _ := calendar.LoadTimeZoneLocation("UTC"); loc != time.UTC {
		t.Errorf("UTC loads %v, want time.UTC", loc)
	}
}

func TestSameTimeZone(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		a, b string
		want bool
	}{
		"identical":              {"Europe/Berlin", "Europe/Berlin", true},
		"iana and windows":       {"Europe/Berlin", "W. Europe Standard Time", true},
		"windows and iana":       {"W. Europe Standard Time", "Europe/Berlin", true},
		"new york":               {"America/New_York", "Eastern Standard Time", true},
		"padding":                {" Europe/Berlin", "W. Europe Standard Time ", true},
		"utc spellings":          {"UTC", "Etc/UTC", true},
		"utc and gmt":            {"GMT", "Coordinated Universal Time", true},
		"utc and windows utc":    {"UTC", "Coordinated Universal Time", true},
		"identical unmapped":     {"Customized Time Zone", "Customized Time Zone", true},
		"berlin and paris":       {"Europe/Berlin", "Europe/Paris", false},
		"windows berlin, paris":  {"W. Europe Standard Time", "Romance Standard Time", false},
		"new york and berlin":    {"America/New_York", "Europe/Berlin", false},
		"utc and berlin":         {"UTC", "W. Europe Standard Time", false},
		"london is not utc":      {"GMT Standard Time", "UTC", false},
		"unmapped against known": {"Customized Time Zone", "Europe/Berlin", false},
		"two unknown":            {"Mars/Olympus", "Mars/Phobos", false},
		"empty":                  {"", "", false},
		"empty one side":         {"Europe/Berlin", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := calendar.SameTimeZone(tc.a, tc.b); got != tc.want {
				t.Errorf("SameTimeZone(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestEveryWindowsZoneMapsToALoadableIANAName(t *testing.T) {
	t.Parallel()
	// The table is private, so walk it through the mapping of known IDs.
	for _, windows := range []string{
		"Dateline Standard Time", "Pacific Standard Time", "Eastern Standard Time", "W. Europe Standard Time",
		"Romance Standard Time", "Tokyo Standard Time", "India Standard Time", "Coordinated Universal Time", "UTC",
	} {
		if _, _, ok := calendar.LoadTimeZoneLocation(windows); !ok {
			t.Errorf("%q does not load", windows)
		}
	}
}
