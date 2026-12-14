package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"einfach-mail/internal/persistence/store"
)

type syncCheckpoint struct {
	delta, next     sql.NullString
	seconds, nanos  sql.NullInt64
	generation, act int64
	revision        int64
}

func readCheckpoint(t *testing.T, db *sql.DB, folder string) syncCheckpoint {
	t.Helper()
	var c syncCheckpoint
	if err := db.QueryRowContext(context.Background(), `
		SELECT delta_link, next_link, last_sync_seconds, last_sync_nanoseconds,
		       full_sync_generation, full_sync_active, checkpoint_revision
		FROM mail_sync_state WHERE account_id = 'account' AND folder_id = ?1`, folder,
	).Scan(&c.delta, &c.next, &c.seconds, &c.nanos, &c.generation, &c.act, &c.revision); err != nil {
		t.Fatalf("read %s checkpoint failed: %v", folder, err)
	}
	return c
}

// seedSyncedCache inserts three folders: two that cache messages and one empty.
func seedSyncedCache(t *testing.T, db *sql.DB, queryVersion int) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), fmt.Sprintf(`
		INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name)
		VALUES ('account', 'inbox', NULL, 'Inbox'), ('account', 'archive', NULL, 'Archive'),
			('account', 'empty', NULL, 'Empty');
		INSERT INTO mail_account_sync_scope (account_id, query_version, cutoff_seconds, cutoff_nanoseconds)
		VALUES ('account', %d, 10, 123);
		INSERT INTO mail_sync_state (
			account_id, folder_id, delta_link, next_link,
			last_sync_seconds, last_sync_nanoseconds,
			full_sync_generation, full_sync_active, checkpoint_revision
		) VALUES
			('account', 'inbox', 'delta', 'next', 20, 456, 3, 1, 7),
			('account', 'archive', 'delta-2', NULL, 21, 0, 1, 0, 2),
			('account', 'empty', 'delta-3', NULL, 22, 0, 0, 0, 4);
		INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject, received_seconds, received_nanoseconds,
			is_read, flag_status, preview, body_type, body_content, full_sync_generation
		) VALUES
			('account', 'inbox', 'one', 'Synthetic one', 20, 0, 0, 'flagged', 'Opening one', 'text', 'Body one', 3),
			('account', 'inbox', 'two', 'Synthetic two', 19, 0, 1, NULL, NULL, NULL, NULL, 3),
			('account', 'archive', 'three', 'Synthetic three', 18, 0, 1, 'complete', 'Opening three', 'html', '<p>x</p>', 1);
	`, queryVersion)); err != nil {
		t.Fatalf("insert fixture failed: %v", err)
	}
}

// requireRestartedScan checks the state the mail-scan migrations (21, 22, 25, 26 and 31) leave behind: the old
// links are gone, a folder that caches messages restarts as a replacement scan
// awaiting its initial query, and an empty folder restarts as a plain initial
// sync. baseRevision is the revision each folder held before the migrations.
func requireRestartedScan(t *testing.T, db *sql.DB, bump int64) {
	t.Helper()
	// Migration 31 (draft flag) restarts the scan once more.
	bump++
	type want struct{ revision, generation, active int64 }
	for folder, w := range map[string]want{
		"inbox":   {revision: 7 + bump, generation: 1, active: 1},
		"archive": {revision: 2 + bump, generation: 1, active: 1},
		"empty":   {revision: 4 + bump, generation: 0, active: 0},
	} {
		c := readCheckpoint(t, db, folder)
		if c.delta.Valid || c.next.Valid || c.seconds.Valid || c.nanos.Valid || c.generation != w.generation ||
			c.act != w.active || c.revision != w.revision {
			t.Errorf("%s checkpoint = %+v, want cleared links and %+v", folder, c, w)
		}
	}
}

