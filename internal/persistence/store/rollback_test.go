package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"einfach-mail/internal/persistence/crypto"
	"einfach-mail/internal/persistence/store"
)

const (
	rollbackSubject = "Synthetic rollback subject"
	rollbackBody    = "Synthetic rollback body text"
	rollbackAddress = "rollback-sender@example.test"
)

// cacheTemplate is a closed, seeded cache at one schema version. Each clone
// gives a test its own account without repeating the migrations.
type cacheTemplate struct {
	dataRoot string
	secrets  *crypto.FakeSecretStore
	paths    store.AccountPaths
}

type rollbackAccount struct {
	t         *testing.T
	dataRoot  string
	secrets   *crypto.FakeSecretStore
	accountID string
	paths     store.AccountPaths
}

func newManagerAt(t *testing.T, dataRoot string, secrets crypto.SecretStore, schema int) *store.Manager {
	t.Helper()
	opts := store.Options{DataRoot: dataRoot, Secrets: secrets}
	var (
		mgr *store.Manager
		err error
	)
	if schema == 0 {
		mgr, err = store.NewManager(opts)
	} else {
		mgr, err = store.NewManagerAtSchema(opts, schema)
	}
	if err != nil {
		t.Fatalf("NewManager at schema %d failed: %v", schema, err)
	}
	return mgr
}

// newCacheTemplate creates a cache at schema through the real migrations and
// seeds a message with a body, a pending send and an unresolved event creation.
func newCacheTemplate(t *testing.T, schema int) *cacheTemplate {
	t.Helper()
	ctx := context.Background()
	dataRoot := t.TempDir()
	secrets := crypto.NewFakeSecretStore()
	handle, err := newManagerAt(t, dataRoot, secrets, schema).Open(ctx, "synthetic-template")
	if err != nil {
		t.Fatalf("Open template at schema %d failed: %v", schema, err)
	}
	db := handle.DB()
	for _, stmt := range []string{
		`INSERT INTO mail_folders (account_id, folder_id, display_name)
		 VALUES ('ACCT', 'inbox', 'Synthetic Inbox')`,
		`INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject, from_display_name, from_address,
			received_seconds, received_nanoseconds, is_read, body_type, body_content
		) VALUES ('ACCT', 'inbox', 'msg-1', '` + rollbackSubject + `', 'Ada Lovelace', '` + rollbackAddress + `',
			1800000000, 0, 0, 'text', '` + rollbackBody + `')`,
		`INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, subject,
			phase, created_seconds, created_nanoseconds
		) VALUES ('ACCT', 'op-1', 'new_message', 'ada@example.test', 'Subj',
		          'single_request_may_have_dispatched', 1800000000, 0)`,
		`INSERT INTO calendar_view_sync_state (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day
		) VALUES ('ACCT', 100, 0, 200, 0, 2462500, 2462507)`,
		`INSERT INTO calendar_pending_event_creation (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day,
			creation_id, subject, local_start_seconds, local_start_nanoseconds,
			local_end_seconds, local_end_nanoseconds, time_zone,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution
		) VALUES (
			'ACCT', 100, 0, 200, 0, 2462500, 2462507,
			'cal-op-1', 'Event', 110, 0, 120, 0, 'Etc/UTC', 110, 0, 120, 0, 'unresolved'
		)`,
	} {
		if _, err := db.ExecContext(ctx, strings.ReplaceAll(stmt, "ACCT", handle.AccountID())); err != nil {
			t.Fatalf("seed schema %d: %v", schema, err)
		}
	}
	paths := handle.Paths()
	if err := handle.Close(); err != nil {
		t.Fatalf("Close template failed: %v", err)
	}
	return &cacheTemplate{dataRoot: dataRoot, secrets: secrets, paths: paths}
}

// clone copies the template cache and its key to a new account. Messages keep
// the template account id in their rows, which these tests never read through
// an account scope.
func (c *cacheTemplate) clone(t *testing.T, accountID string) *rollbackAccount {
	t.Helper()
	paths, err := store.PathsForAccount(c.dataRoot, accountID)
	if err != nil {
		t.Fatalf("PathsForAccount failed: %v", err)
	}
	data, err := os.ReadFile(c.paths.DatabasePath)
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	if err := os.MkdirAll(paths.AccountDir, 0o700); err != nil {
		t.Fatalf("create account dir: %v", err)
	}
	if err := os.WriteFile(paths.DatabasePath, data, 0o600); err != nil {
		t.Fatalf("copy template: %v", err)
	}
	key, err := c.secrets.Get(c.paths.CredentialKey)
	if err != nil {
		t.Fatalf("read template key: %v", err)
	}
	if err := c.secrets.Set(paths.CredentialKey, key); err != nil {
		t.Fatalf("copy template key: %v", err)
	}
	return &rollbackAccount{t: t, dataRoot: c.dataRoot, secrets: c.secrets, accountID: accountID, paths: paths}
}

