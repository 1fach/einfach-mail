package store

import (
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func testAccountPaths(t *testing.T, accountID string) AccountPaths {
	t.Helper()
	paths, err := PathsForAccount(t.TempDir(), accountID)
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	return paths
}

func TestLifecycleRegistry_SharedAndExclusiveContention(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-account")

	first, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("first AcquireShared failed: %v", err)
	}
	second, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("second AcquireShared failed: %v", err)
	}

	if _, err := registry.AcquireUnopenedRemoval(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireUnopenedRemoval while open error = %v, want ErrInUse", err)
	}
	if _, err := registry.AcquireRemovalGate(first); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireRemovalGate with sibling open error = %v, want ErrInUse", err)
	}

	if err := second.Release(); err != nil {
		t.Fatalf("second.Release failed: %v", err)
	}
	if _, err := registry.AcquireUnopenedRemoval(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireUnopenedRemoval while first still open error = %v, want ErrInUse", err)
	}

	gate, err := registry.AcquireRemovalGate(first)
	if err != nil {
		t.Fatalf("AcquireRemovalGate after sibling closed failed: %v", err)
	}
	if _, err := registry.AcquireShared(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireShared during active removal gate error = %v, want ErrInUse", err)
	}

	if err := gate.RestoreShared(); err != nil {
		t.Fatalf("RestoreShared failed: %v", err)
	}
	reopened, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared after RestoreShared failed: %v", err)
	}
	if err := reopened.Release(); err != nil {
		t.Fatalf("reopened.Release failed: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("first.Release failed: %v", err)
	}

	unopenedGate, err := registry.AcquireUnopenedRemoval(paths)
	if err != nil {
		t.Fatalf("AcquireUnopenedRemoval after all closed failed: %v", err)
	}
	if err := unopenedGate.CompleteRemoval(); err != nil {
		t.Fatalf("CompleteRemoval failed: %v", err)
	}
}

func TestLifecycleRegistry_InitLockIsExclusive(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-init")

	first, err := registry.AcquireInit(paths)
	if err != nil {
		t.Fatalf("first AcquireInit failed: %v", err)
	}
	if _, err := registry.AcquireInit(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("second AcquireInit error = %v, want ErrInUse", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("first.Release failed: %v", err)
	}
	second, err := registry.AcquireInit(paths)
	if err != nil {
		t.Fatalf("AcquireInit after Release failed: %v", err)
	}
	if err := second.Release(); err != nil {
		t.Fatalf("second.Release failed: %v", err)
	}
}

func TestLifecycleGate_FailedRestoreIrreversiblySealsAccount(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-seal")

	lease, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared failed: %v", err)
	}
	gate, err := registry.AcquireRemovalGate(lease)
	if err != nil {
		t.Fatalf("AcquireRemovalGate failed: %v", err)
	}

	// Closing the descriptor makes flock in RestoreShared fail with EBADF through
	// the production path.
	if err := lease.accountLock.file.Close(); err != nil {
		t.Fatalf("closing synthetic account lock fd failed: %v", err)
	}

	if err := gate.RestoreShared(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("RestoreShared with broken fd error = %v, want ErrUnavailable", err)
	}
	if !registry.IsSealed(paths.AccountDir) {
		t.Fatal("account was not marked sealed after failed RestoreShared")
	}

	t.Cleanup(func() {
		registry.mu.Lock()
		state := registry.accounts[paths.AccountDir]
		var retained *fileLock
		if state != nil {
			retained = state.retainedLifecycleLock
			state.retainedLifecycleLock = nil
		}
		registry.mu.Unlock()
		if retained != nil {
			_ = retained.unlock()
		}
	})

	if _, err := registry.AcquireShared(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireShared on sealed account error = %v, want ErrInUse", err)
	}
	if _, err := registry.AcquireUnopenedRemoval(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireUnopenedRemoval on sealed account error = %v, want ErrInUse", err)
	}
	// A separate flock stands in for another process.
	if _, err := lockFileShared(paths.LifecycleLockPath); !errors.Is(err, ErrInUse) {
		t.Fatalf("OS lockFileShared on sealed lifecycle lock error = %v, want ErrInUse", err)
	}
}

