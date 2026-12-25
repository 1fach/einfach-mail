package store

import (
	"errors"
	"fmt"
	"sync"
)

// LifecycleRegistry coordinates shared opens, initialization, and removal of
// account caches across goroutines and processes.
type LifecycleRegistry struct {
	mu       sync.Mutex
	accounts map[string]*accountLifecycle
}

type accountLifecycle struct {
	readers               int
	removing              bool
	sealed                bool
	retainedLifecycleLock *fileLock
}

func NewLifecycleRegistry() *LifecycleRegistry {
	return &LifecycleRegistry{
		accounts: map[string]*accountLifecycle{},
	}
}

func (r *LifecycleRegistry) stateLocked(key string) *accountLifecycle {
	state, ok := r.accounts[key]
	if !ok {
		state = &accountLifecycle{}
		r.accounts[key] = state
	}
	return state
}

func (r *LifecycleRegistry) IsSealed(accountDir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.accounts[accountDir]
	return ok && state.sealed
}

type SharedLease struct {
	registry    *LifecycleRegistry
	key         string
	paths       AccountPaths
	accountLock *fileLock

	mu       sync.Mutex
	released bool
}

func (l *SharedLease) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return nil
	}
	l.released = true
	lock := l.accountLock
	l.mu.Unlock()

	err := lock.unlock()
	l.registry.decrementReader(l.key)
	return err
}

// InitLock serializes key creation, database open, and schema migration.
type InitLock struct {
	mu   sync.Mutex
	lock *fileLock
}

func (l *InitLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	lock := l.lock
	l.lock = nil
	l.mu.Unlock()

	if lock == nil {
		return nil
	}
	return lock.unlock()
}

// LifecycleGate seals the account and keeps the OS lifecycle lock until process
// exit if aborting a removal cannot restore the shared lock.
type LifecycleGate struct {
	registry            *LifecycleRegistry
	key                 string
	lease               *SharedLease
	unopenedAccountLock *fileLock
	lifecycleLock       *fileLock

	mu     sync.Mutex
	active bool
}

func (r *LifecycleRegistry) AcquireShared(paths AccountPaths) (*SharedLease, error) {
	if err := r.ensureCanOpen(paths.AccountDir); err != nil {
		return nil, err
	}

	lifecycleLock, err := lockFileShared(paths.LifecycleLockPath)
	if err != nil {
		return nil, err
	}
	accountLock, err := lockFileShared(paths.AccountLockPath)
	if err != nil {
		_ = lifecycleLock.unlock()
		return nil, err
	}
	if err := lifecycleLock.unlock(); err != nil {
		_ = accountLock.unlock()
		return nil, err
	}

	if err := r.registerReader(paths.AccountDir); err != nil {
		_ = accountLock.unlock()
		return nil, err
	}

	return &SharedLease{
		registry:    r,
		key:         paths.AccountDir,
		paths:       paths,
		accountLock: accountLock,
	}, nil
}

func (r *LifecycleRegistry) AcquireInit(paths AccountPaths) (*InitLock, error) {
	lock, err := lockFileExclusive(paths.InitLockPath)
	if err != nil {
		return nil, err
	}
	return &InitLock{lock: lock}, nil
}

// AcquireRemovalGate upgrades the lease's shared lock to exclusive.
func (r *LifecycleRegistry) AcquireRemovalGate(lease *SharedLease) (*LifecycleGate, error) {
	if lease == nil {
		return nil, fmt.Errorf("nil shared lease: %w", ErrUnavailable)
	}
	if err := r.beginRemoval(lease.key, 1); err != nil {
		return nil, err
	}

	lifecycleLock, err := lockFileExclusive(lease.paths.LifecycleLockPath)
	if err != nil {
		r.endRemoval(lease.key)
		return nil, err
	}

	if err := lease.accountLock.tryUpgradeExclusive(); err != nil {
		return nil, r.rollbackFailedUpgrade(lease, lifecycleLock, err)
	}

	return &LifecycleGate{
		registry:      r,
		key:           lease.key,
		lease:         lease,
		lifecycleLock: lifecycleLock,
		active:        true,
	}, nil
}

