package store_test

import (
	"context"
	"strings"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/persistence/store"
)

func TestMigrations_ComposerRecoveryAddsATableAndLeavesTheCacheAlone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 32); err != nil {
		t.Fatalf("MigrateToVersion(32) failed: %v", err)
	}
	seedSyncedCache(t, db, 5)
	if err := store.MigrateToVersion(ctx, db, 34); err != nil {
		t.Fatalf("MigrateToVersion(34) failed: %v", err)
	}
	before := readCheckpoint(t, db, "inbox")
	if _, err := db.ExecContext(ctx, `
		INSERT INTO mail_pending_draft_save (
			account_id, operation_id, subject, created_seconds, created_nanoseconds, phase, draft_id, has_files
		) VALUES ('a1', 'op-1', 'Synthetic', 10, 1, 'step_uncertain', 'draft-1', 1)`); err != nil {
		t.Fatalf("insert draft save marker failed: %v", err)
	}

	if err := store.MigrateToVersion(ctx, db, 35); err != nil {
		t.Fatalf("MigrateToVersion(35) failed: %v", err)
	}
	if store.LatestSchemaVersion < 35 {
		t.Fatalf("LatestSchemaVersion = %d, want at least 35", store.LatestSchemaVersion)
	}
	var kept int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_composer_recovery`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("mail_composer_recovery rows = (%d, %v), want an empty table", kept, err)
	}
	var messages, markers int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_messages`).Scan(&messages); err != nil || messages != 3 {
		t.Fatalf("mail_messages rows = (%d, %v), want the 3 seeded rows kept", messages, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_pending_draft_save`).Scan(&markers); err != nil || markers != 1 {
		t.Fatalf("mail_pending_draft_save rows = (%d, %v), want the marker kept", markers, err)
	}
	if after := readCheckpoint(t, db, "inbox"); after != before {
		t.Fatalf("inbox checkpoint changed from %+v to %+v; a recovery table needs no rescan", before, after)
	}
}

func TestMigrations_ComposerRecoveryTableRejectsBadRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, kind string, folder, message any, plainOnly int) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_composer_recovery (
				account_id, kind, source_folder_id, source_message_id, to_text, cc_text, bcc_text,
				subject, body, plain_only, from_address, files_json
			) VALUES (?1, ?2, ?3, ?4, '', '', '', '', '{}', ?5, '', '[]')`,
			account, kind, folder, message, plainOnly)
		return err
	}
	if err := insert("a1", "new_message", nil, nil, 0); err != nil {
		t.Fatalf("insert of a new message failed: %v", err)
	}
	if err := insert("a2", "reply", "inbox", "one", 1); err != nil {
		t.Fatalf("insert of a reply failed: %v", err)
	}
	for name, err := range map[string]error{
		"second row for one account":      insert("a1", "new_message", nil, nil, 0),
		"unknown kind":                    insert("a3", "draft", nil, nil, 0),
		"answer without a source":         insert("a4", "reply", nil, nil, 0),
		"new message with a source":       insert("a5", "new_message", "inbox", "one", 0),
		"source with no message":          insert("a6", "reply", "inbox", nil, 0),
		"empty source folder":             insert("a7", "forward", "", "one", 0),
		"plain-only flag outside 0 and 1": insert("a8", "new_message", nil, nil, 2),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestMigrations_ComposerRecoveryBodyBoundIsTheDomainBound(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, body string) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_composer_recovery (
				account_id, kind, to_text, cc_text, bcc_text, subject, body, plain_only, from_address, files_json
			) VALUES (?1, 'new_message', '', '', '', '', ?2, 0, '', '[]')`, account, body)
		return err
	}
	if err := insert("a1", strings.Repeat("a", domainmail.MaxRecoveryBodyBytes)); err != nil {
		t.Fatalf("a body at the bound was refused: %v", err)
	}
	if err := insert("a2", strings.Repeat("a", domainmail.MaxRecoveryBodyBytes+1)); err == nil {
		t.Fatal("a body one byte over the bound was accepted")
	}
}
