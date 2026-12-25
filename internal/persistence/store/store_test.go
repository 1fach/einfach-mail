package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

var sqlitePlaintextHeader = []byte("SQLite format 3\x00")

func newTestManager(t *testing.T) (*store.Manager, *crypto.FakeSecretStore) {
	t.Helper()
	secrets := crypto.NewFakeSecretStore()
	mgr, err := store.NewManager(store.Options{
		DataRoot: t.TempDir(),
		Secrets:  secrets,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	return mgr, secrets
}

func insertSyntheticMessage(
	t *testing.T,
	ctx context.Context,
	accountDB *store.AccountDB,
	folderID string,
	messageID string,
	subject string,
	body string,
) {
	t.Helper()
	db := accountDB.DB()
	if _, err := db.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO mail_folders (account_id, folder_id, display_name)
		 VALUES (?1, ?2, 'Synthetic Inbox')`,
		accountDB.AccountID(),
		folderID,
	); err != nil {
		t.Fatalf("insert folder failed: %v", err)
	}
	if _, err := db.ExecContext(
		ctx,
		`INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject,
			from_display_name, from_address,
			received_seconds, received_nanoseconds, is_read, body_type, body_content, recipients_json
		) VALUES (?1, ?2, ?3, ?4, 'Ada Lovelace', 'ada@example.test', 1800000000, 0, 0, 'text', ?5,
			'{"to":[],"cc":[],"bcc":[],"unlisted":0}')`,
		accountDB.AccountID(),
		folderID,
		messageID,
		subject,
		body,
	); err != nil {
		t.Fatalf("insert message failed: %v", err)
	}
}

func TestStore_EncryptionAtRestMainDBAndWALAndPermissions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, _ := newTestManager(t)
	accountID := "synthetic-encrypted-account"

	handle, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	paths := handle.Paths()

	for _, dir := range []string{filepath.Dir(paths.AccountDir), paths.AccountDir} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat(%q) failed: %v", dir, err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Fatalf("dir %q perm = %04o, want 0700", dir, perm)
		}
	}
	dbInfo, err := os.Stat(paths.DatabasePath)
	if err != nil {
		t.Fatalf("Stat(%q) failed: %v", paths.DatabasePath, err)
	}
	if perm := dbInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("db perm = %04o, want 0600", perm)
	}

	var journalMode string
	if err := handle.DB().QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil || journalMode != "wal" {
		t.Fatalf("PRAGMA journal_mode = (%q, %v), want (wal, nil)", journalMode, err)
	}
	var fk int
	if err := handle.DB().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("PRAGMA foreign_keys = (%d, %v), want (1, nil)", fk, err)
	}
	var busyTimeout int
	if err := handle.DB().QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil || busyTimeout != 5000 {
		t.Fatalf("PRAGMA busy_timeout = (%d, %v), want (5000, nil)", busyTimeout, err)
	}
	version, err := store.SchemaVersion(ctx, handle.DB())
	if err != nil || version != store.LatestSchemaVersion {
		t.Fatalf("SchemaVersion = (%d, %v), want (%d, nil)", version, err, store.LatestSchemaVersion)
	}

	// A read transaction on a second handle keeps frames in -wal, so it can be
	// inspected.
	readerHandle, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	readTx, err := readerHandle.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("BeginTx reader failed: %v", err)
	}
	var count int
	if err := readTx.QueryRowContext(ctx, "SELECT count(*) FROM mail_folders").Scan(&count); err != nil {
		t.Fatalf("reader query failed: %v", err)
	}

	secretSubject := "SYNTHETIC_CONFIDENTIAL_SUBJECT_99112233"
	secretBody := "SYNTHETIC_SECRET_BODY_PAYLOAD_AABBCCDD_44556677"
	insertSyntheticMessage(t, ctx, handle, "inbox", "msg-1", secretSubject, secretBody)

	walBytes, err := os.ReadFile(paths.DatabasePath + "-wal")
	if err != nil {
		t.Fatalf("ReadFile(-wal) failed: %v", err)
	}
	if len(walBytes) == 0 {
		t.Fatal("expected non-empty -wal file while read transaction pins checkpoint")
	}
	mainBytes, err := os.ReadFile(paths.DatabasePath)
	if err != nil {
		t.Fatalf("ReadFile(main db) failed: %v", err)
	}

	if bytes.HasPrefix(mainBytes, sqlitePlaintextHeader) {
		t.Fatal("main database starts with plaintext SQLite header")
	}
	for _, needle := range [][]byte{[]byte(secretSubject), []byte(secretBody), []byte("ada@example.test")} {
		if bytes.Contains(mainBytes, needle) {
			t.Fatalf("main database file leaked plaintext %q", string(needle))
		}
		if bytes.Contains(walBytes, needle) {
			t.Fatalf("WAL sidecar file leaked plaintext %q", string(needle))
		}
	}

	if err := readTx.Rollback(); err != nil {
		t.Fatalf("reader Rollback failed: %v", err)
	}
	if err := readerHandle.Close(); err != nil {
		t.Fatalf("readerHandle.Close failed: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("handle.Close failed: %v", err)
	}

	// Close checkpoints the WAL into the main database, which must stay encrypted.
	checkpointedBytes, err := os.ReadFile(paths.DatabasePath)
	if err != nil {
		t.Fatalf("ReadFile after close failed: %v", err)
	}
	if bytes.HasPrefix(checkpointedBytes, sqlitePlaintextHeader) {
		t.Fatal("checkpointed database starts with plaintext SQLite header")
	}
	for _, needle := range [][]byte{[]byte(secretSubject), []byte(secretBody), []byte("ada@example.test")} {
		if bytes.Contains(checkpointedBytes, needle) {
			t.Fatalf("checkpointed main database leaked plaintext %q", string(needle))
		}
	}

	reopened, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	var gotSubject, gotBody string
	err = reopened.DB().QueryRowContext(
		ctx,
		`SELECT subject, body_content FROM mail_messages WHERE message_id = 'msg-1'`,
	).Scan(&gotSubject, &gotBody)
	if err != nil {
		t.Fatalf("query reopened message failed: %v", err)
	}
	if gotSubject != secretSubject || gotBody != secretBody {
		t.Fatalf("reopened message = (%q, %q), want (%q, %q)", gotSubject, gotBody, secretSubject, secretBody)
	}
}

func TestStore_KeyFailureModes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, secrets := newTestManager(t)
	accountID := "synthetic-key-modes"

	handle, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("initial Open failed: %v", err)
	}
	paths := handle.Paths()
	insertSyntheticMessage(t, ctx, handle, "inbox", "msg-1", "Original Subject", "Original Body")
	if err := handle.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	originalKey, err := secrets.Get(paths.CredentialKey)
	if err != nil {
		t.Fatalf("saved key missing: %v", err)
	}
	dbBytesBefore, err := os.ReadFile(paths.DatabasePath)
	if err != nil {
		t.Fatalf("ReadFile before key tests failed: %v", err)
	}

	wrongKey := make([]byte, len(originalKey))
	for i, b := range originalKey {
		wrongKey[i] = ^b
	}
	if err := secrets.Set(paths.CredentialKey, wrongKey); err != nil {
		t.Fatalf("Set wrong key failed: %v", err)
	}
	if _, err := mgr.Open(ctx, accountID); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("Open with wrong key error = %v, want ErrUnavailable", err)
	}
	dbBytesAfterWrong, err := os.ReadFile(paths.DatabasePath)
	if err != nil || !bytes.Equal(dbBytesAfterWrong, dbBytesBefore) {
		t.Fatalf("wrong-key open altered database bytes (err=%v)", err)
	}

	malformed := bytes.Repeat([]byte{0x31}, crypto.KeyBytes-1)
	if err := secrets.Set(paths.CredentialKey, malformed); err != nil {
		t.Fatalf("Set malformed key failed: %v", err)
	}
	if _, err := mgr.Open(ctx, accountID); !errors.Is(err, store.ErrMissingEncryptionKey) || !errors.Is(err, crypto.ErrMissingKey) {
		t.Fatalf("Open with malformed key error = %v, want ErrMissingEncryptionKey", err)
	}
	storedMalformed, err := secrets.Get(paths.CredentialKey)
	if err != nil || !bytes.Equal(storedMalformed, malformed) {
		t.Fatalf("malformed key was modified: %v, err=%v", storedMalformed, err)
	}

	if err := secrets.Delete(paths.CredentialKey); err != nil {
		t.Fatalf("Delete key failed: %v", err)
	}
	if _, err := mgr.Open(ctx, accountID); !errors.Is(err, store.ErrMissingEncryptionKey) {
		t.Fatalf("Open with missing key error = %v, want ErrMissingEncryptionKey", err)
	}
	if _, err := secrets.Get(paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("missing key was unexpectedly recreated: err=%v", err)
	}
	dbBytesAfterMissing, err := os.ReadFile(paths.DatabasePath)
	if err != nil || !bytes.Equal(dbBytesAfterMissing, dbBytesBefore) {
		t.Fatalf("missing-key open altered database bytes (err=%v)", err)
	}

	secrets.SetGetError(errors.New("synthetic locked keyring"))
	if _, err := mgr.Open(ctx, accountID); !errors.Is(err, store.ErrUnavailable) || errors.Is(err, store.ErrMissingEncryptionKey) {
		t.Fatalf("Open with locked keyring error = %v, want ErrUnavailable only", err)
	}
	newPaths, err := mgr.PathsForAccount("synthetic-unopened-account")
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	if _, err := mgr.Open(ctx, "synthetic-unopened-account"); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("Open new account with locked keyring error = %v, want ErrUnavailable", err)
	}
	if _, err := os.Stat(newPaths.DatabasePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("locked keyring unexpectedly created new DB file: err=%v", err)
	}
	secrets.SetGetError(nil)

	if err := secrets.Set(paths.CredentialKey, originalKey); err != nil {
		t.Fatalf("restore original key failed: %v", err)
	}
	reopened, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("reopen after restoring original key failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	var subject string
	if err := reopened.DB().QueryRowContext(ctx, `SELECT subject FROM mail_messages WHERE message_id = 'msg-1'`).Scan(&subject); err != nil || subject != "Original Subject" {
		t.Fatalf("reopened subject = (%q, %v), want (Original Subject, nil)", subject, err)
	}
}

func TestStore_ConcurrentReadersAndWriters(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, _ := newTestManager(t)
	accountID := "synthetic-concurrent"

	first, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	defer func() { _ = first.Close() }()

	second, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("second Open failed: %v", err)
	}
	defer func() { _ = second.Close() }()

	if _, err := first.DB().ExecContext(
		ctx,
		`INSERT INTO mail_folders (account_id, folder_id, display_name) VALUES (?1, 'inbox', 'Inbox')`,
		accountID,
	); err != nil {
		t.Fatalf("seed folder failed: %v", err)
	}

	const writers = 8
	const readers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, writers+readers)

	for i := range writers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			target := first
			if id%2 == 1 {
				target = second
			}
			_, err := target.DB().ExecContext(
				ctx,
				`INSERT INTO mail_messages (
					account_id, folder_id, message_id, subject,
					received_seconds, received_nanoseconds, is_read
				) VALUES (?1, 'inbox', ?2, ?3, ?4, 0, 0)`,
				accountID,
				fmt.Sprintf("msg-%d", id),
				fmt.Sprintf("Synthetic subject %d", id),
				1800000000+id,
			)
			if err != nil {
				errCh <- fmt.Errorf("writer %d: %w", id, err)
			}
		}(i)
	}

	for i := range readers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			target := first
			if id%2 == 1 {
				target = second
			}
			for range 5 {
				var count int
				if err := target.DB().QueryRowContext(ctx, `SELECT count(*) FROM mail_messages`).Scan(&count); err != nil {
					errCh <- fmt.Errorf("reader %d: %w", id, err)
					return
				}
			}
		}(i)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent operation error: %v", err)
	}

	var total int
	if err := first.DB().QueryRowContext(ctx, `SELECT count(*) FROM mail_messages`).Scan(&total); err != nil {
		t.Fatalf("count messages failed: %v", err)
	}
	if total != writers {
		t.Fatalf("total messages = %d, want %d", total, writers)
	}
}

func TestStore_RemovalContentionPendingMarkersAndADR0029Retry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, secrets := newTestManager(t)
	accountID := "synthetic-removal"

	first, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	paths := first.Paths()
	if err := first.CheckAccountScope(accountID); err != nil {
		t.Fatalf("CheckAccountScope own account failed: %v", err)
	}
	if err := first.CheckAccountScope("other-account"); !errors.Is(err, store.ErrAccountMismatch) {
		t.Fatalf("CheckAccountScope foreign account error = %v, want ErrAccountMismatch", err)
	}

	second, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("second Open failed: %v", err)
	}

	if err := first.Remove(ctx); !errors.Is(err, store.ErrInUse) {
		t.Fatalf("first.Remove while second open error = %v, want ErrInUse", err)
	}
	if err := mgr.Remove(ctx, accountID); !errors.Is(err, store.ErrInUse) {
		t.Fatalf("mgr.Remove while handles open error = %v, want ErrInUse", err)
	}
	if _, err := secrets.Get(paths.CredentialKey); err != nil {
		t.Fatalf("secret key unexpectedly deleted during ErrInUse: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second.Close failed: %v", err)
	}

	if _, err := first.DB().ExecContext(
		ctx,
		`INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, subject,
			phase, created_seconds, created_nanoseconds
		) VALUES (?1, 'op-1', 'new_message', 'ada@example.test', 'Subj',
		          'single_request_may_have_dispatched', 1800000000, 0)`,
		accountID,
	); err != nil {
		t.Fatalf("insert pending send failed: %v", err)
	}
	if err := first.Remove(ctx); !errors.Is(err, store.ErrPendingMailSend) {
		t.Fatalf("Remove with pending send error = %v, want ErrPendingMailSend", err)
	}
	if _, err := first.DB().ExecContext(ctx, `DELETE FROM mail_pending_send WHERE account_id = ?1`, accountID); err != nil {
		t.Fatalf("clear pending send failed: %v", err)
	}

	if _, err := first.DB().ExecContext(
		ctx,
		`INSERT INTO calendar_view_sync_state (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day
		) VALUES (?1, 100, 0, 200, 0, 2462500, 2462507)`,
		accountID,
	); err != nil {
		t.Fatalf("insert calendar view failed: %v", err)
	}
	if _, err := first.DB().ExecContext(
		ctx,
		`INSERT INTO calendar_pending_event_creation (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day,
			creation_id, subject, local_start_seconds, local_start_nanoseconds,
			local_end_seconds, local_end_nanoseconds, time_zone,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution
		) VALUES (
			?1, 100, 0, 200, 0, 2462500, 2462507,
			'cal-op-1', 'Event', 110, 0, 120, 0, 'Etc/UTC', 110, 0, 120, 0, 'unresolved'
		)`,
		accountID,
	); err != nil {
		t.Fatalf("insert pending calendar creation failed: %v", err)
	}
	if err := first.Remove(ctx); !errors.Is(err, store.ErrPendingCalendarEventCreation) {
		t.Fatalf("Remove with unresolved calendar creation error = %v, want ErrPendingCalendarEventCreation", err)
	}
	if _, err := first.DB().ExecContext(
		ctx,
		`UPDATE calendar_pending_event_creation SET resolution = 'rejected' WHERE account_id = ?1`,
		accountID,
	); err != nil {
		t.Fatalf("mark calendar creation rejected failed: %v", err)
	}

	insertSyntheticMessage(t, ctx, first, "inbox", "retry-msg", "Retry Subject", "Retry Body")
	if err := first.Close(); err != nil {
		t.Fatalf("first.Close failed: %v", err)
	}

	for _, suffix := range []string{"-wal", "-shm"} {
		blockingSidecar := paths.DatabasePath + suffix
		if err := os.Mkdir(blockingSidecar, 0o700); err != nil {
			t.Fatalf("Mkdir blocking %s failed: %v", suffix, err)
		}
		if err := os.WriteFile(filepath.Join(blockingSidecar, "keep"), []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile inside blocking %s failed: %v", suffix, err)
		}

		handleForRetry, err := mgr.Open(ctx, accountID)
		if err != nil {
			// SQLite may fail to open at all when a sidecar path is a directory.
			if !errors.Is(err, store.ErrUnavailable) {
				t.Fatalf("Open with blocking %s unexpected error: %v", suffix, err)
			}
		} else {
			if err := handleForRetry.Remove(ctx); !errors.Is(err, store.ErrUnavailable) {
				t.Fatalf("Remove with blocking %s error = %v, want ErrUnavailable", suffix, err)
			}
		}

		if _, err := os.Stat(paths.DatabasePath); err != nil {
			t.Fatalf("main DB missing after blocking %s removal failure: %v", suffix, err)
		}
		if _, err := secrets.Get(paths.CredentialKey); err != nil {
			t.Fatalf("secret key was deleted despite blocking %s failure: %v", suffix, err)
		}

		if err := os.RemoveAll(blockingSidecar); err != nil {
			t.Fatalf("RemoveAll blocking %s failed: %v", suffix, err)
		}
		reopened, err := mgr.Open(ctx, accountID)
		if err != nil {
			t.Fatalf("reopen after clearing blocking %s failed: %v", suffix, err)
		}
		var subj string
		if err := reopened.DB().QueryRowContext(ctx, `SELECT subject FROM mail_messages WHERE message_id = 'retry-msg'`).Scan(&subj); err != nil || subj != "Retry Subject" {
			t.Fatalf("reopened subject after %s retry = (%q, %v), want (Retry Subject, nil)", suffix, subj, err)
		}
		if err := reopened.Close(); err != nil {
			t.Fatalf("reopened.Close failed: %v", err)
		}
	}

	if err := mgr.Remove(ctx, accountID); err != nil {
		t.Fatalf("final mgr.Remove failed: %v", err)
	}
	exists, err := store.EncryptedDataExists(paths.DatabasePath)
	if err != nil || exists {
		t.Fatalf("EncryptedDataExists after final removal = (%v, %v), want (false, nil)", exists, err)
	}
	if _, err := secrets.Get(paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("secret key still present after final removal: err=%v", err)
	}
	if err := mgr.Remove(ctx, accountID); err != nil {
		t.Fatalf("idempotent mgr.Remove failed: %v", err)
	}
}

func TestStore_OpenHandleRemovalKeepsKeyWhenSidecarUnlinkFails(t *testing.T) {
	t.Parallel()

	for _, suffix := range []string{"-wal", "-shm"} {
		t.Run("sidecar "+suffix, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			mgr, secrets := newTestManager(t)
			accountID := "synthetic-open-handle-unlink-failure-" + suffix

			handle, err := mgr.Open(ctx, accountID)
			if err != nil {
				t.Fatalf("Open failed: %v", err)
			}
			paths := handle.Paths()
			insertSyntheticMessage(t, ctx, handle, "inbox", "msg-1", "Keep Me", "Body")
			if _, err := handle.DB().ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Fatalf("wal_checkpoint failed: %v", err)
			}

			// Block the sidecar while the handle is open, so SQLite closes cleanly and only
			// the unlink fails.
			blockingSidecar := paths.DatabasePath + suffix
			_ = os.Remove(blockingSidecar)
			if err := os.Mkdir(blockingSidecar, 0o700); err != nil {
				t.Fatalf("Mkdir blocking %s failed: %v", suffix, err)
			}
			if err := os.WriteFile(filepath.Join(blockingSidecar, "keep"), []byte("x"), 0o600); err != nil {
				t.Fatalf("WriteFile inside blocking %s failed: %v", suffix, err)
			}

			if err := handle.Remove(ctx); !errors.Is(err, store.ErrUnavailable) {
				t.Fatalf("Remove with blocking %s error = %v, want ErrUnavailable", suffix, err)
			}
			if _, err := os.Stat(paths.DatabasePath); err != nil {
				t.Fatalf("main DB missing after %s unlink failure: %v", suffix, err)
			}
			if _, err := secrets.Get(paths.CredentialKey); err != nil {
				t.Fatalf("secret key was deleted after %s unlink failure: %v", suffix, err)
			}

			if err := os.RemoveAll(blockingSidecar); err != nil {
				t.Fatalf("RemoveAll blocking %s failed: %v", suffix, err)
			}
			reopened, err := mgr.Open(ctx, accountID)
			if err != nil {
				t.Fatalf("reopen after clearing blocking %s failed: %v", suffix, err)
			}
			var subject string
			if err := reopened.DB().QueryRowContext(
				ctx,
				`SELECT subject FROM mail_messages WHERE message_id = 'msg-1'`,
			).Scan(&subject); err != nil || subject != "Keep Me" {
				t.Fatalf("reopened subject = (%q, %v), want (Keep Me, nil)", subject, err)
			}
			if err := reopened.Remove(ctx); err != nil {
				t.Fatalf("retry Remove failed: %v", err)
			}
			if _, err := secrets.Get(paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
				t.Fatalf("secret key still present after retry Remove: err=%v", err)
			}
		})
	}
}

func TestStore_RemovalRefusesReplacedDatabaseIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgr, secrets := newTestManager(t)
	accountID := "synthetic-identity-check"

	handle, err := mgr.Open(ctx, accountID)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = handle.Close() }()
	paths := handle.Paths()

	replacement := filepath.Join(paths.AccountDir, "external.db")
	if err := os.WriteFile(replacement, []byte("external-file"), 0o600); err != nil {
		t.Fatalf("WriteFile replacement failed: %v", err)
	}
	if err := os.Rename(replacement, paths.DatabasePath); err != nil {
		t.Fatalf("Rename replacement failed: %v", err)
	}

	if err := handle.Remove(ctx); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("Remove after external replacement error = %v, want ErrUnavailable", err)
	}
	if _, err := os.Stat(paths.DatabasePath); err != nil {
		t.Fatalf("external replacement file was unexpectedly unlinked: %v", err)
	}
	if _, err := secrets.Get(paths.CredentialKey); err != nil {
		t.Fatalf("secret key was unexpectedly deleted: %v", err)
	}
}

// newClosedCache opens and closes one account so that its migrated cache can
// be copied. A first Open runs every migration, which takes over a second under
// -race, and a repeated race test cannot afford that for each iteration.
func newClosedCache(t *testing.T, dataRoot string, secrets crypto.SecretStore) store.AccountPaths {
	t.Helper()
	mgr, err := store.NewManager(store.Options{DataRoot: dataRoot, Secrets: secrets})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	handle, err := mgr.Open(context.Background(), "synthetic-template")
	if err != nil {
		t.Fatalf("Open template failed: %v", err)
	}
	paths := handle.Paths()
	if err := handle.Close(); err != nil {
		t.Fatalf("Close template failed: %v", err)
	}
	return paths
}

// copyClosedCache gives accountID its own copy of the template cache and key,
// so that Open finds existing data and skips the migrations.
func copyClosedCache(t *testing.T, template store.AccountPaths, dataRoot, accountID string, secrets crypto.SecretStore) store.AccountPaths {
	t.Helper()
	paths, err := store.PathsForAccount(dataRoot, accountID)
	if err != nil {
		t.Fatalf("PathsForAccount(%q) failed: %v", accountID, err)
	}
	data, err := os.ReadFile(template.DatabasePath)
	if err != nil {
		t.Fatalf("read template cache: %v", err)
	}
	if err := os.MkdirAll(paths.AccountDir, 0o700); err != nil {
		t.Fatalf("create account dir: %v", err)
	}
	if err := os.WriteFile(paths.DatabasePath, data, 0o600); err != nil {
		t.Fatalf("copy template cache: %v", err)
	}
	key, err := secrets.Get(template.CredentialKey)
	if err != nil {
		t.Fatalf("read template key: %v", err)
	}
	if err := secrets.Set(paths.CredentialKey, key); err != nil {
		t.Fatalf("copy template key: %v", err)
	}
	return paths
}

func TestStore_ConcurrentCloseDuringRemoveDoesNotSeal(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataRoot := t.TempDir()
	secrets := crypto.NewFakeSecretStore()
	template := newClosedCache(t, dataRoot, secrets)

	for i := 0; i < 200; i++ {
		mgr, err := store.NewManager(store.Options{
			DataRoot: dataRoot,
			Secrets:  secrets,
		})
		if err != nil {
			t.Fatalf("NewManager(%d) failed: %v", i, err)
		}
		accountID := fmt.Sprintf("synthetic-close-remove-%d", i)
		paths := copyClosedCache(t, template, dataRoot, accountID, secrets)
		handle, err := mgr.Open(ctx, accountID)
		if err != nil {
			t.Fatalf("Open(%d) failed: %v", i, err)
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		var remErr error
		go func() {
			defer wg.Done()
			<-start
			remErr = handle.Remove(ctx)
		}()
		go func() {
			defer wg.Done()
			<-start
			switch i % 3 {
			case 1:
				time.Sleep(50 * time.Microsecond)
			case 2:
				time.Sleep(150 * time.Microsecond)
			}
			if err := handle.Close(); err != nil {
				t.Errorf("Close(%d) unexpected error: %v", i, err)
			}
		}()
		close(start)
		wg.Wait()

		if mgr.Registry().IsSealed(paths.AccountDir) {
			t.Fatalf("iteration %d: account was unexpectedly sealed (remErr=%v)", i, remErr)
		}
		if remErr != nil && !errors.Is(remErr, store.ErrClosed) {
			t.Fatalf("iteration %d: unexpected Remove error %v (want nil or ErrClosed)", i, remErr)
		}
		// IsSealed above is the direct check. A reopen creates the cache from
		// scratch and runs every migration, so it runs for every 50th iteration.
		if i%50 != 0 {
			continue
		}
		reopened, openErr := mgr.Open(ctx, accountID)
		if openErr != nil {
			t.Fatalf("iteration %d: subsequent Open failed: %v", i, openErr)
		}
		if err := reopened.Close(); err != nil {
			t.Fatalf("iteration %d: reopened.Close failed: %v", i, err)
		}
	}
}
