package store

import (
	"fmt"
	"time"
)

const nanosPerSecond = 1_000_000_000

// TimeToParts returns nanoseconds in [0, 999999999], also before 1970.
func TimeToParts(t time.Time) (int64, int64) {
	utc := t.UTC()
	return utc.Unix(), int64(utc.Nanosecond())
}

// TimeFromParts returns a UTC time.
func TimeFromParts(seconds, nanoseconds int64) (time.Time, error) {
	if nanoseconds < 0 || nanoseconds >= nanosPerSecond {
		return time.Time{}, fmt.Errorf("nanoseconds %d out of range: %w", nanoseconds, ErrInvalidData)
	}
	return time.Unix(seconds, nanoseconds).UTC(), nil
}
