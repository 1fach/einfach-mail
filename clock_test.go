package main

import (
	"os"
	"testing"
	"time"
	_ "time/tzdata"
)

// testZone is the local time zone every root test runs in, so what the views
// show does not depend on the machine's TZ.
var testZone = mustLoadZone("Europe/Berlin")

// testNow is the instant every root test treats as now.
var testNow = time.Date(2026, time.December, 5, 0, 5, 0, 0, testZone)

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
