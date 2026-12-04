package transport

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestGate_SharedBackoff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := NewGate()
		start := time.Now()
		gate.Defer(2 * time.Second)
		gate.Defer(time.Second)

		var wg sync.WaitGroup
		released := make([]time.Duration, 3)
		for i := range released {
			wg.Go(func() {
				if err := gate.Wait(context.Background()); err != nil {
					t.Error(err)
				}
				released[i] = time.Since(start)
			})
		}
		wg.Wait()
		for i, d := range released {
			if d != 2*time.Second {
				t.Fatalf("waiter %d released after %v, want 2s", i, d)
			}
		}
	})
}

func TestGate_ExtendedWhileWaiting(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := NewGate()
		start := time.Now()
		gate.Defer(time.Second)
		go func() {
			time.Sleep(500 * time.Millisecond)
			gate.Defer(3 * time.Second)
		}()
		if err := gate.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(start); got != 3500*time.Millisecond {
			t.Fatalf("released after %v, want 3.5s", got)
		}
	})
}

func TestGate_CancelAndCap(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := NewGate()
		gate.Defer(24 * time.Hour)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := gate.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
		start := time.Now()
		if err := gate.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(start); got > MaxAdvisedBackoff {
			t.Fatalf("waited %v beyond the %v cap", got, MaxAdvisedBackoff)
		}
	})
}

func TestParseRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name, value string
		want        time.Duration
	}{
		{name: "empty", value: ""},
		{name: "seconds", value: " 12 ", want: 12 * time.Second},
		{name: "negative", value: "-3"},
		{name: "http date", value: now.Add(90 * time.Second).Format(http.TimeFormat), want: 90 * time.Second},
		{name: "past date", value: now.Add(-time.Hour).Format(http.TimeFormat)},
		{name: "garbage", value: "soon"},
		{name: "huge", value: "9223372036854775807", want: MaxAdvisedBackoff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := parseRetryAfter(tt.value, now); got != tt.want {
				t.Fatalf("parseRetryAfter(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}
