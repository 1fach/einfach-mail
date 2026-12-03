package store

import (
	"context"
	"database/sql"
	"fmt"
)

const (
	flagSchemaVersion          = 5
	replySchemaBaseVersion     = 7
	replySchemaRepairedVersion = 8
)

const flagSchemaTransitionSQL = `
ALTER TABLE mail_messages ADD COLUMN flag_status TEXT
    CHECK (flag_status IS NULL OR flag_status IN (
        'not_flagged', 'flagged', 'complete'
    ));

UPDATE mail_account_sync_scope SET query_version = 2;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0;

UPDATE mail_messages SET full_sync_generation = NULL;
`

const folderWriteSyncRequirementTableSQL = `
CREATE TABLE mail_folder_write_sync_requirement (
    account_id TEXT NOT NULL,
    folder_id TEXT NOT NULL,
    PRIMARY KEY (account_id, folder_id),
    FOREIGN KEY (account_id, folder_id)
        REFERENCES mail_folders (account_id, folder_id)
        ON DELETE CASCADE
);
`

// ApplyParallelSchemaCompatibility normalizes historical parallel-branch
// schema layouts (v5 send-only branch and v7 reply branch) before running
// forward migrations.
func ApplyParallelSchemaCompatibility(ctx context.Context, db *sql.DB) error {
	version, err := SchemaVersion(ctx, db)
	if err != nil {
		return err
	}

	if version == replySchemaBaseVersion {
		hasTargetKind, err := hasColumn(ctx, db, "mail_pending_send", "target_kind")
		if err != nil {
			return err
		}
		if hasTargetKind {
			return repairReplySchema(ctx, db)
		}
	}

	if version == flagSchemaVersion {
		return repairFlagSchema(ctx, db)
	}
	return nil
}

func repairReplySchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reply schema repair: %w: %w", ErrUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }()

	exists, err := hasTable(ctx, tx, "mail_folder_write_sync_requirement")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, folderWriteSyncRequirementTableSQL); err != nil {
			return fmt.Errorf("create folder write sync table during repair: %w: %w", ErrUnavailable, err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", replySchemaRepairedVersion)); err != nil {
		return fmt.Errorf("set repaired schema version: %w: %w", ErrUnavailable, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reply schema repair: %w: %w", ErrUnavailable, err)
	}
	return nil
}

func repairFlagSchema(ctx context.Context, db *sql.DB) error {
	exists, err := hasColumn(ctx, db, "mail_messages", "flag_status")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin flag schema repair: %w: %w", ErrUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, flagSchemaTransitionSQL); err != nil {
		return fmt.Errorf("apply flag schema transition repair: %w: %w", ErrUnavailable, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit flag schema repair: %w: %w", ErrUnavailable, err)
	}
	return nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func hasTable(ctx context.Context, q queryRower, table string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?1
		)`,
		table,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check table %q: %w: %w", table, ErrUnavailable, err)
	}
	return exists, nil
}

func hasColumn(ctx context.Context, q queryRower, table, column string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM pragma_table_info(?1) WHERE name = ?2
		)`,
		table,
		column,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check column %q.%q: %w: %w", table, column, ErrUnavailable, err)
	}
	return exists, nil
}