func (a *rollbackAccount) open(schema int) (*store.AccountDB, error) {
	return newManagerAt(a.t, a.dataRoot, a.secrets, schema).Open(context.Background(), a.accountID)
}

func (a *rollbackAccount) mustOpen(schema int) *store.AccountDB {
	a.t.Helper()
	handle, err := a.open(schema)
	if err != nil {
		a.t.Fatalf("Open at schema %d failed: %v", schema, err)
	}
	return handle
}

func (a *rollbackAccount) openAndClose(schema int) {
	a.t.Helper()
	if err := a.mustOpen(schema).Close(); err != nil {
		a.t.Fatalf("Close failed: %v", err)
	}
}

type cacheState struct {
	schema          int
	subject         string
	body            string
	pendingSend     int
	pendingCreation int
}

func readCacheState(t *testing.T, handle *store.AccountDB) cacheState {
	t.Helper()
	ctx := context.Background()
	db := handle.DB()
	var state cacheState
	var err error
	if state.schema, err = store.SchemaVersion(ctx, db); err != nil {
		t.Fatalf("SchemaVersion failed: %v", err)
	}
	var body *string
	if err := db.QueryRowContext(ctx,
		`SELECT subject, body_content FROM mail_messages WHERE message_id = 'msg-1'`,
	).Scan(&state.subject, &body); err != nil {
		t.Fatalf("read message failed: %v", err)
	}
	if body != nil {
		state.body = *body
	}
	for query, dest := range map[string]*int{
		`SELECT COUNT(*) FROM mail_pending_send`:                                               &state.pendingSend,
		`SELECT COUNT(*) FROM calendar_pending_event_creation WHERE resolution = 'unresolved'`: &state.pendingCreation,
	} {
		if err := db.QueryRowContext(ctx, query).Scan(dest); err != nil {
			t.Fatalf("count markers failed: %v", err)
		}
	}
	return state
}

func requireState(t *testing.T, got, want cacheState) {
	t.Helper()
	if got != want {
		t.Fatalf("cache state = %+v, want %+v", got, want)
	}
}

func (a *rollbackAccount) requireState(schema int, want cacheState) {
	a.t.Helper()
	handle := a.mustOpen(schema)
	got := readCacheState(a.t, handle)
	if err := handle.Close(); err != nil {
		a.t.Fatalf("Close failed: %v", err)
	}
	requireState(a.t, got, want)
}

// snapshot reads every cache file and the key so a test can prove that a
// refused open changed none of them.
type fileSnapshot map[string]string

func (a *rollbackAccount) snapshot() fileSnapshot {
	a.t.Helper()
	snap := fileSnapshot{}
	for _, path := range []string{
		a.paths.DatabasePath,
		a.paths.DatabasePath + "-wal",
		a.paths.DatabasePath + "-shm",
		a.paths.PreMigrationBackupPath,
		a.paths.RollbackManifestPath,
		a.paths.PreMigrationBackupPath + ".tmp",
		a.paths.RollbackManifestPath + ".tmp",
	} {
		snap[path] = a.fingerprint(path)
	}
	key, err := a.secrets.Get(a.paths.CredentialKey)
	if err != nil {
		a.t.Fatalf("read key: %v", err)
	}
	sum := sha256.Sum256(key)
	snap["key"] = hex.EncodeToString(sum[:])
	return snap
}

func (a *rollbackAccount) fingerprint(path string) string {
	a.t.Helper()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "<absent>"
	}
	if err != nil {
		a.t.Fatalf("stat %s: %v", filepath.Base(path), err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			a.t.Fatalf("read link %s: %v", filepath.Base(path), err)
		}
		return fmt.Sprintf("%v:%s", info.Mode(), target)
	}
	if info.Mode().IsRegular() {
		return fmt.Sprintf("%v:%d:%s", info.Mode(), info.Size(), sha256File(a.t, path))
	}
	return info.Mode().String()
}

func (a *rollbackAccount) requireUnchanged(before fileSnapshot) {
	a.t.Helper()
	after := a.snapshot()
	for name, want := range before {
		if after[name] != want {
			a.t.Fatalf("%s changed: %s, want %s", filepath.Base(name), after[name], want)
		}
	}
}

func (a *rollbackAccount) requireNoRollbackFiles() {
	a.t.Helper()
	for _, path := range []string{a.paths.PreMigrationBackupPath, a.paths.RollbackManifestPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			a.t.Fatalf("%s still exists: %v", filepath.Base(path), err)
		}
	}
}

func (a *rollbackAccount) requireRollbackFiles() {
	a.t.Helper()
	for _, path := range []string{a.paths.PreMigrationBackupPath, a.paths.RollbackManifestPath} {
		if _, err := os.Lstat(path); err != nil {
			a.t.Fatalf("%s missing: %v", filepath.Base(path), err)
		}
	}
}

func (a *rollbackAccount) manifest() string {
	a.t.Helper()
	data, err := os.ReadFile(a.paths.RollbackManifestPath)
	if err != nil {
		a.t.Fatalf("read manifest: %v", err)
	}
	return string(data)
}

