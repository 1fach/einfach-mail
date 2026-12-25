package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
)

// A forward migration first copies the encrypted database to
// mail.db.pre-migration and records it in mail.db.rollback.json. An older
// build that finds a newer schema restores that copy, but only while nothing
// was written after the migration. The manifest holds no cache content.
const (
	rollbackManifestVersion = 1
	maxRollbackManifestSize = 4 << 10

	rollbackStateMigrating = "migrating"
	rollbackStateMigrated  = "migrated"
)

type rollbackManifest struct {
	Version      int    `json:"version"`
	State        string `json:"state"`
	FromSchema   int    `json:"from_schema"`
	ToSchema     int    `json:"to_schema"`
	BackupSHA256 string `json:"backup_sha256"`
	// MigratedSHA256 is the hash of the migrated database after a clean close,
	// set only in state "migrated".
	MigratedSHA256 string `json:"migrated_sha256,omitempty"`
}

func (m rollbackManifest) validate() error {
	switch {
	case m.Version != rollbackManifestVersion:
		return fmt.Errorf("manifest version %d: %w", m.Version, ErrInvalidData)
	case m.FromSchema <= 0 || m.ToSchema <= m.FromSchema:
		return fmt.Errorf("manifest schema range: %w", ErrInvalidData)
	case !isSHA256Hex(m.BackupSHA256):
		return fmt.Errorf("manifest backup hash: %w", ErrInvalidData)
	case m.State == rollbackStateMigrating && m.MigratedSHA256 == "":
		return nil
	case m.State == rollbackStateMigrated && isSHA256Hex(m.MigratedSHA256):
		return nil
	default:
		return fmt.Errorf("manifest state: %w", ErrInvalidData)
	}
}

func isSHA256Hex(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && value == hex.EncodeToString(decoded)
}

// readRollbackManifest reads the manifest strictly: a regular file of at most
// 4 KiB, one JSON object, no unknown fields and nothing after it.
func readRollbackManifest(path string) (rollbackManifest, error) {
	var manifest rollbackManifest
	file, err := openRegularFile(path)
	if err != nil {
		return manifest, err
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxRollbackManifestSize+1))
	if err != nil {
		return manifest, err
	}
	if len(data) > maxRollbackManifestSize {
		return manifest, fmt.Errorf("manifest too large: %w", ErrInvalidData)
	}
	// The v2 decoder rejects duplicate names and matches field names exactly.
	if err := json.Unmarshal(data, &manifest, json.RejectUnknownMembers(true)); err != nil {
		return rollbackManifest{}, fmt.Errorf("decode manifest: %w", ErrInvalidData)
	}
	if err := manifest.validate(); err != nil {
		return rollbackManifest{}, err
	}
	return manifest, nil
}

