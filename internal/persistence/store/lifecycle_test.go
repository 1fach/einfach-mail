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

	// Closing the underlying account-lock file descriptor forces flock(LOCK_UN/LOCK_SH)
	// inside RestoreShared to fail with EBADF through the real production code path.
	if err := lease.accountLock.file.Close(); err != nil {
		t.Fatalf("closing synthetic account lock fd failed: %v", err)
	}

	if err := gate.RestoreShared(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("RestoreShared with broken fd error = %v, want ErrUnavailable", err)
	}
	if !registry.IsSealed(paths.AccountDir) {
		t.Fatal("account was not marked sealed after failed RestoreShared")
	}

	// Ensure the retained OS lifecycle lock is cleaned up after assertions finish.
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
	// Cross-process check: an independent OS flock on lifecycle.lock must also see ErrInUse.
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
