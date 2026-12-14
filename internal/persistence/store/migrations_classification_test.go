package store_test

import (
	"context"
	"database/sql"
	"testing"

	"einfach-mail/internal/persistence/store"
)

func requireClassificationUnknownAndRowsKept(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT message_id, subject, flag_status, preview, body_content, inference_classification, full_sync_generation
		FROM mail_messages ORDER BY message_id`)
	if err != nil {
		t.Fatalf("read migrated messages failed: %v", err)
	}
	defer rows.Close()
	type row struct {
		id, subject                         string
		flag, preview, body, classification sql.NullString
		generation                          sql.NullInt64
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.subject, &r.flag, &r.preview, &r.body, &r.classification, &r.generation); err != nil {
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
		if r.classification.Valid {
			t.Errorf("%s: inference_classification = %q, want NULL (unknown) until the rescan", r.id, r.classification.String)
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

func requireQueryVersionIsLatest(t *testing.T, db *sql.DB) {
	t.Helper()
	if store.MessageQueryVersion < 7 || store.LatestSchemaVersion < 26 {
		t.Fatalf("versions = (query %d, schema %d), want (at least 7, at least 26)", store.MessageQueryVersion, store.LatestSchemaVersion)
	}
	var queryVersion int
	if err := db.QueryRowContext(context.Background(), `SELECT query_version FROM mail_account_sync_scope WHERE account_id = 'account'`).Scan(&queryVersion); err != nil || queryVersion != store.MessageQueryVersion {
		t.Fatalf("query_version = (%d, %v), want %d", queryVersion, err, store.MessageQueryVersion)
	}
	if version, err := store.SchemaVersion(context.Background(), db); err != nil || version != store.LatestSchemaVersion {
		t.Fatalf("schema version = (%d, %v), want %d", version, err, store.LatestSchemaVersion)
	}
}

// TestMigrations_ClassificationKeepsPopulatedSchema24CacheReadableAndForcesRescan
// upgrades a populated schema 24 cache. Its rows survive with an unknown
// classification and every folder restarts as a replacement scan, so Focused
// and Other fill in without user action.
func TestMigrations_ClassificationKeepsPopulatedSchema24CacheReadableAndForcesRescan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 24); err != nil {
		t.Fatalf("MigrateToVersion(24) failed: %v", err)
	}
	seedSyncedCache(t, db, 5)
	if _, err := db.ExecContext(ctx, `UPDATE mail_messages SET importance = 'high', has_attachments = 1 WHERE message_id = 'one'`); err != nil {
		t.Fatalf("set cached values failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	requireQueryVersionIsLatest(t, db)
	requireClassificationUnknownAndRowsKept(t, db)
	requireRestartedScan(t, db, 2)

	var importance sql.NullString
	var attachments sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT importance, has_attachments FROM mail_messages WHERE message_id = 'one'`).Scan(&importance, &attachments); err != nil ||
		importance.String != "high" || attachments.Int64 != 1 {
		t.Errorf("earlier columns of message one = (%v, %v, %v), want them kept", importance, attachments, err)
	}
}

// Migrations 22 and 25 both restart the scan; a cache that runs both ends in
// the one restarted scan with the revision bumped by each.
func TestMigrations_ClassificationFromSchema22RestartsTheScanOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 22); err != nil {
		t.Fatalf("MigrateToVersion(22) failed: %v", err)
	}
	seedSyncedCache(t, db, 5)

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	requireQueryVersionIsLatest(t, db)
	requireClassificationUnknownAndRowsKept(t, db)
	requireRestartedScan(t, db, 2)
}

func TestMigrations_ClassificationFromSchema21RestartsTheScanOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 21); err != nil {
		t.Fatalf("MigrateToVersion(21) failed: %v", err)
	}
	seedSyncedCache(t, db, 4)

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	requireQueryVersionIsLatest(t, db)
	requireClassificationUnknownAndRowsKept(t, db)
	requireRestartedScan(t, db, 3)
}

func TestMigrations_ClassificationConstraint(t *testing.T) {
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
			INSERT INTO mail_messages (account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, inference_classification)
			VALUES ('account', 'inbox', ?1, 20, 0, 0, ?2)`, id, value)
		return err
	}
	for id, value := range map[string]any{"null": nil, "focused": "focused", "other": "other"} {
		if err := insert(id, value); err != nil {
			t.Errorf("classification %s rejected: %v", id, err)
		}
	}
	for id, value := range map[string]any{"upper": "FOCUSED", "unlisted": "primary", "short": "x", "unknown": "unknown", "padded": "focused ", "empty": "", "number": 1} {
		if err := insert(id, value); err == nil {
			t.Errorf("classification %s accepted, want the CHECK to reject it", id)
		}
	}
}