// AcquireOpenExclusiveGate upgrades the lease's shared lock to exclusive while
// Open migrates or rolls back the cache. No handle is open yet, so a failure
// releases the lease and never seals the account.
func (r *LifecycleRegistry) AcquireOpenExclusiveGate(lease *SharedLease) (*LifecycleGate, error) {
	if lease == nil {
		return nil, fmt.Errorf("nil shared lease: %w", ErrUnavailable)
	}
	if err := r.beginRemoval(lease.key, 1); err != nil {
		_ = lease.Release()
		return nil, err
	}

	lifecycleLock, err := lockFileExclusive(lease.paths.LifecycleLockPath)
	if err != nil {
		_ = lease.Release()
		r.endRemoval(lease.key)
		return nil, err
	}

	if err := lease.accountLock.tryUpgradeExclusive(); err != nil {
		_ = lease.Release()
		r.endRemoval(lease.key)
		_ = lifecycleLock.unlock()
		return nil, err
	}

	return &LifecycleGate{
		registry:      r,
		key:           lease.key,
		lease:         lease,
		lifecycleLock: lifecycleLock,
		active:        true,
	}, nil
}

// TryAcquireOpenExclusiveGate reserves optional maintenance without losing a
// valid shared lease on contention. No SQLite handle exists for this lease.
func (r *LifecycleRegistry) TryAcquireOpenExclusiveGate(lease *SharedLease) (*LifecycleGate, bool, error) {
	if lease == nil {
		return nil, false, fmt.Errorf("nil shared lease: %w", ErrUnavailable)
	}
	if err := r.beginRemoval(lease.key, 1); err != nil {
		return nil, false, nil
	}

	lifecycleLock, err := lockFileExclusive(lease.paths.LifecycleLockPath)
	if err != nil {
		r.endRemoval(lease.key)
		if errors.Is(err, ErrInUse) {
			return nil, false, nil
		}
		return nil, false, err
	}

	gate := &LifecycleGate{
		registry:      r,
		key:           lease.key,
		lease:         lease,
		lifecycleLock: lifecycleLock,
		active:        true,
	}
	if err := lease.accountLock.tryUpgradeExclusive(); err != nil {
		if errors.Is(err, ErrInUse) {
			return nil, false, gate.RestoreSharedForOpen()
		}
		_ = gate.AbortForOpen()
		return nil, false, err
	}
	return gate, true, nil
}

func (r *LifecycleRegistry) AcquireUnopenedRemoval(paths AccountPaths) (*LifecycleGate, error) {
	if err := r.beginRemoval(paths.AccountDir, 0); err != nil {
		return nil, err
	}

	lifecycleLock, err := lockFileExclusive(paths.LifecycleLockPath)
	if err != nil {
		r.endRemoval(paths.AccountDir)
		return nil, err
	}
	accountLock, err := lockFileExclusive(paths.AccountLockPath)
	if err != nil {
		r.endRemoval(paths.AccountDir)
		_ = lifecycleLock.unlock()
		return nil, err
	}

	return &LifecycleGate{
		registry:            r,
		key:                 paths.AccountDir,
		unopenedAccountLock: accountLock,
		lifecycleLock:       lifecycleLock,
		active:              true,
	}, nil
}

func (g *LifecycleGate) RestoreShared() error {
	lease, unopenedLock, lifecycleLock, active := g.deactivate()
	if !active {
		return nil
	}
	if lease != nil {
		if err := lease.accountLock.restoreShared(); err != nil {
			g.registry.sealAccount(g.key, lifecycleLock)
			return err
		}
	}
	if unopenedLock != nil {
		_ = unopenedLock.unlock()
	}
	g.registry.endRemoval(g.key)
	return lifecycleLock.unlock()
}

