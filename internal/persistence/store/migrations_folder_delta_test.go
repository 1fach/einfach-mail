package store_test

import (
	"context"
	"testing"

	"einfach-mail/internal/persistence/store"
)

// TestMigrations_FolderDeltaKeepsFoldersAndCheckpointsAndStartsStale upgrades a
// populated schema 28 cache. Folders keep their rows, every unread report starts
// stale so no completed round trusts it, and no folder restarts its scan.
func TestMigrations_FolderDeltaKeepsFoldersAndCheckpointsAndStartsStale(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 28); err != nil {
		t.Fatalf("MigrateToVersion(28) failed: %v", err)
	}
	seedSyncedCache(t, db, 7)
	before := readCheckpoint(t, db, "inbox")

	if err := store.MigrateToVersion(ctx, db, 29); err != nil {
		t.Fatalf("MigrateToVersion(29) failed: %v", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != 29 {
		t.Fatalf("schema version = (%d, %v), want 29", version, err)
	}

	var folders, fresh int
	if err := db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(unread_reported_fresh), 0) FROM mail_folders`).Scan(&folders, &fresh); err != nil {
		t.Fatalf("read folders: %v", err)
	}
	if folders != 3 || fresh != 0 {
		t.Fatalf("folders = %d, fresh = %d; want the 3 seeded folders, all stale", folders, fresh)
	}
	var cursors int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_folder_sync_state`).Scan(&cursors); err != nil || cursors != 0 {
		t.Fatalf("mail_folder_sync_state rows = (%d, %v), want an empty table", cursors, err)
	}
	if after := readCheckpoint(t, db, "inbox"); after != before {
		t.Fatalf("inbox checkpoint changed from %+v to %+v; a folder delta needs no rescan", before, after)
	}
}

func TestMigrations_FolderDeltaTablesRejectBadRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insertCursor := func(account, link, root string) error {
		_, err := db.ExecContext(ctx,
			`INSERT INTO mail_folder_sync_state (account_id, delta_link, mailbox_root_id) VALUES (?1, ?2, ?3)`,
			account, link, root)
		return err
	}
	if err := insertCursor("account", "link", "root"); err != nil {
		t.Fatalf("insert of a valid cursor failed: %v", err)
	}
	if err := insertCursor("account", "link-2", "root"); err == nil {
		t.Error("a second cursor for one account was accepted")
	}
	if err := insertCursor("other", "", "root"); err == nil {
		t.Error("an empty delta link was accepted")
	}
	if err := insertCursor("other", "link", ""); err == nil {
		t.Error("an empty mailbox root was accepted")
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name) VALUES ('account', 'f', NULL, 'F')`); err != nil {
		t.Fatalf("insert folder: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE mail_folders SET unread_reported_fresh = 2`); err == nil {
		t.Error("a freshness flag outside 0 and 1 was accepted")
	}
	var fresh int
	if err := db.QueryRowContext(ctx, `SELECT unread_reported_fresh FROM mail_folders`).Scan(&fresh); err != nil || fresh != 0 {
		t.Errorf("new folder freshness = (%d, %v), want the default 0", fresh, err)
	}
}