type manifestFields struct {
	State          string `json:"state"`
	FromSchema     int    `json:"from_schema"`
	ToSchema       int    `json:"to_schema"`
	BackupSHA256   string `json:"backup_sha256"`
	MigratedSHA256 string `json:"migrated_sha256"`
	Version        int    `json:"version"`
}

func (a *rollbackAccount) manifestFields() manifestFields {
	a.t.Helper()
	var manifest manifestFields
	if err := json.Unmarshal([]byte(a.manifest()), &manifest); err != nil {
		a.t.Fatalf("decode manifest: %v", err)
	}
	return manifest
}

func (a *rollbackAccount) makeManifestIncomplete() {
	a.t.Helper()
	manifest := a.manifestFields()
	manifest.State = "migrating"
	manifest.MigratedSHA256 = ""
	encoded, err := json.Marshal(manifest)
	if err != nil {
		a.t.Fatal(err)
	}
	a.writeManifest(string(encoded))
}

func (a *rollbackAccount) writeManifest(content string) {
	a.t.Helper()
	if err := os.WriteFile(a.paths.RollbackManifestPath, []byte(content), 0o600); err != nil {
		a.t.Fatalf("write manifest: %v", err)
	}
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(path), err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (a *rollbackAccount) insertPendingSend(handle *store.AccountDB, operationID string) {
	a.t.Helper()
	if _, err := handle.DB().ExecContext(context.Background(),
		`INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, subject,
			phase, created_seconds, created_nanoseconds
		) VALUES (?1, ?2, 'new_message', 'ada@example.test', 'Subj',
		          'single_request_may_have_dispatched', 1800000000, 0)`,
		a.accountID, operationID,
	); err != nil {
		a.t.Fatalf("insert pending send failed: %v", err)
	}
}

func TestMigration_CreatesPrivateEncryptedBackup(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 32).clone(t, "synthetic-backup")
	handle := account.mustOpen(0)
	got := readCacheState(t, handle)
	if err := handle.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Migration 33 clears every cached body once.
	requireState(t, got, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})

	for _, path := range []string{account.paths.PreMigrationBackupPath, account.paths.RollbackManifestPath} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("%s missing: %v", filepath.Base(path), err)
		}
		if info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
			t.Fatalf("%s mode = %v, want regular 0600", filepath.Base(path), info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", filepath.Base(path), err)
		}
		for _, secret := range [][]byte{sqlitePlaintextHeader, []byte(rollbackSubject), []byte(rollbackBody), []byte(rollbackAddress), []byte("ada@example.test")} {
			if bytes.Contains(data, secret) {
				t.Fatalf("%s holds plaintext %q", filepath.Base(path), secret)
			}
		}
	}
	manifest := account.manifestFields()
	if manifest.State != "migrated" || manifest.FromSchema != 32 || manifest.ToSchema != store.LatestSchemaVersion ||
		manifest.BackupSHA256 != sha256File(t, account.paths.PreMigrationBackupPath) ||
		manifest.MigratedSHA256 != sha256File(t, account.paths.DatabasePath) {
		t.Fatal("manifest does not describe the encrypted backup and migrated database")
	}
	for _, leftover := range []string{".tmp"} {
		matches, _ := filepath.Glob(filepath.Join(account.paths.AccountDir, "*"+leftover))
		if len(matches) != 0 {
			t.Fatalf("temporary files left behind: %v", matches)
		}
	}
}

