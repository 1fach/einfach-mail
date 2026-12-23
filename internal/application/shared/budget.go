package shared

import "time"

// Synchronization budgets for one sync attempt of one mail folder or calendar view.
const (
	MaxDeltaPagesPerAttempt  = 1_000
	MaxDeltaResetsPerAttempt = 1
	MaxSyncResponseBytes     = 64 * 1024 * 1024
)

// MailSyncWindow is how far back an account's first mail sync reaches. The
// cutoff is fixed per account once stored.
const MailSyncWindow = 90 * 24 * time.Hour

func MailSyncCutoff(startedAt time.Time) time.Time {
	return startedAt.Add(-MailSyncWindow)
}

// SyncAttempt tracks the budget and cursors of one delta sync attempt. A cursor
// is the opaque continuation link. A SyncAttempt is used by one goroutine.
type SyncAttempt struct {
	seenInitial bool
	seen        map[string]struct{}
	pages       int
	bytes       int
	resets      int
}

func NewSyncAttempt() *SyncAttempt {
	return &SyncAttempt{seen: make(map[string]struct{})}
}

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

// AcceptPage checks a received page before it is committed.
func (a *SyncAttempt) AcceptPage(responseBytes int, nextCursor string, hasNext bool) error {
	if err := a.AddResponseBytes(responseBytes); err != nil {
		return err
	}
	if hasNext && a.hasSeen(nextCursor, false) {
		return ErrRepeatedCursor
	}
	return nil
}

func (a *SyncAttempt) AddResponseBytes(responseBytes int) error {
	if responseBytes < 0 || responseBytes > MaxSyncResponseBytes-a.bytes {
		return ErrResponseLimitExceeded
	}
	a.bytes += responseBytes
	return nil
}

func (a *SyncAttempt) PageCommitted(roundComplete bool) error {
	a.pages++
	if !roundComplete && a.pages >= MaxDeltaPagesPerAttempt {
		return ErrPageLimitExceeded
	}
	return nil
}

// RestartAfterReset is called after the cache started a replacement scan.
func (a *SyncAttempt) RestartAfterReset() error {
	a.resets++
	a.seenInitial = false
	clear(a.seen)
	if a.resets > MaxDeltaResetsPerAttempt {
		return ErrRepeatedDeltaReset
	}
	return nil
}

func (a *SyncAttempt) Pages() int { return a.pages }

func (a *SyncAttempt) hasSeen(cursor string, isInitial bool) bool {
	if isInitial {
		return a.seenInitial
	}
	_, seen := a.seen[cursor]
	return seen
}
