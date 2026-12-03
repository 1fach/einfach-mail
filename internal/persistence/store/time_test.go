package store_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/persistence/store"
)

func TestTimePartsRoundTrip(t *testing.T) {
	t.Parallel()

	timestamps := []struct {
		name string
		ts   time.Time
	}{
		{name: "one nanosecond before unix epoch", ts: time.Unix(0, -1).UTC()},
		{name: "unix epoch", ts: time.Unix(0, 0).UTC()},
		{name: "after unix epoch with nanos", ts: time.Unix(12, 345).UTC()},
		{name: "distant future", ts: time.Date(2030, time.January, 8, 9, 30, 0, 999_999_999, time.UTC)},
	}

	for _, tt := range timestamps {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sec, nsec := store.TimeToParts(tt.ts)
			if nsec < 0 || nsec >= 1_000_000_000 {
				t.Fatalf("TimeToParts(%v) nsec = %d out of range", tt.ts, nsec)
			}
			got, err := store.TimeFromParts(sec, nsec)
			if err != nil {
				t.Fatalf("TimeFromParts(%d, %d) failed: %v", sec, nsec, err)
			}
			if !got.Equal(tt.ts) {
				t.Fatalf("TimeFromParts(%d, %d) = %v, want %v", sec, nsec, got, tt.ts)
			}
		})
	}
}

func TestTimeFromPartsRejectsInvalidNanoseconds(t *testing.T) {
	t.Parallel()

	invalid := []struct {
		name string
		nsec int64
	}{
		{name: "negative", nsec: -1},
		{name: "one billion", nsec: 1_000_000_000},
	}

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := store.TimeFromParts(0, tt.nsec); !errors.Is(err, store.ErrInvalidData) {
				t.Fatalf("TimeFromParts(0, %d) error = %v, want ErrInvalidData", tt.nsec, err)
			}
		})
	}
}