func TestFileLock_UnlockReleasesEvenWithDuplicatedDescriptor(t *testing.T) {
	t.Parallel()

	lockPath := filepath.Join(t.TempDir(), "account", "mail-cache.lock")
	modes := []struct {
		name    string
		acquire func(string) (*fileLock, error)
	}{
		{name: "shared", acquire: lockFileShared},
		{name: "exclusive", acquire: lockFileExclusive},
	}

	for _, tt := range modes {
		t.Run(tt.name, func(t *testing.T) {
			lock, err := tt.acquire(lockPath)
			if err != nil {
				t.Fatalf("acquire(%s) failed: %v", tt.name, err)
			}
			dupFD, err := unix.Dup(int(lock.file.Fd()))
			if err != nil {
				t.Fatalf("unix.Dup failed: %v", err)
			}
			defer func() { _ = unix.Close(dupFD) }()

			if err := lock.unlock(); err != nil {
				t.Fatalf("unlock failed: %v", err)
			}

			competing, err := lockFileExclusive(lockPath)
			if err != nil {
				t.Fatalf("competing lockFileExclusive failed while dup FD open: %v", err)
			}
			if err := competing.unlock(); err != nil {
				t.Fatalf("competing unlock failed: %v", err)
			}
		})
	}
}

func TestOpenExclusiveGate_ContentionReleasesLeaseWithoutSealing(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-open-gate-contention")

	first, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("first AcquireShared failed: %v", err)
	}
	second, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("second AcquireShared failed: %v", err)
	}
	if _, err := registry.AcquireOpenExclusiveGate(first); !errors.Is(err, ErrInUse) {
		t.Fatalf("gate with a sibling open error = %v, want ErrInUse", err)
	}
	if registry.IsSealed(paths.AccountDir) {
		t.Fatal("account sealed by in-process contention")
	}
	// The sibling is unaffected and the removal flag is clear again.
	if err := second.Release(); err != nil {
		t.Fatalf("second.Release failed: %v", err)
	}
	third, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared after a refused gate failed: %v", err)
	}
	if err := third.Release(); err != nil {
		t.Fatalf("third.Release failed: %v", err)
	}

	// Another process holds a shared account lock, so only the flock upgrade fails.
	other, err := lockFileShared(paths.AccountLockPath)
	if err != nil {
		t.Fatalf("other process lock failed: %v", err)
	}
	lone, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared failed: %v", err)
	}
	if _, err := registry.AcquireOpenExclusiveGate(lone); !errors.Is(err, ErrInUse) {
		t.Fatalf("gate against another process error = %v, want ErrInUse", err)
	}
	if registry.IsSealed(paths.AccountDir) {
		t.Fatal("account sealed by cross-process contention")
	}
	if err := other.unlock(); err != nil {
		t.Fatalf("other.unlock failed: %v", err)
	}
	// The failed gate released the lease and every lock it took.
	gate, err := registry.AcquireUnopenedRemoval(paths)
	if err != nil {
		t.Fatalf("AcquireUnopenedRemoval after a refused gate failed: %v", err)
	}
	if err := gate.CompleteRemoval(); err != nil {
		t.Fatalf("CompleteRemoval failed: %v", err)
	}
}

