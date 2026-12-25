package store_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/persistence/store"
)

const messageRowsWithoutBodySQL = `SELECT account_id, folder_id, message_id, subject, from_display_name, from_address,
	sender_display_name, sender_address, received_seconds, received_nanoseconds, is_read, flag_status, preview,
	full_sync_generation, has_attachments, importance, inference_classification, categories_json, is_draft
	FROM mail_messages ORDER BY folder_id, message_id`

// dumpRows renders every row of query as one line, so two dumps compare equal
// exactly when every column of every row matches.
func dumpRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		var line strings.Builder
		for _, value := range values {
			if value.Valid {
				line.WriteString("'" + value.String + "'|")
			} else {
				line.WriteString("NULL|")
			}
		}
		lines = append(lines, line.String())
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func seedSchema32Markers(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, recipients_json, subject,
			source_folder_id, source_message_id, phase, draft_id, created_seconds, created_nanoseconds
		) VALUES ('account', 'op-send', 'saved_draft', NULL, '["ada@example.test"]', 'Synthetic', NULL, NULL,
			'send_may_have_dispatched', 'draft-1', 10, 1);
		INSERT INTO mail_pending_draft_creation (account_id, operation_id, subject, created_seconds, created_nanoseconds)
			VALUES ('other', 'op-draft', 'Synthetic', 11, 2);
		INSERT INTO mail_folder_write_sync_requirement (account_id, folder_id) VALUES ('account', 'inbox');
		INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject, received_seconds, received_nanoseconds, is_read, is_draft,
			body_type, body_content
		) VALUES ('account', 'inbox', 'draft', 'Synthetic draft', 17, 0, 1, 1, 'html', '<p>draft body</p>');
	`); err != nil {
		t.Fatalf("seed schema 32 markers: %v", err)
	}
}

func TestMigrations_RecipientsClearOnlyBodiesAndKeepEverythingElse(t *testing.T) {
	t.Parallel()
	if store.LatestSchemaVersion < 33 || store.MessageQueryVersion != 8 {
		t.Fatalf("versions = (query %d, schema %d), want (8, at least 33)", store.MessageQueryVersion, store.LatestSchemaVersion)
	}
	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 32); err != nil {
		t.Fatalf("MigrateToVersion(32): %v", err)
	}
	seedSyncedCache(t, db, 8)
	seedSchema32Markers(t, db)
	if got := countRows(t, db, `SELECT COUNT(*) FROM mail_messages WHERE body_content IS NOT NULL`); got != 3 {
		t.Fatalf("cached bodies before = %d, want 3", got)
	}
	untouched := map[string]string{
		"messages":      messageRowsWithoutBodySQL,
		"folders":       `SELECT * FROM mail_folders ORDER BY folder_id`,
		"sync scope":    `SELECT * FROM mail_account_sync_scope ORDER BY account_id`,
		"sync state":    `SELECT * FROM mail_sync_state ORDER BY folder_id`,
		"pending send":  `SELECT * FROM mail_pending_send ORDER BY account_id`,
		"pending draft": `SELECT * FROM mail_pending_draft_creation ORDER BY account_id`,
		"write marker":  `SELECT * FROM mail_folder_write_sync_requirement ORDER BY folder_id`,
	}
	before := map[string][]string{}
	for name, query := range untouched {
		before[name] = dumpRows(t, db, query)
		if len(before[name]) == 0 {
			t.Fatalf("seed has no %s row", name)
		}
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema: %v", err)
	}
	requireQueryVersionIsLatest(t, db)
	for name, query := range untouched {
		got, want := dumpRows(t, db, query), before[name]
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s changed:\n got %v\nwant %v", name, got, want)
		}
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM mail_messages`); got != 4 {
		t.Errorf("messages = %d, want 4", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM mail_messages WHERE body_type IS NOT NULL OR body_content IS NOT NULL OR recipients_json IS NOT NULL`); got != 0 {
		t.Errorf("rows that still hold a body or recipients = %d, want 0", got)
	}
}

func TestMigrations_RecipientsCheckKeepsBodyAndRecipientsTogether(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 32); err != nil {
		t.Fatalf("MigrateToVersion(32): %v", err)
	}
	seedSyncedCache(t, db, store.MessageQueryVersion)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema: %v", err)
	}

	const (
		recipients = `'{"to":[],"cc":[],"bcc":[],"unlisted":0}'`
		withBoth   = `UPDATE mail_messages SET body_type = 'text', body_content = 'x', recipients_json = ` + recipients + ` WHERE message_id = 'two'`
		clearBoth  = `UPDATE mail_messages SET body_type = NULL, body_content = NULL, recipients_json = NULL WHERE message_id = 'two'`
	)
	// Each case starts from a row that holds both, or neither, and must be refused.
	for name, c := range map[string]struct{ setup, statement string }{
		"body without recipients":       {clearBoth, `UPDATE mail_messages SET body_type = 'text', body_content = 'x' WHERE message_id = 'two'`},
		"recipients without body":       {clearBoth, `UPDATE mail_messages SET recipients_json = ` + recipients + ` WHERE message_id = 'two'`},
		"body cleared on its own":       {withBoth, `UPDATE mail_messages SET body_type = NULL, body_content = NULL WHERE message_id = 'two'`},
		"recipients cleared on its own": {withBoth, `UPDATE mail_messages SET recipients_json = NULL WHERE message_id = 'two'`},
	} {
		if _, err := db.ExecContext(ctx, c.setup); err != nil {
			t.Fatalf("%s: set up: %v", name, err)
		}
		if _, err := db.ExecContext(ctx, c.statement); err == nil {
			t.Errorf("%s: the CHECK accepted the update", name)
		}
	}
	if _, err := db.ExecContext(ctx, clearBoth); err != nil {
		t.Fatalf("clear both: %v", err)
	}
	if _, err := db.ExecContext(ctx, withBoth); err != nil {
		t.Errorf("a body with its recipients was refused: %v", err)
	}
}

func TestMigrations_RecipientsFailureLeavesSchema32Working(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 32); err != nil {
		t.Fatalf("MigrateToVersion(32): %v", err)
	}
	seedSyncedCache(t, db, 8)
	// The column already exists, so the ALTER fails after the UPDATE ran.
	if _, err := db.ExecContext(ctx, `ALTER TABLE mail_messages ADD COLUMN recipients_json TEXT`); err != nil {
		t.Fatalf("plant the column: %v", err)
	}

	err := store.ApplySchema(ctx, db)
	if !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("ApplySchema = %v, want ErrUnavailable", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != 32 {
		t.Fatalf("schema version = (%d, %v), want 32", version, err)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM mail_messages WHERE body_content IS NOT NULL`); got != 2 {
		t.Errorf("cached bodies after the failed migration = %d, want the 2 it had", got)
	}
}
