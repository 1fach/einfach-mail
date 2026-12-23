package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDataRoot(t *testing.T) {
	t.Run("explicit override wins over XDG_DATA_HOME", func(t *testing.T) {
		xdg := t.TempDir()
		override := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)

		got, err := ResolveDataRoot(override)
		if err != nil {
			t.Fatalf("ResolveDataRoot failed: %v", err)
		}
		if got != override {
			t.Fatalf("ResolveDataRoot = %q, want %q", got, override)
		}
	})

	t.Run("uses absolute XDG_DATA_HOME", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)

		got, err := ResolveDataRoot("")
		if err != nil {
			t.Fatalf("ResolveDataRoot failed: %v", err)
		}
		want := filepath.Join(xdg, AppDirName)
		if got != want {
			t.Fatalf("ResolveDataRoot = %q, want %q", got, want)
		}
	})

	t.Run("ignores relative XDG_DATA_HOME", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", "relative/path")
		got, err := ResolveDataRoot("")
		if err != nil {
			t.Fatalf("ResolveDataRoot failed: %v", err)
		}
		if !filepath.IsAbs(got) {
			t.Fatalf("ResolveDataRoot returned non-absolute path %q", got)
		}
	})
}

func TestPathsForAccount(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	accountID := "synthetic-user@example.test"

	paths, err := PathsForAccount(root, accountID)
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	if strings.Contains(paths.AccountDir, accountID) || strings.Contains(paths.CredentialKey, accountID) {
		t.Fatalf("account identifier leaked into paths or credential key: %+v", paths)
	}
	if filepath.Dir(paths.DatabasePath) != paths.AccountDir {
		t.Fatalf("DatabasePath %q not inside AccountDir %q", paths.DatabasePath, paths.AccountDir)
	}

	if _, err := PathsForAccount(root, "   "); !errors.Is(err, ErrInvalidData) {
		t.Fatalf("empty accountID error = %v, want ErrInvalidData", err)
	}
	if _, err := PathsForAccount("", accountID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty dataRoot error = %v, want ErrUnavailable", err)
	}
}

func TestEncryptedDataExists(t *testing.T) {
	t.Parallel()

	t.Run("absent files return false", func(t *testing.T) {
		t.Parallel()

		dbPath := filepath.Join(t.TempDir(), "mail.db")
		exists, err := EncryptedDataExists(dbPath)
		if err != nil {
			t.Fatalf("EncryptedDataExists failed: %v", err)
		}
		if exists {
			t.Fatal("EncryptedDataExists = true, want false")
		}
	})

	for _, suffix := range []string{"", "-wal", "-shm"} {
		t.Run("detects presence of suffix "+suffix, func(t *testing.T) {
			t.Parallel()

			dbPath := filepath.Join(t.TempDir(), "mail.db")
			if err := os.WriteFile(dbPath+suffix, []byte("synthetic"), 0o600); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}
			exists, err := EncryptedDataExists(dbPath)
			if err != nil {
				t.Fatalf("EncryptedDataExists failed: %v", err)
			}
			if !exists {
				t.Fatalf("EncryptedDataExists = false when %q exists", dbPath+suffix)
			}
		})
	}

	t.Run("fails closed when parent is not a directory", func(t *testing.T) {
		t.Parallel()

		blockedParent := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blockedParent, []byte("synthetic file"), 0o600); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
		_, err := EncryptedDataExists(filepath.Join(blockedParent, "mail.db"))
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("EncryptedDataExists error = %v, want ErrUnavailable", err)
		}
	})
}

func TestDatabaseIdentity(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mail.db")
	if err := os.WriteFile(dbPath, []byte("v1"), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	id, err := ReadDatabaseIdentity(dbPath)
	if err != nil {
		t.Fatalf("ReadDatabaseIdentity failed: %v", err)
	}
	matches, err := id.MatchesPath(dbPath)
	if err != nil || !matches {
		t.Fatalf("MatchesPath = (%v, %v), want (true, nil)", matches, err)
	}

	replacement := filepath.Join(dir, "replacement.db")
	if err := os.WriteFile(replacement, []byte("v2"), 0o600); err != nil {
		t.Fatalf("WriteFile replacement failed: %v", err)
	}
	if err := os.Rename(replacement, dbPath); err != nil {
		t.Fatalf("Rename failed: %v", err)
	}

	matches, err = id.MatchesPath(dbPath)
	if err != nil || matches {
		t.Fatalf("MatchesPath after replacement = (%v, %v), want (false, nil)", matches, err)
	}

	if err := os.Remove(dbPath); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	matches, err = id.MatchesPath(dbPath)
	if err != nil || matches {
		t.Fatalf("MatchesPath after delete = (%v, %v), want (false, nil)", matches, err)
	}
}

func TestRemoveDatabaseFiles(t *testing.T) {
	t.Parallel()

	t.Run("removes main database and sidecars idempotently", func(t *testing.T) {
		t.Parallel()

		dbPath := filepath.Join(t.TempDir(), "mail.db")
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.WriteFile(dbPath+suffix, []byte("synthetic"), 0o600); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}
		}

		if err := removeDatabaseFiles(dbPath); err != nil {
			t.Fatalf("removeDatabaseFiles failed: %v", err)
		}
		if err := removeDatabaseFiles(dbPath); err != nil {
			t.Fatalf("repeated removeDatabaseFiles failed: %v", err)
		}
		exists, err := EncryptedDataExists(dbPath)
		if err != nil || exists {
			t.Fatalf("EncryptedDataExists after removal = (%v, %v), want (false, nil)", exists, err)
		}
	})

	for _, suffix := range []string{"-wal", "-shm"} {
		t.Run("keeps main database when sidecar removal fails for "+suffix, func(t *testing.T) {
			t.Parallel()

			dbPath := filepath.Join(t.TempDir(), "mail.db")
			if err := os.WriteFile(dbPath, []byte("main-db"), 0o600); err != nil {
				t.Fatalf("WriteFile main db failed: %v", err)
			}
			blockingDir := dbPath + suffix
			if err := os.Mkdir(blockingDir, 0o700); err != nil {
				t.Fatalf("Mkdir blocking sidecar failed: %v", err)
			}
			// A non-empty directory makes os.Remove fail with ENOTEMPTY on Linux.
			if err := os.WriteFile(filepath.Join(blockingDir, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatalf("WriteFile inside blocking dir failed: %v", err)
			}

			if err := removeDatabaseFiles(dbPath); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("removeDatabaseFiles error = %v, want ErrUnavailable", err)
			}
			if _, err := os.Stat(dbPath); err != nil {
				t.Fatalf("main database missing after sidecar failure: %v", err)
			}
		})
	}
}
