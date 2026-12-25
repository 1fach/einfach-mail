package account_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	persistaccount "einfach-mail/internal/persistence/account"
	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

func newAccountTestFactory(t *testing.T) (*persistaccount.Factory, *store.Manager, *crypto.FakeSecretStore) {
	t.Helper()
	secrets := crypto.NewFakeSecretStore()
	mgr, err := store.NewManager(store.Options{
		DataRoot: t.TempDir(),
		Secrets:  secrets,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	factory, err := persistaccount.NewFactory(mgr)
	if err != nil {
		t.Fatalf("NewFactory failed: %v", err)
	}
	return factory, mgr, secrets
}

func TestAccountCacheFactoryErrorsAndScopeChecks(t *testing.T) {
	t.Parallel()

	if _, err := persistaccount.NewFactory(nil); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("NewFactory(nil) = %v, want ErrCacheUnavailable", err)
	}
	accountID := applicationtest.AccountID("scope")
	if _, err := persistaccount.NewCache(accountID, nil); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("NewCache(nil) = %v, want ErrCacheUnavailable", err)
	}

	factory, mgr, secrets := newAccountTestFactory(t)
	ctx := context.Background()
	otherID := applicationtest.AccountID("other")

	cache, err := factory.OpenCache(ctx, accountID)
	if err != nil {
		t.Fatalf("OpenCache failed: %v", err)
	}
	if err := cache.RemoveAccount(ctx, otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("RemoveAccount(foreign) = %v, want ErrCacheAccountMismatch", err)
	}
	if err := cache.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	paths, err := mgr.PathsForAccount(accountID.Value())
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	if err := secrets.Delete(paths.CredentialKey); err != nil {
		t.Fatalf("secrets.Delete failed: %v", err)
	}
	if _, err := factory.OpenForAccount(ctx, accountID); !errors.Is(err, appshared.ErrCacheMissingEncryptionKey) {
		t.Fatalf("OpenForAccount with missing key = %v, want ErrCacheMissingEncryptionKey", err)
	}
	if _, err := secrets.Get(paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("missing key was unexpectedly recreated: err=%v", err)
	}
}

func TestAccountCacheRemovalContentionPendingMarkersAndADR0029(t *testing.T) {
	t.Parallel()

	factory, mgr, secrets := newAccountTestFactory(t)
	ctx := context.Background()
	accountID := applicationtest.AccountID("removal")
	paths, err := mgr.PathsForAccount(accountID.Value())
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}

	first, err := factory.OpenCache(ctx, accountID)
	if err != nil {
		t.Fatalf("first OpenCache failed: %v", err)
	}
	second, err := factory.OpenCache(ctx, accountID)
	if err != nil {
		t.Fatalf("second OpenCache failed: %v", err)
	}

	if err := first.RemoveAccount(ctx, accountID); !errors.Is(err, appshared.ErrCacheInUse) {
		t.Fatalf("first.RemoveAccount while second open = %v, want ErrCacheInUse", err)
	}
	if err := factory.RemoveForAccount(ctx, accountID); !errors.Is(err, appshared.ErrCacheInUse) {
		t.Fatalf("factory.RemoveForAccount while open = %v, want ErrCacheInUse", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second.Close failed: %v", err)
	}

	recipient, _ := domainmail.ParseRecipient("ada@example.test")
	subject, _ := domainmail.ParseSubject("Synthetic")
	pendingSend := domainmail.NewPendingNewMessage(
		accountID,
		domainmail.SendAttempt{
			OperationID: domainmail.NewSendOperationID(),
			CreatedAt:   time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC),
		},
		recipient,
		subject,
	)
	if err := first.StagePendingSend(ctx, pendingSend); err != nil {
		t.Fatalf("StagePendingSend failed: %v", err)
	}
	if err := first.RemoveAccount(ctx, accountID); !errors.Is(err, appaccount.ErrPendingMailSend) {
		t.Fatalf("RemoveAccount with pending send = %v, want ErrPendingMailSend", err)
	}
	if err := first.ClearPendingSend(ctx, accountID, pendingSend.OperationID()); err != nil {
		t.Fatalf("ClearPendingSend failed: %v", err)
	}

	view := applicationtest.View(accountID)
	creation := applicationtest.Creation(view, "Pending Event")
	if _, err := first.StageEventCreation(ctx, creation); err != nil {
		t.Fatalf("StageEventCreation failed: %v", err)
	}
	if err := first.RemoveAccount(ctx, accountID); !errors.Is(err, appaccount.ErrPendingCalendarEventCreation) {
		t.Fatalf("RemoveAccount with unresolved creation = %v, want ErrPendingCalendarEventCreation", err)
	}
	if err := first.MarkEventCreationRejected(ctx, creation); err != nil {
		t.Fatalf("MarkEventCreationRejected failed: %v", err)
	}

	inbox := applicationtest.FolderRef(accountID, "inbox")
	if err := first.ReplaceFolders(ctx, accountID, []domainmail.Folder{
		applicationtest.Folder(inbox, domainshared.None[domainmail.FolderKind]()),
	}); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}

	rawDB, err := mgr.Open(ctx, accountID.Value())
	if err != nil {
		t.Fatalf("raw mgr.Open failed: %v", err)
	}
	if _, err := rawDB.DB().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatalf("wal_checkpoint failed: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("rawDB.Close failed: %v", err)
	}

	blockingWal := paths.DatabasePath + "-wal"
	_ = os.Remove(blockingWal)
	if err := os.Mkdir(blockingWal, 0o700); err != nil {
		t.Fatalf("Mkdir blocking -wal failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(blockingWal, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile inside blocking -wal failed: %v", err)
	}

	if err := first.RemoveAccount(ctx, accountID); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("RemoveAccount with blocking -wal = %v, want ErrCacheUnavailable", err)
	}
	if _, err := os.Stat(paths.DatabasePath); err != nil {
		t.Fatalf("main DB missing after failed sidecar unlink: %v", err)
	}
	if _, err := secrets.Get(paths.CredentialKey); err != nil {
		t.Fatalf("secret key deleted despite failed sidecar unlink: %v", err)
	}

	if err := os.RemoveAll(blockingWal); err != nil {
		t.Fatalf("RemoveAll blocking -wal failed: %v", err)
	}
	reopened, err := factory.OpenCache(ctx, accountID)
	if err != nil {
		t.Fatalf("reopen after failed unlink failed: %v", err)
	}
	folders, err := reopened.ListFolders(ctx, accountID)
	if err != nil || len(folders) != 1 {
		t.Fatalf("ListFolders after failed unlink = (%d, %v), want 1", len(folders), err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("reopened.Close failed: %v", err)
	}

	if err := factory.RemoveAccountCache(ctx, accountID); err != nil {
		t.Fatalf("RemoveAccountCache failed: %v", err)
	}
	if exists, err := store.EncryptedDataExists(paths.DatabasePath); err != nil || exists {
		t.Fatalf("EncryptedDataExists after removal = (%v, %v), want (false, nil)", exists, err)
	}
	if _, err := secrets.Get(paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("secret key still present after removal: err=%v", err)
	}
}

