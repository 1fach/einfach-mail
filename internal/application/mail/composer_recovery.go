package mail

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	domainmail "einfach-mail/internal/domain/mail"
)

// ErrComposerRecoveryStale is a write that a later one has already replaced. It
// changed nothing, and it is not a failure.
var ErrComposerRecoveryStale = errors.New("a later composer recovery write replaced this one")

// composerRecoveryOrder puts the writes of the kept message in the order they
// were asked, whatever order their goroutines run in. A save that was asked
// before a clear can then never bring back what the clear removed.
type composerRecoveryOrder struct {
	tickets atomic.Uint64

	mu      sync.Mutex
	applied uint64
}

// NextComposerRecoveryTicket numbers a write. Ask for it on the thread that
// decides the write, so the numbers follow the decisions, then hand it to
// KeepComposerRecovery or DropComposerRecovery on any goroutine.
func (w *MailWorkflow) NextComposerRecoveryTicket() uint64 {
	return w.recoveryOrder.tickets.Add(1)
}

// LoadComposerRecovery returns the message kept when the last session ended
// without sending or saving it. It reads the cache only. The snapshot is
// untrusted, and nothing is sent or saved to the server from it.
func (w *MailWorkflow) LoadComposerRecovery(ctx context.Context) (domainmail.ComposerRecovery, bool, error) {
	return w.cache.LoadComposerRecovery(ctx, w.accountID)
}

// KeepComposerRecovery replaces the kept message, unless a write with a later
// ticket has been applied. It is not a provider write: it takes no reservation
// and leaves no recovery marker, and it never touches the write markers of a
// send or a draft save.
func (w *MailWorkflow) KeepComposerRecovery(ctx context.Context, ticket uint64, recovery domainmail.ComposerRecovery) error {
	return w.applyComposerRecovery(ticket, func() error {
		return w.cache.SaveComposerRecovery(ctx, w.accountID, recovery)
	})
}

// DropComposerRecovery removes the kept message, unless a write with a later
// ticket has been applied.
func (w *MailWorkflow) DropComposerRecovery(ctx context.Context, ticket uint64) error {
	return w.applyComposerRecovery(ticket, func() error {
		return w.cache.ClearComposerRecovery(ctx, w.accountID)
	})
}

// applyComposerRecovery holds the order's lock across the cache write, so the
// ticket that is applied is the one that is stored. A write that fails still
// takes its turn: an older one must not follow it.
func (w *MailWorkflow) applyComposerRecovery(ticket uint64, write func() error) error {
	order := &w.recoveryOrder
	order.mu.Lock()
	defer order.mu.Unlock()
	if ticket <= order.applied {
		return ErrComposerRecoveryStale
	}
	order.applied = ticket
	return write()
}
