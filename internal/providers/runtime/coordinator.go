// Package runtime coordinates cancellable account-scoped provider operations
// with cooperative context cancellation and graceful shutdown.
package runtime

import (
	"context"
	"errors"
	"sync"

	appaccount "einfach-mail/internal/application/account"
)

// ErrClosed reports that the runtime coordinator has been closed and no longer
// accepts new operations.
var ErrClosed = errors.New("provider runtime is closed")

// Coordinator tracks active provider operations, propagates cancellation
// cooperatively through context.Context, and supports graceful draining via
// Wait, Shutdown, and Close. Its zero value is ready for use.
type Coordinator struct {
	mu         sync.Mutex
	closed     bool
	active     int
	idleCh     chan struct{}
	rootCtx    context.Context
	rootCancel context.CancelCauseFunc
}

// NewCoordinator constructs a ready-to-use provider runtime coordinator.
func NewCoordinator() *Coordinator {
	c := &Coordinator{}
	c.mu.Lock()
	c.ensureRootLocked()
	c.mu.Unlock()
	return c
}

func (c *Coordinator) ensureRootLocked() {
	if c.rootCtx == nil {
		c.rootCtx, c.rootCancel = context.WithCancelCause(context.Background())
	}
}

// Cancel requests cooperative cancellation of all currently running operations
// without closing the coordinator. New operations started afterward receive a
// fresh cancellation context.
func (c *Coordinator) Cancel() {
	c.mu.Lock()
	c.ensureRootLocked()
	prevCancel := c.rootCancel
	if !c.closed {
		c.rootCtx, c.rootCancel = context.WithCancelCause(context.Background())
	}
	c.mu.Unlock()

	prevCancel(context.Canceled)
}

// Close marks the coordinator closed, cancels all active operations, and waits
// until every active operation has exited.
func (c *Coordinator) Close() error {
	return c.Shutdown(context.Background())
}

// Shutdown marks the coordinator closed, cancels all active operations, and
// waits until active operations drain or ctx expires.
func (c *Coordinator) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	c.ensureRootLocked()
	c.closed = true
	cancel := c.rootCancel
	c.mu.Unlock()

	cancel(ErrClosed)
	return c.Wait(ctx)
}

// Wait blocks until all currently active operations complete or ctx is done.
func (c *Coordinator) Wait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		c.mu.Lock()
		if c.active == 0 {
			c.mu.Unlock()
			return nil
		}
		ch := c.idleCh
		c.mu.Unlock()

		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// ActiveCount returns the number of currently running operations.
func (c *Coordinator) ActiveCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}

// IsClosed reports whether Close or Shutdown has been called.
func (c *Coordinator) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Coordinator) begin() (context.Context, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureRootLocked()
	if c.closed {
		return nil, ErrClosed
	}
	if c.active == 0 {
		c.idleCh = make(chan struct{})
	}
	c.active++
	return c.rootCtx, nil
}

func (c *Coordinator) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active--
	if c.active == 0 && c.idleCh != nil {
		close(c.idleCh)
		c.idleCh = nil
	}
}

// Run executes op under a context that cancels cooperatively when either ctx
// is cancelled or the coordinator is cancelled/closed. If c is nil, op runs
// directly under ctx.
func Run[T any](
	ctx context.Context,
	c *Coordinator,
	op func(opCtx context.Context) (T, error),
) (T, error) {
	var zero T
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if c == nil {
		return op(ctx)
	}
	rootCtx, err := c.begin()
	if err != nil {
		return zero, err
	}
	defer c.end()

	opCtx, opCancel := context.WithCancelCause(ctx)
	defer opCancel(nil)

	stop := context.AfterFunc(rootCtx, func() {
		opCancel(context.Cause(rootCtx))
	})
	defer stop()

	return op(opCtx)
}

// RunWithAccountCancellation executes an account connection or reauthorization
// operation whose cancellation is ordered against cancellation.BeginCredentialCommit.
//
// Before BeginCredentialCommit succeeds, cancelling ctx, cancellation, or c
// cancels opCtx and returns appaccount.ErrSignInCancelled. Once
// BeginCredentialCommit succeeds, cancellation has no effect so credential
// persistence and active session state cannot diverge.
func RunWithAccountCancellation[T any](
	ctx context.Context,
	c *Coordinator,
	cancellation *appaccount.OperationCancellation,
	op func(opCtx context.Context) (T, error),
) (T, error) {
	var zero T
	if ctx == nil {
		ctx = context.Background()
	}
	if cancellation == nil {
		cancellation = appaccount.NewOperationCancellation()
	}

	var rootCtx context.Context
	if c != nil {
		var err error
		rootCtx, err = c.begin()
		if err != nil {
			return zero, err
		}
		defer c.end()
	}

	stopCaller := context.AfterFunc(ctx, cancellation.Cancel)
	defer stopCaller()

	if rootCtx != nil {
		stopRoot := context.AfterFunc(rootCtx, cancellation.Cancel)
		defer stopRoot()
		if rootCtx.Err() != nil {
			cancellation.Cancel()
		}
	}
	if ctx.Err() != nil {
		cancellation.Cancel()
	}

	if isCancelled(cancellation) {
		return zero, appaccount.ErrSignInCancelled
	}

	res, err := runWithWatchedCancellation(cancellation, op)
	if err != nil {
		if isCancelled(cancellation) && (errors.Is(err, context.Canceled) || errors.Is(err, appaccount.ErrSignInCancelled)) {
			return zero, appaccount.ErrSignInCancelled
		}
		return zero, err
	}
	if isCancelled(cancellation) {
		return zero, appaccount.ErrSignInCancelled
	}
	return res, nil
}

func runWithWatchedCancellation[T any](
	cancellation *appaccount.OperationCancellation,
	op func(opCtx context.Context) (T, error),
) (T, error) {
	opCtx, opCancel := context.WithCancelCause(context.Background())
	defer opCancel(nil)

	done := make(chan struct{})
	var watcherWG sync.WaitGroup
	watcherWG.Add(1)
	go func() {
		defer watcherWG.Done()
		select {
		case <-cancellation.Done():
			opCancel(appaccount.ErrSignInCancelled)
		case <-done:
		}
	}()

	res, err := op(opCtx)
	close(done)
	watcherWG.Wait()
	return res, err
}

func isCancelled(cancellation *appaccount.OperationCancellation) bool {
	select {
	case <-cancellation.Done():
		return true
	default:
		return false
	}
}
