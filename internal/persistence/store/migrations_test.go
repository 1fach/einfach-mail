package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"

	"einfach-mail/internal/persistence/store"
)

func openInMemorySQLite(t *testing.T) *sql.DB {
	t.Helper()
	db, err := driver.Open(":memory:", func(conn *sqlite3.Conn) error {
		return conn.Exec("PRAGMA foreign_keys = ON")
	})
	if err != nil {
		t.Fatalf("open in-memory sqlite failed: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestApplySchema_ForwardIncrementalAndIdempotent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)

	for version := 1; version <= store.LatestSchemaVersion; version++ {
		if err := store.MigrateToVersion(ctx, db, version); err != nil {
			t.Fatalf("MigrateToVersion(%d) failed: %v", version, err)
		}
		got, err := store.SchemaVersion(ctx, db)
		if err != nil {
			t.Fatalf("SchemaVersion after %d failed: %v", version, err)
		}
		if got != version {
			t.Fatalf("PRAGMA user_version = %d, want %d", got, version)
		}
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("idempotent ApplySchema failed: %v", err)
	}

	if err := store.MigrateToVersion(ctx, db, 1); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("downgrade error = %v, want ErrUnavailable", err)
	}
	if err := store.MigrateToVersion(ctx, db, store.LatestSchemaVersion+1); !errors.Is(err, store.ErrInvalidData) {
		t.Fatalf("out-of-range target error = %v, want ErrInvalidData", err)
	}

	expectedTables := []string{
		"mail_folders",
		"mail_messages",
		"mail_account_sync_scope",
		"mail_sync_state",
		"calendar_view_sync_state",
		"calendar_events",
		"mail_folder_write_sync_requirement",
		"mail_pending_send",
		"calendar_pending_event_creation",
		"calendar_event_rebuild",
		"calendar_event_rebuild_removed",
		"calendar_view_snapshot_state",
		"mail_folder_kind_retries",
		"calendar_series_template",
		"calendar_series_instance",
	}
	for _, table := range expectedTables {
		var exists bool
		err := db.QueryRowContext(
			ctx,
			`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?1)`,
			table,
		).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("expected table %q missing (exists=%v, err=%v)", table, exists, err)
		}
	}

	expectedIndexes := []string{
		"mail_messages_received_order",
		"mail_folders_one_per_kind",
		"mail_messages_unread",
	}
	for _, idx := range expectedIndexes {
		var exists bool
		err := db.QueryRowContext(
			ctx,
			`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = ?1)`,
			idx,
		).Scan(&exists)
		if err != nil || !exists {
			t.Fatalf("expected index %q missing (exists=%v, err=%v)", idx, exists, err)
		}
	}
}

