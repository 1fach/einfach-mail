package shared

import "time"

// Synchronization budgets for one sync attempt of one mail folder or calendar view.
const (
	// MaxDeltaPagesPerAttempt is the most delta pages one attempt commits.
	MaxDeltaPagesPerAttempt = 1_000
	// MaxDeltaResetsPerAttempt is the most provider cursor resets one attempt accepts.
	MaxDeltaResetsPerAttempt = 1
	// MaxSyncResponseBytes is the most provider response-body bytes one attempt reads.
	MaxSyncResponseBytes = 64 * 1024 * 1024
)

// MailSyncWindow is how far back the first mail sync of an account reaches.
// The resulting cutoff is fixed per account once stored.
const MailSyncWindow = 90 * 24 * time.Hour

// MailSyncCutoff returns the initial mail cutoff for a sync started at startedAt.
func MailSyncCutoff(startedAt time.Time) time.Time {
	return startedAt.Add(-MailSyncWindow)
}

// SyncAttempt tracks the budget and cursors of one delta sync attempt.
//
// It detects a provider that repeats a cursor, resets too often, or exceeds
// the page or byte budget. A cursor is the opaque continuation link value;
// None is the initial request. A SyncAttempt is used by one goroutine.
type SyncAttempt struct {
	seenInitial bool
	seen        map[string]struct{}
	pages       int
	bytes       int
	resets      int
}

// NewSyncAttempt returns an attempt with its whole budget available.
func NewSyncAttempt() *SyncAttempt {
	return &SyncAttempt{seen: make(map[string]struct{})}
}

// StartRequest records the cursor of the next request. It returns
// ErrRepeatedCursor when this attempt already requested it since the last reset.
func (a *SyncAttempt) StartRequest(cursor string, isInitial bool) error {
	if a.hasSeen(cursor, isInitial) {
		return ErrRepeatedCursor
	}
	if isInitial {
		a.seenInitial = true
	} else {
		a.seen[cursor] = struct{}{}
	}
	return nil
}

// AcceptPage checks a received page before it is committed: its body size
// must fit the remaining byte budget and its next-page cursor, when it has
// one, must not repeat a cursor of this attempt.
func (a *SyncAttempt) AcceptPage(responseBytes int, nextCursor string, hasNext bool) error {
	if err := a.AddResponseBytes(responseBytes); err != nil {
		return err
	}
	if hasNext && a.hasSeen(nextCursor, false) {
		return ErrRepeatedCursor
	}
	return nil
}

// AddResponseBytes charges responseBytes to the attempt. It returns
// ErrResponseLimitExceeded once the total passes MaxSyncResponseBytes.
func (a *SyncAttempt) AddResponseBytes(responseBytes int) error {
	if responseBytes < 0 || responseBytes > MaxSyncResponseBytes-a.bytes {
		return ErrResponseLimitExceeded
	}
	a.bytes += responseBytes
	return nil
}

// PageCommitted counts a committed page. When the round is not complete it
// returns ErrPageLimitExceeded once the attempt reached MaxDeltaPagesPerAttempt.
func (a *SyncAttempt) PageCommitted(roundComplete bool) error {
	a.pages++
	if !roundComplete && a.pages >= MaxDeltaPagesPerAttempt {
		return ErrPageLimitExceeded
	}
	return nil
}

// RestartAfterReset forgets the cursors seen so far after the cache started
// a replacement scan. It returns ErrRepeatedDeltaReset once the attempt
// exceeds MaxDeltaResetsPerAttempt.
func (a *SyncAttempt) RestartAfterReset() error {
	a.resets++
	a.seenInitial = false
	clear(a.seen)
	if a.resets > MaxDeltaResetsPerAttempt {
		return ErrRepeatedDeltaReset
	}
	return nil
}

// Pages returns the number of committed pages.
func (a *SyncAttempt) Pages() int { return a.pages }

func (a *SyncAttempt) hasSeen(cursor string, isInitial bool) bool {
	if isInitial {
		return a.seenInitial
	}
	_, seen := a.seen[cursor]
	return seen
}