func requireImportanceUnknownAndRowsKept(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT message_id, subject, is_read, flag_status, preview, body_content, importance, full_sync_generation
		FROM mail_messages ORDER BY message_id`)
	if err != nil {
		t.Fatalf("read migrated messages failed: %v", err)
	}
	defer rows.Close()
	type row struct {
		id, subject         string
		isRead              int
		flag, preview, body sql.NullString
		importance          sql.NullString
		generation          sql.NullInt64
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.subject, &r.isRead, &r.flag, &r.preview, &r.body, &r.importance, &r.generation); err != nil {
			t.Fatalf("scan failed: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows failed: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("migrated %d messages, want 3", len(got))
	}
	for _, r := range got {
		if r.importance.Valid {
			t.Errorf("%s: importance = %q, want NULL (unknown) until the rescan", r.id, r.importance.String)
		}
		if r.generation.Valid {
			t.Errorf("%s: full_sync_generation = %d, want NULL so the scan can reconcile it", r.id, r.generation.Int64)
		}
	}
	if got[0].id != "one" || got[0].subject != "Synthetic one" || got[0].flag.String != "flagged" ||
		got[0].preview.String != "Opening one" || got[0].body.String != "Body one" {
		t.Errorf("message one changed by the migration: %+v", got[0])
	}
}

// TestMigrations_ImportanceKeepsPopulatedSchema21CacheReadableAndForcesRescan
// upgrades a populated schema 21 cache. Its rows must survive with an unknown
// importance, and every folder must restart as a replacement scan so the value
// fills in without user action.
func TestMigrations_ImportanceKeepsPopulatedSchema21CacheReadableAndForcesRescan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 21); err != nil {
		t.Fatalf("MigrateToVersion(21) failed: %v", err)
	}
	seedSyncedCache(t, db, 4)
	// Schema 21 keeps scan state, so give a folder cached attachment values too.
	if _, err := db.ExecContext(ctx, `UPDATE mail_messages SET has_attachments = 1 WHERE message_id = 'one'`); err != nil {
		t.Fatalf("set attachment flag failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	version, err := store.SchemaVersion(ctx, db)
	if err != nil || version != store.LatestSchemaVersion || store.LatestSchemaVersion < 22 {
		t.Fatalf("schema version = (%d, %v), latest = %d, want the latest at or after 22", version, err, store.LatestSchemaVersion)
	}
	if store.MessageQueryVersion < 5 {
		t.Fatalf("MessageQueryVersion = %d, want at least 5", store.MessageQueryVersion)
	}
	requireImportanceUnknownAndRowsKept(t, db)

	var attachments sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT has_attachments FROM mail_messages WHERE message_id = 'one'`).Scan(&attachments); err != nil || !attachments.Valid || attachments.Int64 != 1 {
		t.Errorf("has_attachments of message one = (%v, %v), want 1 kept by the migration", attachments, err)
	}
	var queryVersion int
	if err := db.QueryRowContext(ctx, `SELECT query_version FROM mail_account_sync_scope WHERE account_id = 'account'`).Scan(&queryVersion); err != nil || queryVersion != store.MessageQueryVersion {
		t.Fatalf("query_version = (%d, %v), want %d", queryVersion, err, store.MessageQueryVersion)
	}
	requireRestartedScan(t, db, 3)
}

// TestMigrations_ImportanceFromSchema20RestartsTheScanOnce checks that
// migrations 21, 22, 25 and 26 compose: a cache upgraded across all of them ends in
// the one restarted scan, with the revision bumped by each migration.
func TestMigrations_ImportanceFromSchema20RestartsTheScanOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 20); err != nil {
		t.Fatalf("MigrateToVersion(20) failed: %v", err)
	}
	seedSyncedCache(t, db, 3)

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != store.LatestSchemaVersion {
		t.Fatalf("schema version = (%d, %v), want %d", version, err, store.LatestSchemaVersion)
	}
	requireImportanceUnknownAndRowsKept(t, db)
	requireRestartedScan(t, db, 4)

	var attachments sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT has_attachments FROM mail_messages WHERE message_id = 'one'`).Scan(&attachments); err != nil || attachments.Valid {
		t.Errorf("has_attachments of message one = (%v, %v), want NULL until the scan", attachments, err)
	}
}

func TestMigrations_ImportanceConstraint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO mail_folders (account_id, folder_id, display_name) VALUES ('account', 'inbox', 'Inbox')`); err != nil {
		t.Fatalf("insert folder failed: %v", err)
	}
	insert := func(id string, value any) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_messages (account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, importance)
			VALUES ('account', 'inbox', ?1, 20, 0, 0, ?2)`, id, value)
		return err
	}
	for id, value := range map[string]any{"null": nil, "low": "low", "normal": "normal", "high": "high"} {
		if err := insert(id, value); err != nil {
			t.Errorf("importance %s rejected: %v", id, err)
		}
	}
	for id, value := range map[string]any{"upper": "HIGH", "unlisted": "urgent", "empty": "", "number": 2} {
		if err := insert(id, value); err == nil {
			t.Errorf("importance %s accepted, want the CHECK to reject it", id)
		}
	}
}
