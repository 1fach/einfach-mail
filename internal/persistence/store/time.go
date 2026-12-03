package store

import (
	"fmt"
	"time"
)

const nanosPerSecond = 1_000_000_000

// TimeToParts splits t into SQLite-compatible (seconds, nanoseconds) with
// nanoseconds normalized to [0, 999999999] even for pre-1970 timestamps.
func TimeToParts(t time.Time) (int64, int64) {
	utc := t.UTC()
	return utc.Unix(), int64(utc.Nanosecond())
}

// TimeFromParts reconstructs a UTC time.Time from SQLite (seconds, nanoseconds) columns.
func TimeFromParts(seconds, nanoseconds int64) (time.Time, error) {
	if nanoseconds < 0 || nanoseconds >= nanosPerSecond {
		return time.Time{}, fmt.Errorf("nanoseconds %d out of range: %w", nanoseconds, ErrInvalidData)
	}
	return time.Unix(seconds, nanoseconds).UTC(), nil
}