func TestRollback_RestoresExactSchema32State(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	want32 := cacheState{schema: 32, subject: rollbackSubject, body: rollbackBody, pendingSend: 1, pendingCreation: 1}

	for _, tc := range []struct {
		name string
		prep func(t *testing.T, account *rollbackAccount)
	}{
		{name: "after clean close", prep: func(*testing.T, *rollbackAccount) {}},
		{name: "after read-only reopen", prep: func(t *testing.T, account *rollbackAccount) {
			account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
			account.requireRollbackFiles()
		}},
		{name: "after crash leaving shm and empty wal", prep: func(t *testing.T, account *rollbackAccount) {
			if err := os.WriteFile(account.paths.DatabasePath+"-shm", make([]byte, 32768), 0o600); err != nil {
				t.Fatalf("write shm: %v", err)
			}
			if err := os.WriteFile(account.paths.DatabasePath+"-wal", nil, 0o600); err != nil {
				t.Fatalf("write wal: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			account := template.clone(t, "synthetic-rollback-"+strings.ReplaceAll(tc.name, " ", "-"))
			account.openAndClose(0)
			account.requireRollbackFiles()
			tc.prep(t, account)

			account.requireState(32, want32)
			account.requireNoRollbackFiles()
			for _, sidecar := range []string{"-wal", "-shm"} {
				if info, err := os.Stat(account.paths.DatabasePath + sidecar); err == nil && info.Size() != 0 && sidecar == "-wal" {
					t.Fatalf("wal holds %d bytes after the restore was reopened and closed", info.Size())
				}
			}

			// The newer build migrates the restored cache again behind a new backup.
			account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
			account.requireRollbackFiles()
		})
	}
}

func interruptMigration(t *testing.T, account *rollbackAccount, from, stopAfter int) {
	t.Helper()
	mgr, err := store.NewManagerFailingAfter(store.Options{DataRoot: account.dataRoot, Secrets: account.secrets}, store.LatestSchemaVersion, stopAfter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Open(t.Context(), account.accountID); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("interrupted Open error = %v, want ErrUnavailable", err)
	}
	account.requireRollbackFiles()
	manifest := account.manifestFields()
	if manifest.State != "migrating" || manifest.FromSchema != from || manifest.ToSchema != store.LatestSchemaVersion ||
		manifest.MigratedSHA256 != "" {
		t.Fatal("manifest was finalized after an interrupted migration")
	}
	if mgr.Registry().IsSealed(account.paths.AccountDir) {
		t.Fatal("account sealed by a failed migration")
	}
}

func TestRollback_InterruptedMigrationKeepsOriginalSchema(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 31).clone(t, "synthetic-atomic-migration")
	interruptMigration(t, account, 31, 32)
	db, zeroKey, err := store.OpenPreRollbackSQLite(t.Context(), account.paths, account.secrets)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroKey()
	if got, err := store.SchemaVersion(t.Context(), db); err != nil || got != 31 {
		t.Errorf("schema after interruption = (%d, %v), want (31, nil)", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
	if manifest := account.manifestFields(); manifest.State != "migrated" || manifest.FromSchema != 31 {
		t.Fatal("retry did not publish a completed migration from schema 31")
	}
	account.requireState(31, cacheState{schema: 31, subject: rollbackSubject, body: rollbackBody, pendingSend: 1, pendingCreation: 1})
}

func TestRollback_RetrySnapshotsLegacyWrite(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 32).clone(t, "synthetic-legacy-write-after-interrupt")
	interruptMigration(t, account, 32, 33)
	before := account.manifestFields().BackupSHA256
	db, zeroKey, err := store.OpenPreRollbackSQLite(t.Context(), account.paths, account.secrets)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroKey()
	if got, err := store.SchemaVersion(t.Context(), db); err != nil || got != 32 {
		t.Fatalf("legacy open schema = (%d, %v), want (32, nil)", got, err)
	}
	_, err = db.ExecContext(t.Context(), `INSERT INTO mail_pending_send
		(account_id, operation_id, target_kind, recipient, subject, phase, created_seconds, created_nanoseconds)
		VALUES (?1, 'legacy-write', 'new_message', 'synthetic@example.test', 'Synthetic',
			'single_request_may_have_dispatched', 1800000000, 0)`, account.accountID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	account.openAndClose(0)
	if manifest := account.manifestFields(); manifest.State != "migrated" || manifest.BackupSHA256 == before {
		t.Fatal("retry failed to replace the interrupted backup")
	}
	restored := account.mustOpen(32)
	defer restored.Close()
	var found bool
	if err := restored.DB().QueryRowContext(t.Context(), `SELECT EXISTS (
		SELECT 1 FROM mail_pending_send WHERE account_id = ?1 AND operation_id = 'legacy-write'
	)`, account.accountID).Scan(&found); err != nil || !found {
		t.Fatalf("rollback lost the scoped recovery marker: found = %v, err = %v", found, err)
	}
}

func TestRollback_UnpublishedMigrationIsRefused(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 32).clone(t, "synthetic-unpublished-migration")
	account.openAndClose(0)
	account.makeManifestIncomplete()
	before := account.snapshot()
	if _, err := account.open(32); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("older Open error = %v, want ErrNewerSchema", err)
	}
	account.requireUnchanged(before)
}

func TestRollback_PostMigrationWriteBlocksRollback(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	want33 := cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 2, pendingCreation: 1}

	t.Run("checkpointed after close", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-write-checkpointed")
		account.openAndClose(0)
		handle := account.mustOpen(0)
		account.insertPendingSend(handle, "op-2")
		if err := handle.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}

		before := account.snapshot()
		if _, err := account.open(32); !errors.Is(err, store.ErrNewerSchema) {
			t.Fatalf("older Open error = %v, want ErrNewerSchema", err)
		}
		account.requireUnchanged(before)
		account.requireState(0, want33)
	})

	t.Run("uncheckpointed in the WAL", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-write-wal")
		account.openAndClose(0)
		handle := account.mustOpen(0)
		account.insertPendingSend(handle, "op-2")

		// Copy the files of the open handle, as a crash would leave them.
		crashed := template.clone(t, "synthetic-write-wal-crashed")
		for _, name := range []string{"", "-wal", "-shm"} {
			data, err := os.ReadFile(account.paths.DatabasePath + name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if err := os.WriteFile(crashed.paths.DatabasePath+name, data, 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		for _, path := range [][2]string{
			{account.paths.PreMigrationBackupPath, crashed.paths.PreMigrationBackupPath},
			{account.paths.RollbackManifestPath, crashed.paths.RollbackManifestPath},
		} {
			data, err := os.ReadFile(path[0])
			if err != nil {
				t.Fatalf("read %s: %v", filepath.Base(path[0]), err)
			}
			if err := os.WriteFile(path[1], data, 0o600); err != nil {
				t.Fatalf("write %s: %v", filepath.Base(path[1]), err)
			}
		}
		if err := handle.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		if info, err := os.Stat(crashed.paths.DatabasePath + "-wal"); err != nil || info.Size() == 0 {
			t.Fatalf("crashed WAL = (%v, %v), want content", info, err)
		}

		before := crashed.snapshot()
		if _, err := crashed.open(32); !errors.Is(err, store.ErrNewerSchema) {
			t.Fatalf("older Open error = %v, want ErrNewerSchema", err)
		}
		crashed.requireUnchanged(before)
		crashed.requireState(0, want33)
	})
}

func TestOpen_NewerSchemaWithoutBackupIsRefused(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 32).clone(t, "synthetic-newer-no-backup")
	handle := account.mustOpen(0)
	if _, err := handle.DB().ExecContext(context.Background(),
		fmt.Sprintf("PRAGMA user_version = %d", store.LatestSchemaVersion+1)); err != nil {
		t.Fatalf("raise user_version failed: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	before := account.snapshot()
	if _, err := account.open(0); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("Open error = %v, want ErrNewerSchema", err)
	}
	account.requireUnchanged(before)

	mgr := newManagerAt(t, account.dataRoot, account.secrets, 0)
	if err := mgr.Remove(context.Background(), account.accountID); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("Remove error = %v, want ErrNewerSchema", err)
	}
	account.requireUnchanged(before)
	if mgr.Registry().IsSealed(account.paths.AccountDir) {
		t.Fatal("account sealed by a refused open")
	}
}

