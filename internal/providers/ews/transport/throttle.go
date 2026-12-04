package transport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxAdvisedBackoff caps any server-advised wait; servers may advertise
// arbitrarily large BackOffMilliseconds or Retry-After values.
const MaxAdvisedBackoff = 5 * time.Minute

// ErrThrottled is matched by every [*ThrottledError].
var ErrThrottled = errors.New("ews server throttled the request")

// ThrottledError reports that the server refused work because it is busy.
// The request was not executed.
type ThrottledError struct {
	// RetryAfter is the capped server-advised wait; zero when not advised.
	RetryAfter time.Duration
	// Code names the signal, e.g. "HTTP 429" or "ErrorServerBusy".
	Code string
}

func (e *ThrottledError) Error() string { return ErrThrottled.Error() + ": " + e.Code }

// Is matches [ErrThrottled].
func (e *ThrottledError) Is(target error) bool { return target == ErrThrottled }

// Gate is an account-scoped cooperative backoff shared by every request of
// one account: once any response throttles, all senders pause until the
// deadline passes or their context ends.
type Gate struct {
	mu    sync.Mutex
	until time.Time
}

// NewGate returns an open gate.
func NewGate() *Gate { return &Gate{} }

// Defer extends the shared pause to at least d from now, capped at
// [MaxAdvisedBackoff].
func (g *Gate) Defer(d time.Duration) {
	d = min(max(d, 0), MaxAdvisedBackoff)
	deadline := time.Now().Add(d)
	g.mu.Lock()
	defer g.mu.Unlock()
	if deadline.After(g.until) {
		g.until = deadline
	}
}

// Wait blocks until the gate is open or ctx ends.
func (g *Gate) Wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		remaining := time.Until(g.until)
		g.mu.Unlock()
		if remaining <= 0 {
			return nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// parseRetryAfter reads delta-seconds or an HTTP-date, capped at
// [MaxAdvisedBackoff]. It returns zero for a missing or invalid value.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(min(seconds, int64(MaxAdvisedBackoff/time.Second))) * time.Second
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	return min(max(when.Sub(now), 0), MaxAdvisedBackoff)
}
