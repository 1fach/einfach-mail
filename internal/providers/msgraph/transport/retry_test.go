package transport_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestParseRetryAfterAndFallback(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)

	ra, ok := transport.ParseRetryAfter("17", now)
	if !ok || ra.Unrepresentable || ra.Delay != 17*time.Second {
		t.Fatalf("ParseRetryAfter(17) = (%+v, %v)", ra, ok)
	}

	ra, ok = transport.ParseRetryAfter("99999999999999999999", now)
	if !ok || !ra.Unrepresentable {
		t.Fatalf("ParseRetryAfter(overflow) = (%+v, %v), want Unrepresentable", ra, ok)
	}

	futureDate := now.Add(31 * time.Second).Format(http.TimeFormat)
	ra, ok = transport.ParseRetryAfter(futureDate, now)
	if !ok || ra.Unrepresentable || ra.Delay != 31*time.Second {
		t.Fatalf("ParseRetryAfter(HTTP-date) = (%+v, %v)", ra, ok)
	}

	pastDate := now.Add(-10 * time.Second).Format(http.TimeFormat)
	ra, ok = transport.ParseRetryAfter(pastDate, now)
	if !ok || ra.Unrepresentable || ra.Delay != 0 {
		t.Fatalf("ParseRetryAfter(past HTTP-date) = (%+v, %v), want 0 delay", ra, ok)
	}

	if _, ok := transport.ParseRetryAfter("invalid", now); ok {
		t.Fatalf("expected invalid Retry-After to fail parsing")
	}

	if transport.FallbackDelay(0) != time.Second {
		t.Fatalf("FallbackDelay(0) = %v, want 1s", transport.FallbackDelay(0))
	}
	if transport.FallbackDelay(1) != 2*time.Second {
		t.Fatalf("FallbackDelay(1) = %v, want 2s", transport.FallbackDelay(1))
	}
	if transport.FallbackDelay(10) != 60*time.Second {
		t.Fatalf("FallbackDelay(10) = %v, want 60s", transport.FallbackDelay(10))
	}
}

func TestDecideThrottleRetry(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	hdr := http.Header{}
	hdr.Set("Retry-After", "5")

	delay, shouldRetry, err := transport.DecideThrottleRetry(hdr, now, 0)
	if err != nil || !shouldRetry || delay != 5*time.Second {
		t.Fatalf("attempt 0: got (%v, %v, %v)", delay, shouldRetry, err)
	}

	_, shouldRetry, err = transport.DecideThrottleRetry(hdr, now, transport.MaxThrottleRetries)
	if shouldRetry || !errors.Is(err, transport.ErrRateLimited) {
		t.Fatalf("attempt at cap should stop with ErrRateLimited, got (%v, %v)", shouldRetry, err)
	}

	tooLong := http.Header{}
	tooLong.Set("Retry-After", "61")
	_, shouldRetry, err = transport.DecideThrottleRetry(tooLong, now, 0)
	if shouldRetry || !errors.Is(err, transport.ErrRateLimited) {
		t.Fatalf("delay > 60s should stop with ErrRateLimited, got (%v, %v)", shouldRetry, err)
	}
	var rateErr *transport.RateLimitError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitError")
	}
	if d, ok := rateErr.RetryAfter.Get(); !ok || d != 61*time.Second {
		t.Fatalf("RateLimitError.RetryAfter = (%v, %v), want 61s", d, ok)
	}
}
