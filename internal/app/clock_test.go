package app

import (
	"os"
	"testing"
	"time"
	_ "time/tzdata"
)

// testZone keeps what the views show independent of the machine's TZ.
var testZone = mustLoadZone("Europe/Berlin")

// testNow seeds the preview mail and drives the tester's clock. Midday keeps the
// seeded "Today" messages on one local day.
var testNow = time.Date(2026, time.December, 5, 12, 0, 0, 0, testZone)

func mustLoadZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return zone
}

func TestMain(m *testing.M) {
	time.Local = testZone
	os.Exit(m.Run())
}