func TestAccountCacheRefusesNewerSchema(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	factory, manager, secrets := newAccountTestFactory(t)
	accountID := applicationtest.AccountID("synthetic-newer-schema")
	handle, err := manager.Open(ctx, accountID.Value())
	if err != nil {
		t.Fatal(err)
	}
	paths := handle.Paths()
	if _, err := handle.DB().ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", store.LatestSchemaVersion+1)); err != nil {
		_ = handle.Close()
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}

	dbBefore, err := os.ReadFile(paths.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	keyBefore, err := secrets.Get(paths.CredentialKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory.OpenCache(ctx, accountID); !errors.Is(err, appshared.ErrCacheNewerSchema) {
		t.Errorf("OpenCache error = %v, want ErrCacheNewerSchema", err)
	}
	if err := factory.RemoveForAccount(ctx, accountID); !errors.Is(err, appshared.ErrCacheNewerSchema) {
		t.Errorf("RemoveForAccount error = %v, want ErrCacheNewerSchema", err)
	}
	dbAfter, err := os.ReadFile(paths.DatabasePath)
	if err != nil || !bytes.Equal(dbBefore, dbAfter) {
		t.Errorf("database changed after newer-schema refusal: %v", err)
	}
	keyAfter, err := secrets.Get(paths.CredentialKey)
	if err != nil || !bytes.Equal(keyAfter, keyBefore) {
		t.Errorf("key changed after newer-schema refusal: %v", err)
	}
}

func TestAccountCacheRollbackVerificationErrorsKeepNewerSchemaClassification(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"malformed manifest", "unreadable backup"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			factory, manager, _ := newAccountTestFactory(t)
			accountID := applicationtest.AccountID("synthetic-refused-rollback")
			handle, err := manager.Open(t.Context(), accountID.Value())
			if err != nil {
				t.Fatal(err)
			}
			paths := handle.Paths()
			next := store.LatestSchemaVersion + 1
			if _, err := handle.DB().ExecContext(t.Context(), fmt.Sprintf("PRAGMA user_version = %d", next)); err != nil {
				t.Fatal(err)
			}
			if err := handle.Close(); err != nil {
				t.Fatal(err)
			}
			live, err := os.ReadFile(paths.DatabasePath)
			if err != nil {
				t.Fatal(err)
			}
			backup := bytes.Repeat([]byte("synthetic invalid database"), 1000)
			manifest := fmt.Sprintf(`{"version":1,"state":"migrated","from_schema":%d,"to_schema":%d,"backup_sha256":"%x","migrated_sha256":"%x"}`,
				store.LatestSchemaVersion, next, sha256.Sum256(backup), sha256.Sum256(live))
			if err := os.WriteFile(paths.RollbackManifestPath, []byte(manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "malformed manifest":
				if err := os.WriteFile(paths.RollbackManifestPath, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "unreadable backup":
				// The ciphertext hash passes so SQLite supplies the unavailable cause.
				if err := os.WriteFile(paths.PreMigrationBackupPath, backup, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			_, err = factory.OpenCache(t.Context(), accountID)
			if !errors.Is(err, appshared.ErrCacheNewerSchema) ||
				errors.Is(err, appshared.ErrCacheInvalidData) || errors.Is(err, appshared.ErrCacheUnavailable) {
				t.Fatalf("OpenCache error = %v, want only ErrCacheNewerSchema", err)
			}
		})
	}
}
