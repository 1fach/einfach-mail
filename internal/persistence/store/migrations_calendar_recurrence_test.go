package store_test

import (
	"context"
	"database/sql"
	"testing"

	"einfach-mail/internal/persistence/store"
)

// TestMigrations_CalendarRecurrenceAddsANullableColumnAndKeepsViewsSynced
// upgrades a populated schema 27 cache. A pending creation keeps its row with
// no recurrence, and no view loses its sync checkpoint or cached event.
func TestMigrations_CalendarRecurrenceAddsANullableColumnAndKeepsViewsSynced(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 27); err != nil {
		t.Fatalf("MigrateToVersion(27) failed: %v", err)
	}
	const view = `'account', 1893974400, 0, 1894579200, 0, 25567, 25574`
	const viewColumns = `account_id, range_start_seconds, range_start_nanoseconds,
		range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day`
	if _, err := db.ExecContext(ctx, `
		INSERT INTO calendar_view_sync_state (`+viewColumns+`, delta_link, last_sync_seconds, last_sync_nanoseconds)
			VALUES (`+view+`, 'delta-1', 1894000000, 0);
		INSERT INTO calendar_events (`+viewColumns+`, event_id, subject, is_all_day,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+view+`, 'event-cached', 'Synthetic subject', 0, 1893978000, 0, 1893981600, 0);
		INSERT INTO calendar_pending_event_creation (`+viewColumns+`, creation_id, subject,
			local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+view+`, 'creation-1', 'Synthetic pending', 1893978000, 0, 1893981600, 0, 'UTC',
			1893978000, 0, 1893981600, 0);
	`); err != nil {
		t.Fatalf("insert v27 calendar fixture failed: %v", err)
	}

	// Stop before migration 30, which restarts every delta view on purpose.
	if err := store.MigrateToVersion(ctx, db, 29); err != nil {
		t.Fatalf("MigrateToVersion(29) failed: %v", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != 29 {
		t.Fatalf("schema version = (%d, %v), want 29", version, err)
	}

	var recurrence sql.NullString
	var subject string
	if err := db.QueryRowContext(ctx, `SELECT subject, recurrence_json FROM calendar_pending_event_creation`).
		Scan(&subject, &recurrence); err != nil || subject != "Synthetic pending" || recurrence.Valid {
		t.Errorf("pending creation = (%q, %v, %v), want it kept with no recurrence", subject, recurrence, err)
	}
	var delta sql.NullString
	var lastSync sql.NullInt64
	var replacing int
	if err := db.QueryRowContext(ctx, `
		SELECT delta_link, last_sync_seconds, replacement_active FROM calendar_view_sync_state`,
	).Scan(&delta, &lastSync, &replacing); err != nil || delta.String != "delta-1" || lastSync.Int64 != 1894000000 || replacing != 0 {
		t.Errorf("view checkpoint = (%v, %v, %d, %v), want it unchanged", delta, lastSync, replacing, err)
	}
	var events int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_events`).Scan(&events); err != nil || events != 1 {
		t.Errorf("cached events = (%d, %v), want 1", events, err)
	}
}
