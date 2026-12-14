package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/persistence/store"
)

const multiCalendarViewColumns = `account_id, range_start_seconds, range_start_nanoseconds,
	range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day`

var multiCalendarTables = []string{
	"calendar_view_sync_state",
	"calendar_view_snapshot_state",
	"calendar_events",
	"calendar_event_rebuild",
	"calendar_event_rebuild_removed",
	"calendar_series_template",
	"calendar_series_instance",
	"calendar_series_exception",
	"calendar_pending_event_creation",
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return count
}

// seedSchema31Calendar fills every calendar view table of a version 31 cache.
func seedSchema31Calendar(t *testing.T, db *sql.DB) {
	t.Helper()
	view := func(start int64) string {
		return fmt.Sprintf(`'account', %d, 0, %d, 0, %d, %d`, start, start+604800, start/86400+25567, start/86400+25574)
	}
	synced, replacing, snapshot := view(1893974400), view(1895184000), view(1895788800)
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO calendar_view_sync_state (`+multiCalendarViewColumns+`, delta_link, last_sync_seconds, last_sync_nanoseconds, write_sync_required)
			VALUES (`+synced+`, 'delta-synced', 1894000000, 5, 1);
		INSERT INTO calendar_view_sync_state (`+multiCalendarViewColumns+`, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active)
			VALUES (`+replacing+`, 'delta-replacing', 'next-replacing', 1894000000, 0, 1);
		INSERT INTO calendar_view_sync_state (`+multiCalendarViewColumns+`) VALUES (`+snapshot+`);
		INSERT INTO calendar_view_snapshot_state (`+multiCalendarViewColumns+`, completed_seconds, completed_nanoseconds)
			VALUES (`+snapshot+`, 1894000000, 7);
		INSERT INTO calendar_events (`+multiCalendarViewColumns+`, event_id, subject, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+synced+`, 'event-1', 'Synthetic subject', 0, 1893978000, 0, 1893981600, 0);
		INSERT INTO calendar_event_rebuild (`+multiCalendarViewColumns+`, event_id, is_in_view, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+replacing+`, 'event-rebuild', 1, 0, 1895190000, 0, 1895193600, 0);
		INSERT INTO calendar_event_rebuild_removed (`+multiCalendarViewColumns+`, event_id)
			VALUES (`+replacing+`, 'event-removed');
		INSERT INTO calendar_series_template (`+multiCalendarViewColumns+`, master_id, is_rebuild, is_all_day)
			VALUES (`+synced+`, 'master-1', 0, 0);
		INSERT INTO calendar_series_instance (`+multiCalendarViewColumns+`, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+synced+`, 'occurrence-1', 0, 'master-1', 1893978000, 0, 1893981600, 0);
		INSERT INTO calendar_series_exception (`+multiCalendarViewColumns+`, event_id, is_rebuild, master_id)
			VALUES (`+synced+`, 'exception-1', 0, 'master-1');
		INSERT INTO calendar_pending_event_creation (`+multiCalendarViewColumns+`, creation_id, subject,
			local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution)
			VALUES (`+synced+`, 'creation-1', 'Pending subject', 1893978000, 0, 1893981600, 0, 'UTC',
			1893978000, 0, 1893981600, 0, 'unresolved');
	`); err != nil {
		t.Fatalf("seed schema 31 calendar fixture: %v", err)
	}
}

// TestMigrations_MultiCalendarKeepsEveryPrimaryRow upgrades a populated schema
// 31 cache. Every row of every view table survives as a primary-calendar row,
// with its cursors, snapshot, and unresolved creation, so no view rescans.
func TestMigrations_MultiCalendarKeepsEveryPrimaryRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 31); err != nil {
		t.Fatalf("MigrateToVersion(31): %v", err)
	}
	seedSchema31Calendar(t, db)
	before := map[string]int{}
	for _, table := range multiCalendarTables {
		before[table] = countRows(t, db, `SELECT COUNT(*) FROM `+table)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema: %v", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != store.LatestSchemaVersion || version < 32 {
		t.Fatalf("schema version = (%d, %v), want latest at or after 32", version, err)
	}
	for _, table := range multiCalendarTables {
		if got := countRows(t, db, `SELECT COUNT(*) FROM `+table); got != before[table] || got == 0 {
			t.Errorf("%s rows = %d, want %d (non-zero)", table, got, before[table])
		}
		if got := countRows(t, db, `SELECT COUNT(*) FROM `+table+` WHERE calendar_id <> ''`); got != 0 {
			t.Errorf("%s has %d rows outside the primary calendar", table, got)
		}
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`); got != 0 {
		t.Fatalf("foreign key violations after the upgrade: %d", got)
	}

	var (
		deltaLink, nextLink  sql.NullString
		lastSync, lastNano   sql.NullInt64
		replacement, pending int
	)
	if err := db.QueryRowContext(ctx, `SELECT delta_link, last_sync_seconds, last_sync_nanoseconds, write_sync_required
		FROM calendar_view_sync_state WHERE delta_link = 'delta-synced'`).Scan(&deltaLink, &lastSync, &lastNano, &pending); err != nil ||
		lastSync.Int64 != 1894000000 || lastNano.Int64 != 5 || pending != 1 {
		t.Fatalf("synced view = (%v, %v, %v, %d), err %v", deltaLink, lastSync, lastNano, pending, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT next_link, replacement_active FROM calendar_view_sync_state WHERE delta_link = 'delta-replacing'`).
		Scan(&nextLink, &replacement); err != nil || nextLink.String != "next-replacing" || replacement != 1 {
		t.Fatalf("replacing view = (%v, %d), err %v", nextLink, replacement, err)
	}
	var subject, resolution string
	if err := db.QueryRowContext(ctx, `SELECT subject, resolution FROM calendar_pending_event_creation WHERE account_id = 'account'`).
		Scan(&subject, &resolution); err != nil || subject != "Pending subject" || resolution != "unresolved" {
		t.Fatalf("pending creation = (%q, %q), err %v", subject, resolution, err)
	}
	// AccountDB.Remove reads exactly this predicate to refuse removal.
	if got := countRows(t, db, `SELECT EXISTS (SELECT 1 FROM calendar_pending_event_creation WHERE account_id = ?1 AND resolution = 'unresolved')`, "account"); got != 1 {
		t.Fatal("the unresolved creation is not found by the removal guard's query")
	}
	var primaryKeyColumns []string
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info('calendar_pending_event_creation') WHERE pk > 0 ORDER BY pk`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		primaryKeyColumns = append(primaryKeyColumns, name)
	}
	if len(primaryKeyColumns) != 1 || primaryKeyColumns[0] != "account_id" {
		t.Fatalf("pending creation primary key = %v, want only account_id", primaryKeyColumns)
	}
	for _, name := range []string{"calendar_series_instance_master", "calendar_series_exception_master"} {
		var sqlText string
		if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?1`, name).Scan(&sqlText); err != nil {
			t.Fatalf("index %s missing: %v", name, err)
		}
		if got := countRows(t, db, `SELECT instr(?1, 'calendar_id')`, sqlText); got == 0 {
			t.Errorf("index %s does not cover calendar_id: %s", name, sqlText)
		}
	}
}