func TestRollback_InvalidBackupFailsClosed(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	// A migrated cache rolls back to 32 unless one of these breaks the backup.
	for _, tc := range []struct {
		name   string
		tamper func(t *testing.T, account *rollbackAccount)
	}{
		{"backup bytes changed", func(t *testing.T, account *rollbackAccount) {
			data, err := os.ReadFile(account.paths.PreMigrationBackupPath)
			if err != nil {
				t.Fatalf("read backup: %v", err)
			}
			data[len(data)/2] ^= 0xff
			if err := os.WriteFile(account.paths.PreMigrationBackupPath, data, 0o600); err != nil {
				t.Fatalf("write backup: %v", err)
			}
		}},
		{"backup is not a database", func(t *testing.T, account *rollbackAccount) {
			garbage := bytes.Repeat([]byte("synthetic garbage "), 1024)
			if err := os.WriteFile(account.paths.PreMigrationBackupPath, garbage, 0o600); err != nil {
				t.Fatalf("write backup: %v", err)
			}
			sum := sha256.Sum256(garbage)
			manifest := strings.Replace(account.manifest(), backupHashOf(t, account), hex.EncodeToString(sum[:]), 1)
			account.writeManifest(manifest)
		}},
		{"from_schema does not match the backup", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `"from_schema":32`, `"from_schema":31`, 1))
		}},
		{"from_schema is newer than this build", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `"from_schema":32`, `"from_schema":33`, 1))
		}},
		{"from_schema is zero", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `"from_schema":32`, `"from_schema":0`, 1))
		}},
		{"unknown field", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `{`, `{"extra":1,`, 1))
		}},
		{"duplicate key", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `{`, `{"state":"migrated",`, 1))
		}},
		{"wrong case key", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `"state"`, `"State"`, 1))
		}},
		{"to_schema does not match the live database", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), fmt.Sprintf(`"to_schema":%d`, store.LatestSchemaVersion), fmt.Sprintf(`"to_schema":%d`, store.LatestSchemaVersion+1), 1))
		}},
		{"trailing data", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(account.manifest() + "{}")
		}},
		{"unknown state", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `"migrated"`, `"restored"`, 1))
		}},
		{"manifest too large", func(t *testing.T, account *rollbackAccount) {
			account.writeManifest(strings.Replace(account.manifest(), `{`, `{"pad":"`+strings.Repeat("x", 5000)+`",`, 1))
		}},
		{"manifest missing", func(t *testing.T, account *rollbackAccount) {
			if err := os.Remove(account.paths.RollbackManifestPath); err != nil {
				t.Fatalf("remove manifest: %v", err)
			}
		}},
		{"backup missing", func(t *testing.T, account *rollbackAccount) {
			if err := os.Remove(account.paths.PreMigrationBackupPath); err != nil {
				t.Fatalf("remove backup: %v", err)
			}
		}},
		{"backup is a symlink", func(t *testing.T, account *rollbackAccount) {
			target := filepath.Join(account.paths.AccountDir, "backup-target")
			if err := os.Rename(account.paths.PreMigrationBackupPath, target); err != nil {
				t.Fatalf("move backup: %v", err)
			}
			if err := os.Symlink(target, account.paths.PreMigrationBackupPath); err != nil {
				t.Fatalf("symlink backup: %v", err)
			}
		}},
		{"manifest is a symlink", func(t *testing.T, account *rollbackAccount) {
			target := filepath.Join(account.paths.AccountDir, "manifest-target")
			if err := os.Rename(account.paths.RollbackManifestPath, target); err != nil {
				t.Fatalf("move manifest: %v", err)
			}
			if err := os.Symlink(target, account.paths.RollbackManifestPath); err != nil {
				t.Fatalf("symlink manifest: %v", err)
			}
		}},
		{"wal is a symlink", func(t *testing.T, account *rollbackAccount) {
			if err := os.Symlink("elsewhere", account.paths.DatabasePath+"-wal"); err != nil {
				t.Fatalf("symlink wal: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			account := template.clone(t, "synthetic-invalid-"+strings.ReplaceAll(tc.name, " ", "-"))
			account.openAndClose(0)
			tc.tamper(t, account)

			before := account.snapshot()
			mgr := newManagerAt(t, account.dataRoot, account.secrets, 32)
			if _, err := mgr.Open(context.Background(), account.accountID); !errors.Is(err, store.ErrNewerSchema) {
				t.Fatalf("Open error = %v, want ErrNewerSchema", err)
			}
			account.requireUnchanged(before)
			if mgr.Registry().IsSealed(account.paths.AccountDir) {
				t.Fatal("account sealed by a refused rollback")
			}
		})
	}
}