func TestMigrations_ReplacementGenerationPreservesV1Snapshot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)

	if err := store.MigrateToVersion(ctx, db, 1); err != nil {
		t.Fatalf("MigrateToVersion(1) failed: %v", err)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name)
		VALUES ('account', 'inbox', NULL, 'Inbox');
		INSERT INTO mail_account_sync_scope (account_id, query_version, cutoff_seconds, cutoff_nanoseconds)
		VALUES ('account', 1, 10, 0);
		INSERT INTO mail_sync_state (
			account_id, folder_id, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds
		) VALUES ('account', 'inbox', 'synthetic-delta', NULL, 20, 0);
		INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject,
			from_display_name, from_address, sender_display_name, sender_address,
			received_seconds, received_nanoseconds, is_read, body_type, body_content
		) VALUES (
			'account', 'inbox', 'message', 'Synthetic subject',
			NULL, NULL, NULL, NULL, 20, 0, 0, 'text', 'Synthetic body'
		);
	`)
	if err != nil {
		t.Fatalf("insert v1 snapshot failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}

	var gen, active, rev int64
	err = db.QueryRowContext(
		ctx,
		`SELECT full_sync_generation, full_sync_active, checkpoint_revision
		 FROM mail_sync_state WHERE account_id = 'account' AND folder_id = 'inbox'`,
	).Scan(&gen, &active, &rev)
	if err != nil {
		t.Fatalf("query mail_sync_state failed: %v", err)
	}
	// Migration 15 (mail metadata) resets the checkpoint. Migrations 21
	// (attachment flag), 22 (importance), 25 (inference classification) and
	// 26 (categories) and 31 (draft flag) reset it again and, because the folder
	// caches a message, start a replacement scan with generation 1.
	if gen != 1 || active != 1 || rev != 6 {
		t.Fatalf("sync state = (%d, %d, %d), want (1, 1, 6)", gen, active, rev)
	}

	var msgGen sql.NullInt64
	var subject, body string
	err = db.QueryRowContext(
		ctx,
		`SELECT full_sync_generation, subject, body_content
		 FROM mail_messages WHERE account_id = 'account' AND folder_id = 'inbox' AND message_id = 'message'`,
	).Scan(&msgGen, &subject, &body)
	if err != nil {
		t.Fatalf("query mail_messages failed: %v", err)
	}
	if msgGen.Valid || subject != "Synthetic subject" || body != "Synthetic body" {
		t.Fatalf("message = (%v, %q, %q), want (NULL, Synthetic subject, Synthetic body)", msgGen, subject, body)
	}
}

func TestMigrations_MailMetadataPreservesCachedMailAndResetsCheckpoints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)

	if err := store.MigrateToVersion(ctx, db, 14); err != nil {
		t.Fatalf("MigrateToVersion(14) failed: %v", err)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name)
		VALUES ('account', 'inbox', NULL, 'Inbox');
		INSERT INTO mail_account_sync_scope (account_id, query_version, cutoff_seconds, cutoff_nanoseconds)
		VALUES ('account', 2, 10, 123);
		INSERT INTO mail_sync_state (
			account_id, folder_id, delta_link, next_link,
			last_sync_seconds, last_sync_nanoseconds,
			full_sync_generation, full_sync_active, checkpoint_revision
		) VALUES ('account', 'inbox', 'delta', 'next', 20, 456, 3, 1, 7);
		INSERT INTO mail_messages (
			account_id, folder_id, message_id, subject,
			received_seconds, received_nanoseconds, is_read, flag_status,
			body_type, body_content, full_sync_generation
		) VALUES (
			'account', 'inbox', 'message', 'Synthetic subject',
			20, 0, 0, 'flagged', 'text', 'Synthetic body', 3
		);
	`)
	if err != nil {
		t.Fatalf("insert v14 fixture failed: %v", err)
	}

	// Stop at migration 15: later migrations reset the checkpoint again.
	if err := store.MigrateToVersion(ctx, db, 15); err != nil {
		t.Fatalf("MigrateToVersion(15) failed: %v", err)
	}

	var queryVer, cutoffSec, cutoffNsec, gen, active, rev int64
	var deltaLink, nextLink sql.NullString
	var lastSec, lastNsec sql.NullInt64
	err = db.QueryRowContext(
		ctx,
		`SELECT a.query_version, a.cutoff_seconds, a.cutoff_nanoseconds,
		        s.delta_link, s.next_link, s.last_sync_seconds,
		        s.last_sync_nanoseconds, s.full_sync_generation,
		        s.full_sync_active, s.checkpoint_revision
		 FROM mail_account_sync_scope a
		 JOIN mail_sync_state s USING (account_id)`,
	).Scan(&queryVer, &cutoffSec, &cutoffNsec, &deltaLink, &nextLink, &lastSec, &lastNsec, &gen, &active, &rev)
	if err != nil {
		t.Fatalf("query migrated sync state failed: %v", err)
	}
	if queryVer != 3 || cutoffSec != 10 || cutoffNsec != 123 ||
		deltaLink.Valid || nextLink.Valid || lastSec.Valid || lastNsec.Valid ||
		gen != 0 || active != 0 || rev != 8 {
		t.Fatalf("unexpected migrated sync state: ver=%d rev=%d delta=%v", queryVer, rev, deltaLink)
	}
}

