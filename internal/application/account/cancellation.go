package account

import "sync"

// OperationCancellation cancels one account connection or permission renewal
// until its provider starts the credential commit. After that point the
// operation completes and returns its actual result. It is safe for concurrent
// use. The zero value is not ready. Use NewOperationCancellation.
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

func NewOperationCancellation() *OperationCancellation {
	return &OperationCancellation{cancelled: make(chan struct{})}
}

func (c *OperationCancellation) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase == phaseActive {
		c.phase = phaseCancelled
		close(c.cancelled)
	}
}

func (c *OperationCancellation) Done() <-chan struct{} { return c.cancelled }

// BeginCredentialCommit returns ErrSignInCancelled when cancellation won first.
// Repeated calls after the commit started succeed.
func (c *OperationCancellation) BeginCredentialCommit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.phase == phaseCancelled {
		return ErrSignInCancelled
	}
	c.phase = phaseCommitStarted
	return nil
}
