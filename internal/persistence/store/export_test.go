package store

import (
	"context"
	"database/sql"
	"fmt"

	"einfach-mail/internal/persistence/crypto"
)

// NewManagerAtSchema returns a manager that migrates and rolls back to schema
// version target instead of LatestSchemaVersion, so tests run real migrations
// across versions that this build otherwise skips.
func NewManagerAtSchema(opts Options, target int) (*Manager, error) {
	manager, err := NewManager(opts)
	if err != nil {
		return nil, err
	}
	manager.schemaTarget = target
	return manager, nil
}

// NewManagerFailingAfter returns a manager at schema version target whose
// transaction aborts after the migration step for version stopAfter.
func NewManagerFailingAfter(opts Options, target, stopAfter int) (*Manager, error) {
	manager, err := NewManagerAtSchema(opts, target)
	if err != nil {
		return nil, err
	}
	manager.afterMigration = func(version int) error {
		if version == stopAfter {
			return fmt.Errorf("simulated interruption after schema %d: %w", stopAfter, ErrUnavailable)
		}
		return nil
	}
	return manager, nil
}

// OpenPreRollbackSQLite models a compatible older build that ignores rollback
// artifacts and writes directly to the live encrypted cache.
func OpenPreRollbackSQLite(ctx context.Context, paths AccountPaths, secrets crypto.SecretStore) (*sql.DB, func(), error) {
	key, err := crypto.LoadOrCreateKey(secrets, paths.CredentialKey, true)
	if err != nil {
		return nil, nil, err
	}
	holder := &keyHolder{key: key}
	db, err := openEncryptedSQLite(ctx, paths.DatabasePath, holder)
	if err != nil {
		holder.zero()
		return nil, nil, err
	}
	return db, holder.zero, nil
}