func TestMigrations_PendingSendColumnsAndLegacyMigration(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)

	if err := store.MigrateToVersion(ctx, db, 7); err != nil {
		t.Fatalf("MigrateToVersion(7) failed: %v", err)
	}
	_, err := db.ExecContext(
		ctx,
		`INSERT INTO mail_pending_send (
			account_id, operation_id, recipient, subject, created_seconds, created_nanoseconds
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`,
		"synthetic-send-account",
		"8d719f02-64d5-4c4b-905e-0d8ca42c21a8",
		"ada@example.test",
		"Synthetic subject",
		1_800_000_000,
		123_456_789,
	)
	if err != nil {
		t.Fatalf("insert v7 pending send failed: %v", err)
	}

	if err := store.MigrateToVersion(ctx, db, 8); err != nil {
		t.Fatalf("MigrateToVersion(8) failed: %v", err)
	}
	_, err = db.ExecContext(
		ctx,
		`INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, subject,
			source_folder_id, source_message_id, created_seconds, created_nanoseconds
		) VALUES (?1, ?2, 'reply', NULL, ?3, ?4, ?5, ?6, ?7)`,
		"synthetic-reply-account",
		"cc8822c4-6e76-4ea4-9652-f8ee9d0c5232",
		"Synthetic reply subject",
		"inbox",
		"source-message",
		1_800_000_001,
		987_654_321,
	)
	if err != nil {
		t.Fatalf("insert v8 pending reply failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}

	rows, err := db.QueryContext(ctx, "PRAGMA table_info(mail_pending_send)")
	if err != nil {
		t.Fatalf("PRAGMA table_info failed: %v", err)
	}
	defer rows.Close()

	columns := []string{}
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info failed: %v", err)
		}
		columns = append(columns, name)
	}
	wantCols := []string{
		"account_id", "operation_id", "target_kind", "recipient", "recipients_json",
		"subject", "source_folder_id", "source_message_id", "phase", "draft_id",
		"created_seconds", "created_nanoseconds",
	}
	if !slices.Equal(columns, wantCols) {
		t.Fatalf("mail_pending_send columns = %v, want %v", columns, wantCols)
	}

	var targetKind, phase string
	var recipient, draftID sql.NullString
	err = db.QueryRowContext(
		ctx,
		`SELECT target_kind, recipient, phase, draft_id
		 FROM mail_pending_send WHERE account_id = 'synthetic-send-account'`,
	).Scan(&targetKind, &recipient, &phase, &draftID)
	if err != nil {
		t.Fatalf("read migrated send marker failed: %v", err)
	}
	if targetKind != "new_message" || recipient.String != "ada@example.test" ||
		phase != "single_request_may_have_dispatched" || draftID.Valid {
		t.Fatalf("unexpected migrated send marker: kind=%q phase=%q draft=%v", targetKind, phase, draftID)
	}
}