func backupHashOf(t *testing.T, account *rollbackAccount) string {
	t.Helper()
	return sha256File(t, account.paths.PreMigrationBackupPath)
}

func TestOpen_OpenHandleBlocksMigrationAndRollback(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	// A second registry stands for a second process, which only the file locks see.
	for _, sharedRegistry := range []bool{true, false} {
		t.Run(fmt.Sprintf("shared registry %v", sharedRegistry), func(t *testing.T) {
			t.Parallel()
			secondManager := func(account *rollbackAccount, schema int, first *store.Manager) *store.Manager {
				opts := store.Options{DataRoot: account.dataRoot, Secrets: account.secrets}
				if sharedRegistry {
					opts.Registry = first.Registry()
				}
				mgr, err := store.NewManagerAtSchema(opts, schema)
				if err != nil {
					t.Fatalf("NewManagerAtSchema failed: %v", err)
				}
				return mgr
			}

			t.Run("migration", func(t *testing.T) {
				t.Parallel()
				account := template.clone(t, fmt.Sprintf("synthetic-busy-migration-%v", sharedRegistry))
				first := newManagerAt(t, account.dataRoot, account.secrets, 32)
				holder, err := first.Open(context.Background(), account.accountID)
				if err != nil {
					t.Fatalf("Open failed: %v", err)
				}
				second := secondManager(account, store.LatestSchemaVersion, first)
				if _, err := second.Open(context.Background(), account.accountID); !errors.Is(err, store.ErrInUse) {
					t.Fatalf("migrating Open error = %v, want ErrInUse", err)
				}
				for _, registry := range []*store.LifecycleRegistry{first.Registry(), second.Registry()} {
					if registry.IsSealed(account.paths.AccountDir) {
						t.Fatal("account sealed by a blocked migration")
					}
				}
				account.requireNoRollbackFiles()
				requireState(t, readCacheState(t, holder), cacheState{schema: 32, subject: rollbackSubject, body: rollbackBody, pendingSend: 1, pendingCreation: 1})
				if err := holder.Close(); err != nil {
					t.Fatalf("Close failed: %v", err)
				}
				account.requireState(store.LatestSchemaVersion, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
			})

			t.Run("rollback", func(t *testing.T) {
				t.Parallel()
				account := template.clone(t, fmt.Sprintf("synthetic-busy-rollback-%v", sharedRegistry))
				account.openAndClose(0)
				first := newManagerAt(t, account.dataRoot, account.secrets, 0)
				holder, err := first.Open(context.Background(), account.accountID)
				if err != nil {
					t.Fatalf("Open failed: %v", err)
				}
				second := secondManager(account, 32, first)
				if _, err := second.Open(context.Background(), account.accountID); !errors.Is(err, store.ErrInUse) {
					t.Fatalf("rolling back Open error = %v, want ErrInUse", err)
				}
				for _, registry := range []*store.LifecycleRegistry{first.Registry(), second.Registry()} {
					if registry.IsSealed(account.paths.AccountDir) {
						t.Fatal("account sealed by a blocked rollback")
					}
				}
				account.requireRollbackFiles()
				if err := holder.Close(); err != nil {
					t.Fatalf("Close failed: %v", err)
				}
				account.requireState(32, cacheState{schema: 32, subject: rollbackSubject, body: rollbackBody, pendingSend: 1, pendingCreation: 1})
			})
		})
	}
}

func TestOpen_PrunesBackupThatCanNoLongerBeRestored(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)

	t.Run("after a post-migration write", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-prune-write")
		account.openAndClose(0)
		handle := account.mustOpen(0)
		account.requireRollbackFiles()
		account.insertPendingSend(handle, "op-2")
		if err := handle.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		account.requireRollbackFiles()

		account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 2, pendingCreation: 1})
		account.requireNoRollbackFiles()
	})

	t.Run("manifest left after a restore", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-prune-obsolete")
		account.openAndClose(0)
		if err := os.Remove(account.paths.PreMigrationBackupPath); err != nil {
			t.Fatalf("remove backup: %v", err)
		}
		account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
		account.requireNoRollbackFiles()
	})

	t.Run("migrating manifest on a database at the target", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-prune-migrating")
		account.openAndClose(0)
		account.makeManifestIncomplete()
		// Writes may have followed, so the backup is no longer a safe rollback.
		account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
		account.requireNoRollbackFiles()
	})

	t.Run("unreadable manifest is left alone", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-prune-unreadable")
		account.openAndClose(0)
		account.writeManifest("{")
		account.requireState(0, cacheState{schema: store.LatestSchemaVersion, subject: rollbackSubject, pendingSend: 1, pendingCreation: 1})
		account.requireRollbackFiles()
	})
}