// RestoreSharedForOpen downgrades a gate from AcquireOpenExclusiveGate back to
// the shared lease. If the OS cannot restore the shared lock, it releases the
// lease instead of sealing the account, because no handle is open. It is
// idempotent.
func (g *LifecycleGate) RestoreSharedForOpen() error {
	lease, _, lifecycleLock, active := g.deactivate()
	if !active {
		return nil
	}
	restoreErr := lease.accountLock.restoreShared()
	if restoreErr != nil {
		_ = lease.Release()
	}
	g.registry.endRemoval(g.key)
	unlockErr := lifecycleLock.unlock()
	if restoreErr != nil {
		return restoreErr
	}
	return unlockErr
}

// AbortForOpen releases the lease and the locks of a gate from
// AcquireOpenExclusiveGate that was not restored. It is idempotent and does
// nothing after RestoreSharedForOpen.
func (g *LifecycleGate) AbortForOpen() error {
	lease, _, lifecycleLock, active := g.deactivate()
	if !active {
		return nil
	}
	leaseErr := lease.Release()
	g.registry.endRemoval(g.key)
	if err := lifecycleLock.unlock(); err != nil && leaseErr == nil {
		leaseErr = err
	}
	return leaseErr
}

// CompleteRemoval releases the locks after the database handle has closed.
func (g *LifecycleGate) CompleteRemoval() error {
	lease, unopenedLock, lifecycleLock, active := g.deactivate()
	if !active {
		return nil
	}
	var firstErr error
	if lease != nil {
		firstErr = lease.Release()
	}
	if unopenedLock != nil {
		if err := unopenedLock.unlock(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	g.registry.endRemoval(g.key)
	if err := lifecycleLock.unlock(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (g *LifecycleGate) deactivate() (*SharedLease, *fileLock, *fileLock, bool) {
	if g == nil {
		return nil, nil, nil, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return nil, nil, nil, false
	}
	g.active = false
	return g.lease, g.unopenedAccountLock, g.lifecycleLock, true
}

// Close restores an abandoned gate's shared lease, or releases the locks if no
// handle was open.
func (g *LifecycleGate) Close() {
	if g == nil {
		return
	}
	if g.lease != nil {
		_ = g.RestoreShared()
		return
	}
	_ = g.CompleteRemoval()
}

func (r *LifecycleRegistry) ensureCanOpen(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(key)
	if state.sealed || state.removing {
		return ErrInUse
	}
	return nil
}

func (r *LifecycleRegistry) registerReader(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(key)
	if state.sealed || state.removing {
		return ErrInUse
	}
	state.readers++
	return nil
}

func (r *LifecycleRegistry) decrementReader(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if state, ok := r.accounts[key]; ok && state.readers > 0 {
		state.readers--
	}
}

func (r *LifecycleRegistry) beginRemoval(key string, expectedReaders int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(key)
	if state.sealed || state.removing || state.readers != expectedReaders {
		return ErrInUse
	}
	state.removing = true
	return nil
}

func (r *LifecycleRegistry) endRemoval(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if state, ok := r.accounts[key]; ok {
		state.removing = false
	}
}

func (r *LifecycleRegistry) sealAccount(key string, retainedLifecycleLock *fileLock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.stateLocked(key)
	state.sealed = true
	state.removing = true
	state.retainedLifecycleLock = retainedLifecycleLock
}

func (r *LifecycleRegistry) rollbackFailedUpgrade(
	lease *SharedLease,
	lifecycleLock *fileLock,
	upgradeErr error,
) error {
	if restoreErr := lease.accountLock.restoreShared(); restoreErr != nil {
		r.sealAccount(lease.key, lifecycleLock)
		return restoreErr
	}
	r.endRemoval(lease.key)
	_ = lifecycleLock.unlock()
	return upgradeErr
}
