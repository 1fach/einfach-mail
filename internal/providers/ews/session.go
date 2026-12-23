// Package ews runs EWS SOAP operations for one account endpoint. It negotiates
// the schema version, applies throttling, and flags unknown write outcomes.
package ews

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	maxReadAttempts  = 3
	readRetryBudget  = 30 * time.Second
	unadvisedBackoff = 2 * time.Second
)

// preDispatchFaults are raised before Exchange processes any item, so a write
// that failed with one of them was not executed.
var preDispatchFaults = []string{wire.CodeInvalidServerVersion, wire.CodeSchemaValidation}

// StatusError reports an HTTP status that carries no SOAP response.
type StatusError struct {
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("ews endpoint returned HTTP %d", e.StatusCode)
}

// Session caches the negotiated server version. It is safe for concurrent use.
type Session struct {
	client *transport.Client
	// backoff is the first unadvised throttling pause. It doubles per attempt.
	backoff time.Duration

	mu      sync.Mutex
	version wire.Version
	ceiling wire.Version
	learned bool
}

func NewSession(client *transport.Client) *Session {
	return &Session{
		client:  client,
		backoff: unadvisedBackoff,
		version: wire.BaselineVersion,
		ceiling: wire.MaxVersion,
	}
}

func (s *Session) Version() wire.Version {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Call runs op and decodes its response into T.
//
// Throttled reads are retried (at most 3 attempts within 30s). Writes are never
// retried. A throttled response returns a [*transport.ThrottledError], and for
// a write also the decoded per-item results, because items whose messages
// succeeded were executed. A failure after a write was transmitted matches
// [transport.ErrOutcomeUnknown].
func Call[T any](ctx context.Context, s *Session, op wire.Operation) (T, error) {
	out, _, err := CallWithSize[T](ctx, s, op)
	return out, err
}

// CallWithSize behaves like [Call] and also returns the decoded response's
// HTTP body byte count.
func CallWithSize[T any](ctx context.Context, s *Session, op wire.Operation) (T, int, error) {
	var zero T
	if err := s.learnVersionFor(ctx, op); err != nil {
		return zero, 0, err
	}
	start := time.Now()
	steppedDown := false
	for attempt := 0; ; attempt++ {
		sent := s.Version()
		out, n, err := send[T](ctx, s, op, sent)
		if wire.HasCode(err, wire.CodeInvalidServerVersion) && !steppedDown && s.stepDown(sent) {
			steppedDown = true
			continue
		}
		var throttled *transport.ThrottledError
		if !errors.As(err, &throttled) {
			return out, n, err
		}
		pause := throttled.RetryAfter
		if pause == 0 {
			pause = s.jitteredBackoff(attempt)
		}
		s.client.Gate().Defer(pause)
		if !op.ReadOnly() || attempt+1 >= maxReadAttempts || time.Since(start)+pause > readRetryBudget {
			return out, n, err
		}
	}
}

// EnsureVersion returns the negotiated schema version, probing the endpoint
// once if no response has reported a ServerVersionInfo yet.
func (s *Session) EnsureVersion(ctx context.Context) (wire.Version, error) {
	s.mu.Lock()
	learned := s.learned
	version := s.version
	s.mu.Unlock()
	if learned {
		return version, nil
	}
	_, err := Call[wire.FolderResponse](ctx, s, wire.GetFolder{IDs: wire.FolderIDs{wire.Distinguished("msgfolderroot")}})
	if err != nil {
		return 0, fmt.Errorf("negotiate ews version: %w", err)
	}
	return s.Version(), nil
}

// send runs one attempt. A failed write that the server may have executed
// matches [transport.ErrOutcomeUnknown].
func send[T any](ctx context.Context, s *Session, op wire.Operation, v wire.Version) (T, int, error) {
	out, n, err := roundTrip[T](ctx, s, op, v)
	if err != nil && !op.ReadOnly() && mayHaveExecuted(err) {
		err = fmt.Errorf("%w: %w", transport.ErrOutcomeUnknown, err)
	}
	return out, n, err
}

func roundTrip[T any](ctx context.Context, s *Session, op wire.Operation, v wire.Version) (T, int, error) {
	var zero T
	body, err := wire.EncodeRequest(op, v)
	if err != nil {
		return zero, 0, err
	}
	resp, err := s.client.Do(ctx, transport.Request{
		SOAPAction: wire.SOAPAction(op),
		Body:       body,
		Idempotent: op.ReadOnly(),
	})
	if err != nil {
		return zero, 0, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusInternalServerError {
		return zero, len(resp.Body), &StatusError{StatusCode: resp.StatusCode}
	}
	out, meta, err := wire.DecodeResponse[T](resp.Body)
	if meta.ServerVersion != nil {
		s.observe(meta.ServerVersion.Negotiated())
	}
	switch {
	case meta.Throttle != nil:
		return out, len(resp.Body), &transport.ThrottledError{RetryAfter: meta.Throttle.BackOff, Code: meta.Throttle.Code}
	case err != nil:
		return zero, len(resp.Body), err
	case resp.StatusCode != http.StatusOK:
		return zero, len(resp.Body), fmt.Errorf("%w: HTTP 500 without soap fault", wire.ErrMalformedResponse)
	}
	return out, len(resp.Body), nil
}

// mayHaveExecuted reports failures that leave a transmitted write's effect
// unknown: 5xx statuses, unreadable responses, and faults other than the
// pre-dispatch ones. transport already classifies its own errors.
func mayHaveExecuted(err error) bool {
	var status *StatusError
	if errors.As(err, &status) {
		return status.StatusCode >= http.StatusInternalServerError
	}
	var fault *wire.SoapFault
	if errors.As(err, &fault) {
		return !wire.HasCode(err, preDispatchFaults...)
	}
	return errors.Is(err, wire.ErrMalformedResponse)
}

func (s *Session) learnVersionFor(ctx context.Context, op wire.Operation) error {
	s.mu.Lock()
	known := s.learned || op.MinVersion() <= s.version
	s.mu.Unlock()
	if known {
		return nil
	}
	_, err := Call[wire.FolderResponse](ctx, s, wire.GetFolder{IDs: wire.FolderIDs{wire.Distinguished("msgfolderroot")}})
	if err != nil {
		return fmt.Errorf("negotiate ews version: %w", err)
	}
	return nil
}

func (s *Session) observe(v wire.Version) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = min(v, s.ceiling)
	s.learned = true
}

// stepDown reports whether a version below the rejected one is left to try.
func (s *Session) stepDown(rejected wire.Version) bool {
	lower := rejected.Lower()
	if lower == rejected {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ceiling = min(s.ceiling, lower)
	s.version = min(s.version, s.ceiling)
	return true
}

// jitteredBackoff keeps 50-100% of the doubled pause so concurrent clients do
// not retry in lockstep.
func (s *Session) jitteredBackoff(attempt int) time.Duration {
	d := s.backoff << attempt
	return d/2 + rand.N(d/2+1)
}
