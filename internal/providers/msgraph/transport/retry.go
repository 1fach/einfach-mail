package transport

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
)

const (
	// MaxThrottleRetries is the maximum automatic retry count for safe idempotent Graph reads.
	MaxThrottleRetries uint32 = 2
	// MaxAutomaticRetryDelay caps any single automatic Retry-After sleep duration.
	MaxAutomaticRetryDelay = 60 * time.Second
)

// RetryAfter represents a parsed HTTP Retry-After header value.
type RetryAfter struct {
	Delay           time.Duration
	Unrepresentable bool
}

// ParseRetryAfter parses an HTTP Retry-After header (delta-seconds or HTTP-date).
// Returns (value, true) when syntactically recognized, or (zero, false) when unparseable.
func ParseRetryAfter(raw string, now time.Time) (RetryAfter, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RetryAfter{}, false
	}
	if isAllASCIIDigits(raw) {
		seconds, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || seconds > uint64(math.MaxInt64/int64(time.Second)) {
			return RetryAfter{Unrepresentable: true}, true
		}
		return RetryAfter{Delay: time.Duration(seconds) * time.Second}, true
	}
	retryAt, err := http.ParseTime(raw)
	if err != nil {
		return RetryAfter{}, false
	}
	delay := retryAt.Sub(now)
	if delay < 0 {
		delay = 0
	}
	return RetryAfter{Delay: delay}, true
}

// FallbackDelay returns exponential backoff (2^attempt seconds, capped at 60s) when Retry-After is absent.
func FallbackDelay(attempt uint32) time.Duration {
	if attempt >= 6 {
		return MaxAutomaticRetryDelay
	}
	secs := time.Duration(1<<attempt) * time.Second
	if secs > MaxAutomaticRetryDelay {
		return MaxAutomaticRetryDelay
	}
	return secs
}

// RetryAfterHint extracts an optional Retry-After delay from response headers without fallback.
func RetryAfterHint(headers http.Header, now time.Time) shared.Option[time.Duration] {
	raw := headers.Get("Retry-After")
	if raw == "" {
		return shared.None[time.Duration]()
	}
	parsed, ok := ParseRetryAfter(raw, now)
	if !ok || parsed.Unrepresentable {
		return shared.None[time.Duration]()
	}
	return shared.Some(parsed.Delay)
}

// RateLimitErrorFromHeaders builds a RateLimitError using Retry-After or attempt-0 fallback.
func RateLimitErrorFromHeaders(headers http.Header, now time.Time) error {
	ra := resolveRetryAfter(headers, now, 0)
	if ra.Unrepresentable {
		return NewRateLimitError(shared.None[time.Duration]())
	}
	return NewRateLimitError(shared.Some(ra.Delay))
}

// DecideThrottleRetry determines whether a safe read throttled with HTTP 429 should be retried.
func DecideThrottleRetry(headers http.Header, now time.Time, attempt uint32) (time.Duration, bool, error) {
	ra := resolveRetryAfter(headers, now, attempt)
	if ra.Unrepresentable {
		return 0, false, NewRateLimitError(shared.None[time.Duration]())
	}
	if ra.Delay <= MaxAutomaticRetryDelay && attempt < MaxThrottleRetries {
		return ra.Delay, true, nil
	}
	return 0, false, NewRateLimitError(shared.Some(ra.Delay))
}

func resolveRetryAfter(headers http.Header, now time.Time, attempt uint32) RetryAfter {
	if raw := headers.Get("Retry-After"); raw != "" {
		if parsed, ok := ParseRetryAfter(raw, now); ok {
			return parsed
		}
	}
	return RetryAfter{Delay: FallbackDelay(attempt)}
}

func isAllASCIIDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