func writeRollbackManifest(paths AccountPaths, manifest rollbackManifest) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("encode manifest: %w: %w", ErrUnavailable, err)
	}
	return writeFileAtomically(paths.RollbackManifestPath, paths.rollbackManifestTempPath(), func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// openForUse reconciles this build's schema before opening a writable cache.
func (m *Manager) openForUse(ctx context.Context, paths AccountPaths, holder *keyHolder, lease *SharedLease) (*sql.DB, error) {
	target := m.targetSchema()
	current, err := inspectSchemaVersion(ctx, paths.DatabasePath, holder, target)
	if err != nil {
		return nil, err
	}
	switch {
	case current < 0:
		return nil, fmt.Errorf("unsupported schema version %d: %w", current, ErrUnavailable)
	case current == 0:
		return m.openAndMigrate(ctx, paths.DatabasePath, holder, target)
	case current == target:
		return m.openAtTargetSchema(ctx, paths, holder, lease)
	case current > target:
		// Check provenance before reserving an exclusive gate.
		if _, err := checkRollbackManifest(paths, current, target); err != nil {
			return nil, err
		}
	}
	return m.reconcileExclusively(ctx, paths, holder, lease)
}

func (m *Manager) openAndMigrate(
	ctx context.Context,
	databasePath string,
	holder *keyHolder,
	target int,
) (*sql.DB, error) {
	db, err := openEncryptedSQLite(ctx, databasePath, holder)
	if err != nil {
		return nil, err
	}
	if err := m.applyMigrationsAtomically(ctx, db, target); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// reconcileExclusively restores or migrates while no other handle is open
// anywhere. The caller keeps the shared lease.
func (m *Manager) reconcileExclusively(
	ctx context.Context,
	paths AccountPaths,
	holder *keyHolder,
	lease *SharedLease,
) (*sql.DB, error) {
	gate, err := m.registry.AcquireOpenExclusiveGate(lease)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gate.AbortForOpen() }()

	target := m.targetSchema()
	current, err := inspectSchemaVersion(ctx, paths.DatabasePath, holder, target)
	if err != nil {
		return nil, err
	}
	if current > target {
		if current, err = restorePreMigrationBackup(ctx, paths, holder, schemaRange{current: current, target: target}); err != nil {
			return nil, err
		}
	}
	if current <= 0 {
		return nil, fmt.Errorf("unsupported schema version %d: %w", current, ErrUnavailable)
	}
	if current < target {
		if err := m.migrateBehindBackup(ctx, paths, holder, schemaRange{current: current, target: target}); err != nil {
			return nil, err
		}
	}
	if err := gate.RestoreSharedForOpen(); err != nil {
		return nil, err
	}
	return openEncryptedSQLite(ctx, paths.DatabasePath, holder)
}

// migrateBehindBackup migrates a database that is at current to target. The
// backup captures the committed contents immediately before this attempt.
func (m *Manager) migrateBehindBackup(
	ctx context.Context,
	paths AccountPaths,
	holder *keyHolder,
	schema schemaRange,
) error {
	manifest, err := createPreMigrationBackup(ctx, paths, holder, schema)
	if err != nil {
		return err
	}

	db, err := openEncryptedSQLite(ctx, paths.DatabasePath, holder)
	if err != nil {
		return err
	}
	migrateErr := m.applyMigrationsAtomically(ctx, db, schema.target)
	if migrateErr == nil {
		migrateErr = checkpointTruncate(ctx, db)
	}
	closeErr := db.Close()
	if migrateErr != nil {
		// The incomplete manifest cannot authorize rollback.
		return migrateErr
	}
	if closeErr != nil {
		return fmt.Errorf("close migrated database: %w: %w", ErrUnavailable, closeErr)
	}

	migratedHash, err := hashRegularFile(paths.DatabasePath)
	if err != nil {
		return fmt.Errorf("hash migrated database: %w: %w", ErrUnavailable, err)
	}
	manifest.State = rollbackStateMigrated
	manifest.MigratedSHA256 = migratedHash
	return writeRollbackManifest(paths, manifest)
}

func createPreMigrationBackup(
	ctx context.Context,
	paths AccountPaths,
	holder *keyHolder,
	schema schemaRange,
) (rollbackManifest, error) {
	// Settle a WAL left by a crash into the main file, which the copy holds alone.
	db, err := openEncryptedSQLite(ctx, paths.DatabasePath, holder)
	if err != nil {
		return rollbackManifest{}, err
	}
	checkpointErr := checkpointTruncate(ctx, db)
	closeErr := db.Close()
	if checkpointErr != nil {
		return rollbackManifest{}, checkpointErr
	}
	if closeErr != nil {
		return rollbackManifest{}, fmt.Errorf("close database before backup: %w: %w", ErrUnavailable, closeErr)
	}

	source, err := openRegularFile(paths.DatabasePath)
	if err != nil {
		return rollbackManifest{}, fmt.Errorf("open database for backup: %w: %w", ErrUnavailable, err)
	}
	defer func() { _ = source.Close() }()

	hasher := sha256.New()
	err = writeFileAtomically(paths.PreMigrationBackupPath, paths.preMigrationTempPath(), func(w io.Writer) error {
		_, err := io.Copy(io.MultiWriter(w, hasher), source)
		return err
	})
	if err != nil {
		return rollbackManifest{}, err
	}
	manifest := rollbackManifest{
		Version:      rollbackManifestVersion,
		State:        rollbackStateMigrating,
		FromSchema:   schema.current,
		ToSchema:     schema.target,
		BackupSHA256: hex.EncodeToString(hasher.Sum(nil)),
	}
	if err := writeRollbackManifest(paths, manifest); err != nil {
		return rollbackManifest{}, err
	}
	return manifest, nil
}

func checkpointTruncate(ctx context.Context, db *sql.DB) error {
	var busy, logFrames, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpoint WAL: %w: %w", ErrUnavailable, err)
	}
	if busy != 0 || logFrames != checkpointed {
		return fmt.Errorf("checkpoint WAL incomplete: %w", ErrUnavailable)
	}
	return nil
}

