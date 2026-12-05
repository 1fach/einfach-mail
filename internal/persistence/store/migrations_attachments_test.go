package store_test

import (
	"context"
	"database/sql"
	"testing"

	"einfach-mail/internal/persistence/store"
)

// TestMigrations_AttachmentFlagKeepsPopulatedCacheReadableAndForcesRescan
// upgrades a populated schema 20 cache. Its rows must survive with an unknown
// flag, and every folder must restart as a replacement scan so the flag fills
// in without user action.
func TestMigrations_AttachmentFlagKeepsPopulatedCacheReadableAndForcesRescan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 20); err != nil {
		t.Fatalf("MigrateToVersion(20) failed: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name)
		VALUES ('account', 'inbox', NULL, 'Inbox'), ('account', 'archive', NULL, 'Archive'),
			('account', 'empty', NULL, 'Empty');
		INSERT INTO mail_account_sync_scope (account_id, query_version, cutoff_seconds, cutoff_nanoseconds)
		VALUES ('account', 3, 10, 123);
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
	`); err != nil {
		t.Fatalf("insert schema 20 fixture failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	version, err := store.SchemaVersion(ctx, db)
	if err != nil || version != 21 || store.LatestSchemaVersion != 21 {
		t.Fatalf("schema version = (%d, %v), latest = %d, want 21", version, err, store.LatestSchemaVersion)
	}
	if store.MessageQueryVersion != 4 {
		t.Fatalf("MessageQueryVersion = %d, want 4", store.MessageQueryVersion)
	}

	rows, err := db.QueryContext(ctx, `
		SELECT message_id, subject, is_read, flag_status, preview, body_content, has_attachments, full_sync_generation
		FROM mail_messages ORDER BY message_id`)
	if err != nil {
		t.Fatalf("read migrated messages failed: %v", err)
	}
	defer rows.Close()
	type row struct {
		id, subject         string
		isRead              int
		flag, preview, body sql.NullString
		hasAttachments      sql.NullInt64
		generation          sql.NullInt64
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.subject, &r.isRead, &r.flag, &r.preview, &r.body, &r.hasAttachments, &r.generation); err != nil {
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
		if r.hasAttachments.Valid {
			t.Errorf("%s: has_attachments = %d, want NULL (unknown) until the rescan", r.id, r.hasAttachments.Int64)
		}
		if r.generation.Valid {
			t.Errorf("%s: full_sync_generation = %d, want NULL so the scan can reconcile it", r.id, r.generation.Int64)
		}
	}
	if got[0].id != "one" || got[0].subject != "Synthetic one" || got[0].flag.String != "flagged" ||
		got[0].preview.String != "Opening one" || got[0].body.String != "Body one" {
		t.Errorf("message one changed by the migration: %+v", got[0])
	}

	var queryVersion int
	if err := db.QueryRowContext(ctx, `SELECT query_version FROM mail_account_sync_scope WHERE account_id = 'account'`).Scan(&queryVersion); err != nil || queryVersion != store.MessageQueryVersion {
		t.Fatalf("query_version = (%d, %v), want %d", queryVersion, err, store.MessageQueryVersion)
	}
	type checkpoint struct {
		delta, next      sql.NullString
		sec, nsec        sql.NullInt64
		generation, act  int64
		checkpointRevise int64
	}
	// A folder with cached messages restarts as a replacement scan with a fresh
	// generation, awaiting its initial query. A folder with none has nothing to
	// prune and restarts as a plain initial sync.
	type want struct {
		revision, generation, active int64
	}
	for folder, w := range map[string]want{
		"inbox":   {revision: 8, generation: 1, active: 1},
		"archive": {revision: 3, generation: 1, active: 1},
		"empty":   {revision: 5, generation: 0, active: 0},
	} {
		var c checkpoint
		if err := db.QueryRowContext(ctx, `
			SELECT delta_link, next_link, last_sync_seconds, last_sync_nanoseconds,
			       full_sync_generation, full_sync_active, checkpoint_revision
			FROM mail_sync_state WHERE account_id = 'account' AND folder_id = ?1`, folder,
		).Scan(&c.delta, &c.next, &c.sec, &c.nsec, &c.generation, &c.act, &c.checkpointRevise); err != nil {
			t.Fatalf("read %s checkpoint failed: %v", folder, err)
		}
		if c.delta.Valid || c.next.Valid || c.sec.Valid || c.nsec.Valid || c.generation != w.generation ||
			c.act != w.active || c.checkpointRevise != w.revision {
			t.Errorf("%s checkpoint = %+v, want cleared links and %+v", folder, c, w)
		}
	}
}

func TestMigrations_AttachmentFlagConstraint(t *testing.T) {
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
			INSERT INTO mail_messages (account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, has_attachments)
			VALUES ('account', 'inbox', ?1, 20, 0, 0, ?2)`, id, value)
		return err
	}
	for id, value := range map[string]any{"null": nil, "zero": 0, "one": 1} {
		if err := insert(id, value); err != nil {
			t.Errorf("has_attachments %s rejected: %v", id, err)
		}
	}
	for id, value := range map[string]any{"two": 2, "negative": -1} {
		if err := insert(id, value); err == nil {
			t.Errorf("has_attachments %s accepted, want the CHECK to reject it", id)
		}
	}
}
