package store

import (
	"fmt"
	"sync"
)

// LifecycleRegistry coordinates per-account shared cache opens, exclusive
// initialization, and exclusive removal across goroutines and OS processes.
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

// NewLifecycleRegistry returns an empty per-account lifecycle registry.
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

// IsSealed reports whether an account's lifecycle gate was irreversibly sealed
// after failing to restore shared lock ownership during an aborted removal.
func (r *LifecycleRegistry) IsSealed(accountDir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.accounts[accountDir]
	return ok && state.sealed
}

// SharedLease represents an open handle's shared ownership of an account cache.
type SharedLease struct {
	registry    *LifecycleRegistry
	key         string
	paths       AccountPaths
	accountLock *fileLock

	mu       sync.Mutex
	released bool
}

// Release relinquishes the shared account lock and decrements the active handle count.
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

// InitLock serializes first-time key creation, database open, and schema migration.
type InitLock struct {
	mu   sync.Mutex
	lock *fileLock
}

// Release frees the exclusive initialization lock.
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

// LifecycleGate holds exclusive removal rights for an account cache.
//
// If shared lock ownership cannot be restored when aborting removal, the gate
// seals the account irreversibly and retains the OS lifecycle lock until
// process exit (ADR 0029).
type LifecycleGate struct {
	registry            *LifecycleRegistry
	key                 string
	lease               *SharedLease
	unopenedAccountLock *fileLock
	lifecycleLock       *fileLock

	mu     sync.Mutex
	active bool
}

// AcquireShared acquires a shared lifecycle lease for an open account handle.
// Multiple handles for the same account can hold shared leases concurrently.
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

// AcquireInit acquires the short-lived exclusive initialization lock for an account.
func (r *LifecycleRegistry) AcquireInit(paths AccountPaths) (*InitLock, error) {
	lock, err := lockFileExclusive(paths.InitLockPath)
	if err != nil {
		return nil, err
	}
	return &InitLock{lock: lock}, nil
}

// AcquireRemovalGate upgrades an open handle's shared lease to exclusive removal ownership.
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

// AcquireUnopenedRemoval acquires exclusive removal ownership when no handle is open.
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

// RestoreShared restores shared lock ownership on an open lease and releases
// the lifecycle gate. If restoration fails, the account is sealed irreversibly.
func (g *LifecycleGate) RestoreShared() error {
	lease, unopenedLock, lifecycleLock, active := g.deactivate()
	if !active {
		return nil
	}
	if lease != nil {
		if err := lease.accountLock.restoreShared(); err != nil {
			// Block all future opens and removals until process exit if shared ownership is lost.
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

// CompleteRemoval releases the exclusive locks after the database handle has closed.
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

// Close ensures an abandoned gate either restores shared ownership (sealing on
// failure) or releases unopened locks.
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