func TestOpenExclusiveGate_RestoreAndAbortAreIdempotent(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-open-gate-restore")

	lease, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared failed: %v", err)
	}
	gate, err := registry.AcquireOpenExclusiveGate(lease)
	if err != nil {
		t.Fatalf("AcquireOpenExclusiveGate failed: %v", err)
	}
	if _, err := registry.AcquireShared(paths); !errors.Is(err, ErrInUse) {
		t.Fatalf("AcquireShared during the gate error = %v, want ErrInUse", err)
	}
	if err := gate.RestoreSharedForOpen(); err != nil {
		t.Fatalf("RestoreSharedForOpen failed: %v", err)
	}
	if err := gate.RestoreSharedForOpen(); err != nil {
		t.Fatalf("second RestoreSharedForOpen failed: %v", err)
	}
	// Abort after a restore must keep the lease the caller still owns.
	if err := gate.AbortForOpen(); err != nil {
		t.Fatalf("AbortForOpen after restore failed: %v", err)
	}
	if _, err := lockFileExclusive(paths.AccountLockPath); !errors.Is(err, ErrInUse) {
		t.Fatalf("account lock after restore error = %v, want ErrInUse", err)
	}
	sibling, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared after restore failed: %v", err)
	}
	for _, lease := range []*SharedLease{sibling, lease} {
		if err := lease.Release(); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	}

	again, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared failed: %v", err)
	}
	abortable, err := registry.AcquireOpenExclusiveGate(again)
	if err != nil {
		t.Fatalf("second AcquireOpenExclusiveGate failed: %v", err)
	}
	if err := abortable.AbortForOpen(); err != nil {
		t.Fatalf("AbortForOpen failed: %v", err)
	}
	if err := abortable.AbortForOpen(); err != nil {
		t.Fatalf("second AbortForOpen failed: %v", err)
	}
	if err := abortable.RestoreSharedForOpen(); err != nil {
		t.Fatalf("RestoreSharedForOpen after abort failed: %v", err)
	}
	unopened, err := registry.AcquireUnopenedRemoval(paths)
	if err != nil {
		t.Fatalf("AcquireUnopenedRemoval after abort failed: %v", err)
	}
	if err := unopened.CompleteRemoval(); err != nil {
		t.Fatalf("CompleteRemoval failed: %v", err)
	}
}

func TestOpenExclusiveGate_FailedRestoreReleasesLeaseWithoutSealing(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-open-gate-os-failure")

	lease, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared failed: %v", err)
	}
	gate, err := registry.AcquireOpenExclusiveGate(lease)
	if err != nil {
		t.Fatalf("AcquireOpenExclusiveGate failed: %v", err)
	}
	// A closed descriptor makes flock fail in restoreShared.
	if err := lease.accountLock.file.Close(); err != nil {
		t.Fatalf("closing synthetic account lock fd failed: %v", err)
	}
	if err := gate.RestoreSharedForOpen(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("RestoreSharedForOpen with broken fd error = %v, want ErrUnavailable", err)
	}
	if registry.IsSealed(paths.AccountDir) {
		t.Fatal("no handle was open, so the account must not be sealed")
	}
	reopened, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatalf("AcquireShared after a failed restore error = %v", err)
	}
	if err := reopened.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	exclusive, err := registry.AcquireUnopenedRemoval(paths)
	if err != nil {
		t.Fatalf("exclusive gate after a failed restore: %v", err)
	}
	if err := exclusive.CompleteRemoval(); err != nil {
		t.Fatal(err)
	}
}

func TestTryAcquireOpenExclusiveGate_RetainsLeaseOnExternalContention(t *testing.T) {
	t.Parallel()

	registry := NewLifecycleRegistry()
	paths := testAccountPaths(t, "synthetic-optional-open-gate")
	lease, err := registry.AcquireShared(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	external, err := lockFileShared(paths.AccountLockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer external.unlock()

	gate, acquired, err := registry.TryAcquireOpenExclusiveGate(lease)
	if gate != nil || acquired || err != nil {
		t.Fatalf("optional gate acquired = %v, err = %v, want (false, nil)", acquired, err)
	}
	if err := external.unlock(); err != nil {
		t.Fatal(err)
	}
	probe, err := lockFileExclusive(paths.AccountLockPath)
	if err == nil {
		_ = probe.unlock()
	}
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("exclusive probe error = %v, want ErrInUse", err)
	}
	gate, acquired, err = registry.TryAcquireOpenExclusiveGate(lease)
	if err != nil || !acquired {
		t.Fatalf("optional gate retry acquired = %v, err = %v, want (true, nil)", acquired, err)
	}
	if err := gate.AbortForOpen(); err != nil {
		t.Fatal(err)
	}
}
