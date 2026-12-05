package store_test

import (
	"context"
	"strings"
	"testing"

	"einfach-mail/internal/persistence/store"
)

// TestMigrations_SignatureAddsATableAndLeavesTheCacheAlone upgrades a populated
// schema 22 cache. The signature table starts empty, every cached row and sync
// checkpoint stays as it was, and no folder restarts its scan.
func TestMigrations_SignatureAddsATableAndLeavesTheCacheAlone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 22); err != nil {
		t.Fatalf("MigrateToVersion(22) failed: %v", err)
	}
	seedSyncedCache(t, db, 5)
	before := readCheckpoint(t, db, "inbox")

	if err := store.MigrateToVersion(ctx, db, 23); err != nil {
		t.Fatalf("MigrateToVersion(23) failed: %v", err)
	}
	version, err := store.SchemaVersion(ctx, db)
	if err != nil || version != 23 {
		t.Fatalf("schema version = (%d, %v), want 23", version, err)
	}

	var signatures int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_signature`).Scan(&signatures); err != nil || signatures != 0 {
		t.Fatalf("mail_signature rows = (%d, %v), want an empty table", signatures, err)
	}
	var messages int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_messages`).Scan(&messages); err != nil || messages != 3 {
		t.Fatalf("mail_messages rows = (%d, %v), want the 3 seeded rows kept", messages, err)
	}
	if after := readCheckpoint(t, db, "inbox"); after != before {
		t.Fatalf("inbox checkpoint changed from %+v to %+v; a signature table needs no rescan", before, after)
	}
}

func TestMigrations_SignatureTableRejectsBadRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, body string) error {
		_, err := db.ExecContext(ctx, `INSERT INTO mail_signature (account_id, body) VALUES (?1, ?2)`, account, body)
		return err
	}
	if err := insert("account", "Synthetic Sender"); err != nil {
		t.Fatalf("insert of a valid row failed: %v", err)
	}
	if err := insert("account", "Second"); err == nil {
		t.Error("a second row for one account was accepted")
	}
	if err := insert("other", ""); err == nil {
		t.Error("an empty body was accepted; an empty signature is the absence of a row")
	}
	if err := insert("other", strings.Repeat("x", 1001)); err == nil {
		t.Error("a body over 1000 characters was accepted")
	}
}