// checkRollbackManifest reports whether the manifest permits a rollback to
// target. A failed verification returns ErrNewerSchema without changing cache data.
func checkRollbackManifest(paths AccountPaths, observedCurrent, target int) (rollbackManifest, error) {
	manifest, err := readRollbackManifest(paths.RollbackManifestPath)
	if err != nil {
		return rollbackManifest{}, refuseRollback("read manifest", err)
	}
	if manifest.FromSchema <= 0 || manifest.FromSchema > target {
		return rollbackManifest{}, refuseRollback("backup schema is newer too", nil)
	}
	if manifest.State != rollbackStateMigrated || manifest.ToSchema != observedCurrent {
		return rollbackManifest{}, refuseRollback("migration provenance is incomplete", nil)
	}
	// A WAL with content or a changed database means a newer build wrote since.
	if err := requireEmptyWAL(paths.DatabasePath + "-wal"); err != nil {
		return rollbackManifest{}, refuseRollback("WAL holds data", err)
	}
	hash, err := hashRegularFile(paths.DatabasePath)
	if err != nil || hash != manifest.MigratedSHA256 {
		return rollbackManifest{}, refuseRollback("database changed after migration", err)
	}
	return manifest, nil
}

func refuseRollback(reason string, cause error) error {
	if cause == nil {
		return fmt.Errorf("%s: %w", reason, ErrNewerSchema)
	}
	return fmt.Errorf("%s: %w: %v", reason, ErrNewerSchema, cause)
}

// requireEmptyWAL accepts an absent WAL or an empty regular file.
func requireEmptyWAL(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return fmt.Errorf("%w: WAL is not empty", ErrInvalidData)
	}
	return nil
}

func verifyBackupHash(paths AccountPaths, manifest rollbackManifest) error {
	hash, err := hashRegularFile(paths.PreMigrationBackupPath)
	if err != nil {
		return err
	}
	if hash != manifest.BackupSHA256 {
		return fmt.Errorf("backup hash mismatch: %w", ErrInvalidData)
	}
	return nil
}

// restorePreMigrationBackup replaces the database with its verified backup and
// returns the restored schema version. All validation precedes mutation.
type schemaRange struct{ current, target int }

func restorePreMigrationBackup(
	ctx context.Context,
	paths AccountPaths,
	holder *keyHolder,
	schema schemaRange,
) (int, error) {
	manifest, err := checkRollbackManifest(paths, schema.current, schema.target)
	if err != nil {
		return 0, err
	}
	if err := verifyBackupHash(paths, manifest); err != nil {
		return 0, refuseRollback("verify backup", err)
	}
	if err := verifyBackupDatabase(ctx, paths, holder, manifest.FromSchema); err != nil {
		return 0, refuseRollback("verify backup database", err)
	}

	// The WAL belongs to the newer database. A stale WAL replayed over the
	// restored file would corrupt it.
	for _, sidecar := range [2]string{paths.DatabasePath + "-wal", paths.DatabasePath + "-shm"} {
		if err := removeFileIfPresent(sidecar); err != nil {
			return 0, err
		}
	}
	if err := syncDir(paths.AccountDir); err != nil {
		return 0, err
	}
	if err := os.Rename(paths.PreMigrationBackupPath, paths.DatabasePath); err != nil {
		return 0, fmt.Errorf("restore backup: %w: %w", ErrUnavailable, err)
	}
	if err := syncDir(paths.AccountDir); err != nil {
		return 0, err
	}
	if err := removeRollbackFiles(paths); err != nil {
		return 0, err
	}
	return manifest.FromSchema, nil
}