func TestMigrations_ParallelSchemaCompatibilityRepairs(t *testing.T) {
	t.Parallel()

	t.Run("v7 reply branch repair preserves unresolved reply marker", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		db := openInMemorySQLite(t)
		if err := store.MigrateToVersion(ctx, db, 5); err != nil {
			t.Fatalf("MigrateToVersion(5) failed: %v", err)
		}
		_, err := db.ExecContext(ctx, `
			CREATE TABLE mail_pending_send (
				account_id TEXT PRIMARY KEY NOT NULL,
				operation_id TEXT NOT NULL UNIQUE,
				target_kind TEXT NOT NULL CHECK (target_kind IN ('new_message', 'reply')),
				recipient TEXT,
				subject TEXT,
				source_folder_id TEXT,
				source_message_id TEXT,
				created_seconds INTEGER NOT NULL,
				created_nanoseconds INTEGER NOT NULL
					CHECK (created_nanoseconds BETWEEN 0 AND 999999999)
			);
			INSERT INTO mail_pending_send (
				account_id, operation_id, target_kind, recipient, subject,
				source_folder_id, source_message_id, created_seconds, created_nanoseconds
			) VALUES (
				'synthetic-account', '8d719f02-64d5-4c4b-905e-0d8ca42c21a8',
				'reply', NULL, 'Synthetic subject', 'inbox', 'source-message',
				1800000000, 123456789
			);
			PRAGMA user_version = 7;
		`)
		if err != nil {
			t.Fatalf("simulate v7 parallel schema failed: %v", err)
		}

		if err := store.ApplyParallelSchemaCompatibility(ctx, db); err != nil {
			t.Fatalf("ApplyParallelSchemaCompatibility failed: %v", err)
		}
		if err := store.ApplyParallelSchemaCompatibility(ctx, db); err != nil {
			t.Fatalf("repeated ApplyParallelSchemaCompatibility failed: %v", err)
		}
		if err := store.ApplySchema(ctx, db); err != nil {
			t.Fatalf("ApplySchema after repair failed: %v", err)
		}

		var kind, sourceFolder, sourceMsg string
		err = db.QueryRowContext(
			ctx,
			`SELECT target_kind, source_folder_id, source_message_id
			 FROM mail_pending_send WHERE account_id = 'synthetic-account'`,
		).Scan(&kind, &sourceFolder, &sourceMsg)
		if err != nil {
			t.Fatalf("read preserved reply marker failed: %v", err)
		}
		if kind != "reply" || sourceFolder != "inbox" || sourceMsg != "source-message" {
			t.Fatalf("preserved reply marker mismatch: %q %q %q", kind, sourceFolder, sourceMsg)
		}
	})

	t.Run("v5 parallel send branch receives missing flag column", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		db := openInMemorySQLite(t)
		if err := store.MigrateToVersion(ctx, db, 4); err != nil {
			t.Fatalf("MigrateToVersion(4) failed: %v", err)
		}
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_folders (account_id, folder_id, parent_folder_id, display_name)
			VALUES ('account', 'inbox', NULL, 'Inbox');
			INSERT INTO mail_account_sync_scope (account_id, query_version, cutoff_seconds, cutoff_nanoseconds)
			VALUES ('account', 1, 10, 123);
			INSERT INTO mail_sync_state (
				account_id, folder_id, delta_link, next_link,
				last_sync_seconds, last_sync_nanoseconds, full_sync_generation, full_sync_active
			) VALUES ('account', 'inbox', 'delta', 'next', 20, 456, 3, 1);
			CREATE TABLE mail_pending_send (
				account_id TEXT PRIMARY KEY NOT NULL,
				operation_id TEXT NOT NULL UNIQUE,
				recipient TEXT NOT NULL CHECK (length(recipient) > 0),
				subject TEXT NOT NULL CHECK (length(subject) > 0),
				created_seconds INTEGER NOT NULL,
				created_nanoseconds INTEGER NOT NULL
					CHECK (created_nanoseconds BETWEEN 0 AND 999999999)
			);
			PRAGMA user_version = 5;
		`)
		if err != nil {
			t.Fatalf("simulate v5 parallel schema failed: %v", err)
		}

		if err := store.ApplySchema(ctx, db); err != nil {
			t.Fatalf("ApplySchema failed on v5 parallel schema: %v", err)
		}
		var flagCount int
		if err := db.QueryRowContext(ctx, `SELECT count(flag_status) FROM mail_messages`).Scan(&flagCount); err != nil {
			t.Fatalf("flag_status column missing after repair: %v", err)
		}
	})
}

func TestMigrations_CalendarLegacyRecoveryAndConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)

	if err := store.MigrateToVersion(ctx, db, 9); err != nil {
		t.Fatalf("MigrateToVersion(9) failed: %v", err)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO calendar_view_sync_state (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day,
			delta_link, last_sync_seconds, last_sync_nanoseconds
		) VALUES ('account', 1893974400, 0, 1894579200, 0, 2462504, 2462511, 'delta', 1894000000, 0);
		INSERT INTO calendar_view_sync_state (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day
		) VALUES ('account', 1894579200, 0, 1895184000, 0, 2462511, 2462518);
		INSERT INTO calendar_pending_event_creation (
			account_id, range_start_seconds, range_start_nanoseconds,
			range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day,
			creation_id, subject, local_start_seconds, local_start_nanoseconds,
			local_end_seconds, local_end_nanoseconds, time_zone,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds
		) VALUES (
			'account', 1893974400, 0, 1894579200, 0, 2462504, 2462511,
			'8d719f02-64d5-4c4b-905e-0d8ca42c21a8', 'Synthetic event',
			1894006800, 0, 1894010400, 0, 'Etc/UTC', 1894006800, 0, 1894010400, 0
		);
	`)
	if err != nil {
		t.Fatalf("insert v9 calendar fixture failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}

	var resolution, viewScope string
	err = db.QueryRowContext(
		ctx,
		`SELECT resolution, view_scope FROM calendar_pending_event_creation WHERE account_id = 'account'`,
	).Scan(&resolution, &viewScope)
	if err != nil || resolution != "unresolved" || viewScope != "legacy_unbounded" {
		t.Fatalf("legacy marker defaults = (%q, %q, %v), want (unresolved, legacy_unbounded, nil)", resolution, viewScope, err)
	}

	var syncedReq, unsyncedReq int
	if err := db.QueryRowContext(
		ctx,
		`SELECT write_sync_required FROM calendar_view_sync_state WHERE range_start_seconds = 1893974400`,
	).Scan(&syncedReq); err != nil || syncedReq != 1 {
		t.Fatalf("synced view write_sync_required = (%d, %v), want (1, nil)", syncedReq, err)
	}
	if err := db.QueryRowContext(
		ctx,
		`SELECT write_sync_required FROM calendar_view_sync_state WHERE range_start_seconds = 1894579200`,
	).Scan(&unsyncedReq); err != nil || unsyncedReq != 0 {
		t.Fatalf("unsynced view write_sync_required = (%d, %v), want (0, nil)", unsyncedReq, err)
	}
}

func TestMigrations_MailMetadataConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}

	_, err := db.ExecContext(
		ctx,
		`INSERT INTO mail_folders (account_id, folder_id, display_name, kind)
		 VALUES ('account', 'inbox-1', 'Inbox', 'inbox')`,
	)
	if err != nil {
		t.Fatalf("insert inbox failed: %v", err)
	}
	// Duplicate non-other kind for same account must fail unique partial index.
	_, err = db.ExecContext(
		ctx,
		`INSERT INTO mail_folders (account_id, folder_id, display_name, kind)
		 VALUES ('account', 'inbox-2', 'Inbox 2', 'inbox')`,
	)
	if err == nil {
		t.Fatal("expected duplicate inbox kind for same account to fail")
	}
	// Multiple 'other' folders for same account must succeed.
	for _, id := range []string{"plain-1", "plain-2"} {
		if _, err := db.ExecContext(
			ctx,
			`INSERT INTO mail_folders (account_id, folder_id, display_name, kind)
			 VALUES ('account', ?1, 'Plain', 'other')`,
			id,
		); err != nil {
			t.Fatalf("insert plain folder %q failed: %v", id, err)
		}
	}

	// Preview boundary: 256 runes accepted, 257 and empty rejected.
	if _, err := db.ExecContext(
		ctx,
		`INSERT INTO mail_messages (
			account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, preview
		) VALUES ('account', 'inbox-1', 'ok-256', 20, 0, 0, ?1)`,
		strings.Repeat("ä", 256),
	); err != nil {
		t.Fatalf("256-char preview rejected: %v", err)
	}
	for _, bad := range []struct {
		id      string
		preview string
	}{
		{id: "too-long", preview: strings.Repeat("ä", 257)},
		{id: "empty", preview: ""},
	} {
		if _, err := db.ExecContext(
			ctx,
			`INSERT INTO mail_messages (
				account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, preview
			) VALUES ('account', 'inbox-1', ?1, 20, 0, 0, ?2)`,
			bad.id,
			bad.preview,
		); err == nil {
			t.Fatalf("invalid preview case %q was unexpectedly accepted", bad.id)
		}
	}
}

