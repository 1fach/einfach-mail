package account

import "sync"

// OperationCancellation cancels one account connection or permission
// renewal until its provider starts the credential commit. After that point
// the operation completes and returns its actual result. It is safe for
// concurrent use; the zero value is not ready, use NewOperationCancellation.
type OperationCancellation struct {
	mu        sync.Mutex
	phase     cancellationPhase
	cancelled chan struct{}
}

type cancellationPhase int

const (
	phaseActive cancellationPhase = iota
	phaseCancelled
	phaseCommitStarted
)

// NewOperationCancellation returns an uncancelled handle.
func NewOperationCancellation() *OperationCancellation {
	return &OperationCancellation{cancelled: make(chan struct{})}
}

// Cancel requests cancellation. It has no effect once the credential commit started.
func (c *OperationCancellation) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase == phaseActive {
		c.phase = phaseCancelled
		close(c.cancelled)
	}
}

// Done returns a channel closed when cancellation wins before the credential commit.
func (c *OperationCancellation) Done() <-chan struct{} { return c.cancelled }

// BeginCredentialCommit marks the start of the credential write. It returns
// ErrSignInCancelled when cancellation won first. Repeated calls after the
// commit started succeed.
func (c *OperationCancellation) BeginCredentialCommit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase == phaseCancelled {
		return ErrSignInCancelled
	}
	c.phase = phaseCommitStarted
	return nil
}