func verifyBackupDatabase(ctx context.Context, paths AccountPaths, holder *keyHolder, fromSchema int) error {
	// A backup was checkpointed before the copy, so it has no WAL to read.
	db, err := openInspectionSQLite(paths.PreMigrationBackupPath, holder, mainFileInspection)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	version, err := SchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if version != fromSchema {
		return fmt.Errorf("backup schema %d, want %d: %w", version, fromSchema, ErrInvalidData)
	}
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("check backup: %w: %w", ErrUnavailable, err)
	}
	if result != "ok" {
		return fmt.Errorf("backup failed its integrity check: %w", ErrInvalidData)
	}
	return nil
}

// removeRollbackFiles unlinks the manifest, the backup and their temporary
// files. Removing the manifest first disables rollback if cleanup stops early.
func removeRollbackFiles(paths AccountPaths) error {
	for _, path := range [4]string{
		paths.rollbackManifestTempPath(),
		paths.preMigrationTempPath(),
		paths.RollbackManifestPath,
		paths.PreMigrationBackupPath,
	} {
		if err := removeFileIfPresent(path); err != nil {
			return err
		}
	}
	return syncDir(paths.AccountDir)
}

func (m *Manager) openAtTargetSchema(ctx context.Context, paths AccountPaths, holder *keyHolder, lease *SharedLease) (*sql.DB, error) {
	if err := m.pruneAtTargetSchema(paths, lease); err != nil {
		return nil, err
	}
	return openEncryptedSQLite(ctx, paths.DatabasePath, holder)
}

func (m *Manager) pruneAtTargetSchema(paths AccountPaths, lease *SharedLease) error {
	if _, err := os.Lstat(paths.RollbackManifestPath); err != nil {
		// An absent manifest is the common case. An uncertain stat cannot
		// authorize pruning either.
		return nil
	}
	gate, acquired, err := m.registry.TryAcquireOpenExclusiveGate(lease)
	if err != nil || !acquired {
		return err
	}
	defer func() { _ = gate.AbortForOpen() }()
	if err := pruneStaleRollbackFiles(paths); err != nil {
		return err
	}
	return gate.RestoreSharedForOpen()
}

func pruneStaleRollbackFiles(paths AccountPaths) error {
	manifest, err := readRollbackManifest(paths.RollbackManifestPath)
	if err != nil {
		// An unreadable or ambiguous manifest is left for explicit removal.
		return nil
	}
	if manifest.State == rollbackStateMigrating || backupProvenStale(paths, manifest) {
		return removeRollbackFiles(paths)
	}
	return nil
}

func backupProvenStale(paths AccountPaths, manifest rollbackManifest) bool {
	_, backupErr := os.Lstat(paths.PreMigrationBackupPath)
	if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
		return false
	}
	wal, walErr := os.Lstat(paths.DatabasePath + "-wal")
	if (walErr != nil && !errors.Is(walErr, os.ErrNotExist)) || (wal != nil && !wal.Mode().IsRegular()) {
		return false
	}
	hash, err := hashRegularFile(paths.DatabasePath)
	if err != nil {
		return false
	}
	return errors.Is(backupErr, os.ErrNotExist) || (wal != nil && wal.Size() > 0) || hash != manifest.MigratedSHA256
}
