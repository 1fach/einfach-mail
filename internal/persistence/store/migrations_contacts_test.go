package store_test

import (
	"context"
	"testing"

	"einfach-mail/internal/persistence/store"
)

func TestMigrations_ContactsAreVersionTwentySevenAndKeepTheMessageQueryVersion(t *testing.T) {
	t.Parallel()
	if store.MessageQueryVersion < 7 || store.LatestSchemaVersion < 27 {
		t.Fatalf("versions = (query %d, schema %d), want (at least 7, at least 27)", store.MessageQueryVersion, store.LatestSchemaVersion)
	}
}

// TestMigrations_ContactsLeaveAPopulatedSchema26CacheUntouched upgrades a
// populated schema 26 cache. Contacts are a separate table, so no mail row, scan
// checkpoint or query version changes and no folder rescans.
func TestMigrations_ContactsLeaveAPopulatedSchema26CacheUntouched(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 26); err != nil {
		t.Fatalf("MigrateToVersion(26) failed: %v", err)
	}
	seedSyncedCache(t, db, 7)
	before := map[string]syncCheckpoint{}
	for _, folder := range []string{"inbox", "archive", "empty"} {
		before[folder] = readCheckpoint(t, db, folder)
	}

	// Stop before migration 31, which restarts every folder on purpose.
	if err := store.MigrateToVersion(ctx, db, 30); err != nil {
		t.Fatalf("MigrateToVersion(30) failed: %v", err)
	}
	var queryVersion int
	if err := db.QueryRowContext(ctx, `SELECT query_version FROM mail_account_sync_scope WHERE account_id = 'account'`).Scan(&queryVersion); err != nil || queryVersion != 7 {
		t.Fatalf("query_version = (%d, %v), want 7 kept", queryVersion, err)
	}
	for folder, want := range before {
		if got := readCheckpoint(t, db, folder); got != want {
			t.Errorf("%s checkpoint = %+v, want it unchanged from %+v", folder, got, want)
		}
	}
	var messages, withGeneration int
	if err := db.QueryRowContext(ctx, `SELECT count(*), count(full_sync_generation) FROM mail_messages`).Scan(&messages, &withGeneration); err != nil ||
		messages != 3 || withGeneration != 3 {
		t.Errorf("messages = (%d, %d with a scan generation, %v), want 3 untouched", messages, withGeneration, err)
	}
	var contacts int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_contacts`).Scan(&contacts); err != nil || contacts != 0 {
		t.Errorf("mail_contacts rows = (%d, %v), want an empty table", contacts, err)
	}
	var index string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'mail_contacts_order'`).Scan(&index); err != nil {
		t.Errorf("mail_contacts_order index missing: %v", err)
	}
}

func TestMigrations_ContactsTableConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, id, name, addresses string, order int) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_contacts (account_id, contact_id, display_name, email_addresses_json, sort_order)
			VALUES (?1, ?2, ?3, ?4, ?5)`, account, id, name, addresses, order)
		return err
	}
	if err := insert("account", "one", "", `["one@example.test"]`, 0); err != nil {
		t.Fatalf("an empty display name must be allowed: %v", err)
	}
	if err := insert("another", "one", "Synthetic", `["one@example.test"]`, 0); err != nil {
		t.Errorf("the same contact id under another account rejected: %v", err)
	}
	for label, err := range map[string]error{
		"duplicate contact": insert("account", "one", "Synthetic", `["one@example.test"]`, 1),
		"negative order":    insert("account", "two", "Synthetic", `["one@example.test"]`, -1),
	} {
		if err == nil {
			t.Errorf("%s accepted, want the schema to reject it", label)
		}
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO mail_contacts (account_id, contact_id, display_name, email_addresses_json, sort_order)
		VALUES ('account', 'three', NULL, '[]', 0)`); err == nil {
		t.Error("a NULL display name accepted")
	}
}