// TestMigrations_SeriesExceptionLinksForceFreshCalendarScans pins the upgrade
// from schema 18: exceptions cached before their master link existed cannot be
// linked afterwards, so every Graph (delta-backed) view restarts as a
// replacement scan from its initial query and drops any half-finished scan.
func TestMigrations_SeriesExceptionLinksForceFreshCalendarScans(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 18); err != nil {
		t.Fatalf("MigrateToVersion(18) failed: %v", err)
	}

	const scope = `'account', %d, 0, %d, 0, %d, %d`
	view := func(start int64) string {
		return fmt.Sprintf(scope, start, start+604800, start/86400+25567, start/86400+25574)
	}
	var (
		synced      = view(1893974400)
		interrupted = view(1894579200)
		replacing   = view(1895184000)
		snapshot    = view(1895788800)
		unsynced    = view(1896393600)
	)
	const viewColumns = `account_id, range_start_seconds, range_start_nanoseconds,
		range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day`
	_, err := db.ExecContext(ctx, `
		INSERT INTO calendar_view_sync_state (`+viewColumns+`, delta_link, last_sync_seconds, last_sync_nanoseconds)
			VALUES (`+synced+`, 'delta-1', 1894000000, 0);
		INSERT INTO calendar_view_sync_state (`+viewColumns+`, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds)
			VALUES (`+interrupted+`, 'delta-2', 'next-2', 1894000000, 0);
		INSERT INTO calendar_view_sync_state (`+viewColumns+`, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active)
			VALUES (`+replacing+`, 'delta-3', 'next-3', 1894000000, 0, 1);
		INSERT INTO calendar_view_sync_state (`+viewColumns+`) VALUES (`+snapshot+`);
		INSERT INTO calendar_view_snapshot_state (`+viewColumns+`, completed_seconds, completed_nanoseconds)
			VALUES (`+snapshot+`, 1894000000, 0);
		INSERT INTO calendar_view_sync_state (`+viewColumns+`) VALUES (`+unsynced+`);

		INSERT INTO calendar_series_template (`+viewColumns+`, master_id, is_rebuild, is_all_day)
			VALUES (`+replacing+`, 'master-active', 0, 0), (`+replacing+`, 'master-rebuild', 1, 0);
		INSERT INTO calendar_event_rebuild (
			`+viewColumns+`, event_id, is_in_view, is_all_day,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds
		) VALUES (`+replacing+`, 'event-rebuild', 1, 0, 1895190000, 0, 1895193600, 0);
		INSERT INTO calendar_event_rebuild_removed (`+viewColumns+`, event_id)
			VALUES (`+replacing+`, 'event-removed');
	`)
	if err != nil {
		t.Fatalf("insert v18 calendar fixture failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}

	type viewState struct {
		replacementActive int
		deltaLink         sql.NullString
		nextLink          sql.NullString
		lastSyncSeconds   sql.NullInt64
	}
	read := func(start int64) viewState {
		t.Helper()
		var state viewState
		if err := db.QueryRowContext(ctx, `
			SELECT replacement_active, delta_link, next_link, last_sync_seconds
			FROM calendar_view_sync_state WHERE range_start_seconds = ?1`, start,
		).Scan(&state.replacementActive, &state.deltaLink, &state.nextLink, &state.lastSyncSeconds); err != nil {
			t.Fatalf("read view %d: %v", start, err)
		}
		return state
	}

	for _, start := range []int64{1893974400, 1894579200, 1895184000} {
		state := read(start)
		if state.replacementActive != 1 || state.nextLink.Valid || !state.deltaLink.Valid || !state.lastSyncSeconds.Valid {
			t.Errorf("delta view %d = %+v, want a replacement scan from the initial query that keeps the visible snapshot", start, state)
		}
	}
	for _, start := range []int64{1895788800, 1896393600} {
		state := read(start)
		if state.replacementActive != 0 || state.nextLink.Valid || state.deltaLink.Valid {
			t.Errorf("non-delta view %d = %+v, want it untouched", start, state)
		}
	}

	for table, want := range map[string]int{
		"calendar_series_template WHERE is_rebuild = 1": 0,
		"calendar_series_template WHERE is_rebuild = 0": 1,
		"calendar_event_rebuild":                        0,
		"calendar_event_rebuild_removed":                0,
	} {
		var got int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&got); err != nil || got != want {
			t.Errorf("%s rows = (%d, %v), want %d", table, got, err, want)
		}
	}
}