func TestOpen_SameSchemaWithLiveWALAndNoTempDirectory(t *testing.T) {
	account := newCacheTemplate(t, 32).clone(t, "synthetic-live-wal-no-temp")
	account.openAndClose(0)
	handle := account.mustOpen(0)
	defer handle.Close()
	account.insertPendingSend(handle, "open-wal")
	requireWALContent(t, account.paths.DatabasePath)

	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	shmPath := account.paths.DatabasePath + "-shm"
	shmBefore, err := os.Stat(shmPath)
	if err != nil {
		t.Fatal(err)
	}
	before := account.snapshot()
	account.openAndClose(0)
	shmAfter, err := os.Stat(shmPath)
	if err != nil || !os.SameFile(shmBefore, shmAfter) {
		t.Fatalf("the live SQLite WAL index was replaced: %v", err)
	}
	// SQLite can update read marks in the existing SHM during a shared read.
	delete(before, shmPath)
	account.requireUnchanged(before)
}

func TestOpen_ConcurrentRolledBackWriteKeepsEligibleBackup(t *testing.T) {
	t.Parallel()

	account := newCacheTemplate(t, 32).clone(t, "synthetic-uncommitted-spill")
	account.openAndClose(0)
	handle := account.mustOpen(0)
	tx, err := handle.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), "PRAGMA cache_size = 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), "UPDATE mail_messages SET subject = hex(zeroblob(524288))"); err != nil {
		t.Fatal(err)
	}
	requireWALContent(t, account.paths.DatabasePath)
	account.openAndClose(0)
	account.requireRollbackFiles()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	account.requireState(32, cacheState{schema: 32, subject: rollbackSubject, body: rollbackBody, pendingSend: 1, pendingCreation: 1})
}

func requireWALContent(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path + "-wal")
	if err != nil || info.Size() == 0 {
		t.Fatalf("WAL = (%v, %v), want content", info, err)
	}
}