func TestMigrations_MultiCalendarConstraints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema: %v", err)
	}
	insert := func(id, name, color string, primary, canEdit, visible, order any) error {
		_, err := db.ExecContext(ctx, `INSERT INTO calendars (account_id, calendar_id, name, color, is_primary, can_edit, visible, sort_order)
			VALUES ('account', ?1, ?2, ?3, ?4, ?5, ?6, ?7)`, id, name, color, primary, canEdit, visible, order)
		return err
	}
	if err := insert("primary", "Calendar", "auto", 1, 1, 1, 0); err != nil {
		t.Fatalf("valid primary: %v", err)
	}
	if err := insert("secondary", "Team", "lightRed", 0, 0, 1, 1); err != nil {
		t.Fatalf("valid secondary: %v", err)
	}
	for name, err := range map[string]error{
		"second primary":    insert("other", "Other", "auto", 1, 1, 1, 2),
		"duplicate id":      insert("secondary", "Again", "auto", 0, 0, 1, 2),
		"empty id":          insert("", "Name", "auto", 0, 0, 1, 2),
		"empty name":        insert("a", "", "auto", 0, 0, 1, 2),
		"name over 255":     insert("b", string(make([]byte, 256))+"x", "auto", 0, 0, 1, 2),
		"unknown color":     insert("c", "Name", "maxColor", 0, 0, 1, 2),
		"raw hex color":     insert("d", "Name", "#0078D4", 0, 0, 1, 2),
		"bad primary flag":  insert("e", "Name", "auto", 2, 0, 1, 2),
		"bad edit flag":     insert("f", "Name", "auto", 0, 2, 1, 2),
		"bad visible flag":  insert("g", "Name", "auto", 0, 0, 2, 2),
		"negative ordering": insert("h", "Name", "auto", 0, 0, 1, -1),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := insert("max", strings.Repeat("a", 255), "lightBrown", 0, 1, 0, 9); err != nil {
		t.Fatalf("255-byte name rejected: %v", err)
	}

	// A pending creation belongs to the primary calendar alone.
	const view = `'account', 1, 0, 2, 0, 2462500, 2462507`
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_view_sync_state (calendar_id, `+multiCalendarViewColumns+`) VALUES ('secondary', `+view+`)`); err != nil {
		t.Fatalf("secondary view: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_pending_event_creation (calendar_id, `+multiCalendarViewColumns+`, creation_id, subject,
		local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone,
		start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
		VALUES ('secondary', `+view+`, 'c1', 'S', 1, 0, 2, 0, 'UTC', 1, 0, 2, 0)`); err == nil {
		t.Fatal("a pending creation for a secondary calendar was accepted")
	}

	// Deleting a secondary view cascades to its rows and leaves the primary view's.
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_view_sync_state (`+multiCalendarViewColumns+`) VALUES (`+view+`)`); err != nil {
		t.Fatalf("primary view with the same range: %v", err)
	}
	for _, id := range []string{"", "secondary"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO calendar_events (calendar_id, `+multiCalendarViewColumns+`, event_id, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (?1, `+view+`, 'same-event', 0, 1, 0, 2, 0)`, id); err != nil {
			t.Fatalf("event of calendar %q: %v", id, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM calendar_view_sync_state WHERE calendar_id = 'secondary'`); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM calendar_events WHERE calendar_id = 'secondary'`); got != 0 {
		t.Fatalf("secondary events after the view was deleted = %d", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM calendar_events WHERE calendar_id = ''`); got != 1 {
		t.Fatalf("primary events = %d, want 1", got)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_events (calendar_id, `+multiCalendarViewColumns+`, event_id, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
		VALUES ('missing', `+view+`, 'orphan', 0, 1, 0, 2, 0)`); err == nil {
		t.Fatal("an event of a calendar with no view row was accepted")
	}
}