func TestManagerRemove_RefusesNewerSchemaWithEligibleBackup(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	for _, marker := range []string{"none", "send", "calendar"} {
		t.Run(marker, func(t *testing.T) {
			t.Parallel()

			account := template.clone(t, "synthetic-newer-remove-"+marker)
			handle := account.mustOpen(32)
			switch marker {
			case "send":
				account.insertPendingSend(handle, "scoped-send")
			case "calendar":
				_, err := handle.DB().ExecContext(t.Context(), `INSERT INTO calendar_view_sync_state (
					account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds,
					range_end_nanoseconds, local_start_julian_day, local_end_julian_day
				) VALUES (?1, 100, 0, 200, 0, 2462500, 2462507)`, account.accountID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := handle.DB().ExecContext(t.Context(), `UPDATE calendar_pending_event_creation SET account_id = ?1`, account.accountID); err != nil {
					t.Fatal(err)
				}
			}
			if err := handle.Close(); err != nil {
				t.Fatal(err)
			}
			account.openAndClose(0)
			account.requireRollbackFiles()
			before := account.snapshot()
			mgr := newManagerAt(t, account.dataRoot, account.secrets, 32)
			if err := mgr.Remove(t.Context(), account.accountID); !errors.Is(err, store.ErrNewerSchema) {
				t.Fatalf("Remove error = %v, want ErrNewerSchema", err)
			}
			account.requireUnchanged(before)

			// A compatible use-open can still roll back, and removal must then
			// honor the marker for this account.
			handle = account.mustOpen(32)
			want := map[string]error{"send": store.ErrPendingMailSend, "calendar": store.ErrPendingCalendarEventCreation}[marker]
			if err := handle.Remove(t.Context()); !errors.Is(err, want) {
				t.Errorf("Remove after rollback = %v, want %v", err, want)
			}
			if err := handle.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRemove_DeletesBackupBeforeDatabaseAndKey(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)

	t.Run("blocked backup keeps database and key", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-remove-blocked")
		account.openAndClose(0)
		handle := account.mustOpen(0)
		ctx := context.Background()
		if err := os.Remove(account.paths.PreMigrationBackupPath); err != nil {
			t.Fatalf("remove backup: %v", err)
		}
		if err := os.Mkdir(account.paths.PreMigrationBackupPath, 0o700); err != nil {
			t.Fatalf("block backup: %v", err)
		}
		if err := os.WriteFile(filepath.Join(account.paths.PreMigrationBackupPath, "keep"), []byte("x"), 0o600); err != nil {
			t.Fatalf("fill blocker: %v", err)
		}

		if err := handle.Remove(ctx); !errors.Is(err, store.ErrUnavailable) {
			t.Fatalf("Remove error = %v, want ErrUnavailable", err)
		}
		if _, err := os.Stat(account.paths.DatabasePath); err != nil {
			t.Fatalf("database removed before the backup: %v", err)
		}
		if _, err := os.Lstat(account.paths.RollbackManifestPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("manifest survived: %v", err)
		}
		if _, err := account.secrets.Get(account.paths.CredentialKey); err != nil {
			t.Fatalf("key deleted while files remain: %v", err)
		}

		if err := os.RemoveAll(account.paths.PreMigrationBackupPath); err != nil {
			t.Fatalf("clear blocker: %v", err)
		}
		retry := account.mustOpen(0)
		if err := retry.Remove(ctx); err != nil {
			t.Fatalf("retry Remove failed: %v", err)
		}
		if _, err := account.secrets.Get(account.paths.CredentialKey); !errors.Is(err, crypto.ErrSecretNotFound) {
			t.Fatalf("key still present after Remove: %v", err)
		}
		if ok, err := store.EncryptedDataExists(account.paths.DatabasePath); err != nil || ok {
			t.Fatalf("EncryptedDataExists after Remove = (%v, %v), want false", ok, err)
		}
	})

	t.Run("successful removal deletes every file", func(t *testing.T) {
		t.Parallel()
		account := template.clone(t, "synthetic-remove-all")
		account.openAndClose(0)
		handle := account.mustOpen(0)
		ctx := context.Background()
		if err := os.WriteFile(account.paths.PreMigrationBackupPath+".tmp", []byte("x"), 0o600); err != nil {
			t.Fatalf("write temporary backup: %v", err)
		}
		if err := handle.Remove(ctx); err != nil {
			t.Fatalf("Remove failed: %v", err)
		}
		entries, err := os.ReadDir(account.paths.AccountDir)
		if err != nil {
			t.Fatalf("read account dir: %v", err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "mail.db") {
				t.Fatalf("%s survived Remove", entry.Name())
			}
		}
	})
}

func TestOpen_OrphanBackupIsNeverReplacedByBlankDatabase(t *testing.T) {
	t.Parallel()

	template := newCacheTemplate(t, 32)
	for _, suffix := range []string{".pre-migration", ".pre-migration.tmp"} {
		t.Run(suffix, func(t *testing.T) {
			t.Parallel()
			account := template.clone(t, "synthetic-orphan"+suffix)
			account.openAndClose(0)
			if suffix != ".pre-migration" {
				if err := os.Rename(account.paths.PreMigrationBackupPath, account.paths.DatabasePath+suffix); err != nil {
					t.Fatalf("move backup: %v", err)
				}
			}
			if err := os.Remove(account.paths.DatabasePath); err != nil {
				t.Fatalf("remove database: %v", err)
			}
			if ok, err := store.EncryptedDataExists(account.paths.DatabasePath); err != nil || !ok {
				t.Fatalf("EncryptedDataExists = (%v, %v), want true", ok, err)
			}

			if _, err := account.open(0); !errors.Is(err, store.ErrUnavailable) {
				t.Fatalf("Open error = %v, want ErrUnavailable", err)
			}
			if _, err := os.Lstat(account.paths.DatabasePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("blank database created next to the backup: %v", err)
			}
			if _, err := account.secrets.Get(account.paths.CredentialKey); err != nil {
				t.Fatalf("key deleted: %v", err)
			}
		})
	}
}

func TestOpen_RefusesNewerSchemaInWAL(t *testing.T) {
	t.Parallel()
	template := newCacheTemplate(t, 32)
	account := template.clone(t, "synthetic-schema-in-wal")
	handle := account.mustOpen(32)
	t.Cleanup(func() { _ = handle.Close() })
	if _, err := handle.DB().Exec("PRAGMA user_version = 33"); err != nil {
		t.Fatal(err)
	}
	crashed := template.clone(t, "synthetic-schema-in-wal-crashed")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		content, err := os.ReadFile(account.paths.DatabasePath + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(crashed.paths.DatabasePath+suffix, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := crashed.snapshot()
	if _, err := crashed.open(32); !errors.Is(err, store.ErrNewerSchema) {
		t.Fatalf("Open error = %v, want ErrNewerSchema", err)
	}
	crashed.requireUnchanged(before)
}
