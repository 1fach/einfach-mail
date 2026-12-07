package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"einfach-mail/internal/persistence/store"
)

// TestMigrations_CalendarRemindersAddColumnsAndRestartDeltaViews upgrades a
// populated schema 23 cache. Cached events keep their rows and gain the
// "no reminder, no online meeting" defaults, and every Graph (delta-backed)
// view restarts as a replacement scan so the values fill in from the server.
func TestMigrations_CalendarRemindersAddColumnsAndRestartDeltaViews(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 23); err != nil {
		t.Fatalf("MigrateToVersion(23) failed: %v", err)
	}

	view := func(start int64) string {
		return fmt.Sprintf(`'account', %d, 0, %d, 0, %d, %d`, start, start+604800, start/86400+25567, start/86400+25574)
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
	if _, err := db.ExecContext(ctx, `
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

		INSERT INTO calendar_events (`+viewColumns+`, event_id, subject, is_all_day,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
			VALUES (`+synced+`, 'event-cached', 'Synthetic subject', 0, 1893978000, 0, 1893981600, 0);
		INSERT INTO calendar_series_template (`+viewColumns+`, master_id, is_rebuild, is_all_day)
			VALUES (`+replacing+`, 'master-active', 0, 0), (`+replacing+`, 'master-rebuild', 1, 0);
		INSERT INTO calendar_event_rebuild (
			`+viewColumns+`, event_id, is_in_view, is_all_day,
			start_seconds, start_nanoseconds, end_seconds, end_nanoseconds
		) VALUES (`+replacing+`, 'event-rebuild', 1, 0, 1895190000, 0, 1895193600, 0);
		INSERT INTO calendar_event_rebuild_removed (`+viewColumns+`, event_id)
			VALUES (`+replacing+`, 'event-removed');
	`); err != nil {
		t.Fatalf("insert v23 calendar fixture failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	if version, err := store.SchemaVersion(ctx, db); err != nil || version != store.LatestSchemaVersion || version < 24 {
		t.Fatalf("schema version = (%d, %v), want the latest at or after 24", version, err)
	}

	var minutes sql.NullInt64
	var online int
	var provider sql.NullString
	if err := db.QueryRowContext(ctx, `
		SELECT subject, reminder_minutes, is_online_meeting, online_meeting_provider
		FROM calendar_events WHERE event_id = 'event-cached'`,
	).Scan(new(string), &minutes, &online, &provider); err != nil || minutes.Valid || online != 0 || provider.Valid {
		t.Fatalf("cached event = (%v, %d, %v, %v), want it kept with no reminder or meeting", minutes, online, provider, err)
	}
	var templateOnline int
	if err := db.QueryRowContext(ctx, `
		SELECT is_online_meeting FROM calendar_series_template WHERE master_id = 'master-active'`,
	).Scan(&templateOnline); err != nil || templateOnline != 0 {
		t.Fatalf("series template meeting = (%d, %v)", templateOnline, err)
	}

	read := func(start int64) (replacementActive int, delta, next sql.NullString) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `
			SELECT replacement_active, delta_link, next_link
			FROM calendar_view_sync_state WHERE range_start_seconds = ?1`, start,
		).Scan(&replacementActive, &delta, &next); err != nil {
			t.Fatalf("read view %d: %v", start, err)
		}
		return replacementActive, delta, next
	}
	for _, start := range []int64{1893974400, 1894579200, 1895184000} {
		if active, delta, next := read(start); active != 1 || !delta.Valid || next.Valid {
			t.Errorf("delta view %d = (%d, %v, %v), want a replacement scan that keeps the visible snapshot", start, active, delta, next)
		}
	}
	for _, start := range []int64{1895788800, 1896393600} {
		if active, delta, next := read(start); active != 0 || delta.Valid || next.Valid {
			t.Errorf("non-delta view %d = (%d, %v, %v), want it untouched", start, active, delta, next)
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

func TestMigrations_CalendarReminderColumnsRejectInvalidValues(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	const viewColumns = `account_id, range_start_seconds, range_start_nanoseconds,
		range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day`
	const view = `'account', 1893974400, 0, 1894579200, 0, 52600, 52607`
	if _, err := db.ExecContext(ctx, `INSERT INTO calendar_view_sync_state (`+viewColumns+`) VALUES (`+view+`)`); err != nil {
		t.Fatalf("insert view: %v", err)
	}
	const event = `INSERT INTO calendar_events (` + viewColumns + `, event_id, is_all_day,
		start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, %s)
		VALUES (` + view + `, 'e', 0, 1893978000, 0, 1893981600, 0, %s)`
	const series = `INSERT INTO calendar_series_template (` + viewColumns + `, master_id, is_rebuild, is_all_day, %s) VALUES (` + view + `, 'm', 0, 0, %s)`
	for name, statement := range map[string]string{
		"negative event reminder":       fmt.Sprintf(event, "reminder_minutes", "-1"),
		"unknown event provider":        fmt.Sprintf(event, "online_meeting_provider", "'unknown'"),
		"event meeting flag out of set": fmt.Sprintf(event, "is_online_meeting", "2"),
		"negative series reminder":      fmt.Sprintf(series, "reminder_minutes", "-5"),
		"unknown series provider":       fmt.Sprintf(series, "online_meeting_provider", "'zoom'"),
	} {
		if _, err := db.ExecContext(ctx, statement); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, valid := range []string{
		fmt.Sprintf(event, "reminder_minutes", "0"),
		fmt.Sprintf(event, "reminder_minutes, is_online_meeting, online_meeting_provider", "2147483647, 1, 'teamsForBusiness'"),
		fmt.Sprintf(series, "reminder_minutes, is_online_meeting, online_meeting_provider", "15, 1, 'skypeForConsumer'"),
	} {
		if _, err := db.ExecContext(ctx, valid); err != nil {
			t.Errorf("valid row rejected: %v\n%s", err, valid)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM calendar_events; DELETE FROM calendar_series_template`); err != nil {
			t.Fatal(err)
		}
	}
	pending := `INSERT INTO calendar_pending_event_creation (` + viewColumns + `,
		creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds,
		time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, %s)
		VALUES (` + view + `, 'c', 'Synthetic', 1893978000, 0, 1893981600, 0, 'UTC', 1893978000, 0, 1893981600, 0, %s)`
	for name, statement := range map[string]string{
		"unknown reminder mode":    fmt.Sprintf(pending, "reminder_mode", "'sometimes'"),
		"unknown meeting mode":     fmt.Sprintf(pending, "online_meeting_mode", "'maybe'"),
		"negative pending lead":    fmt.Sprintf(pending, "reminder_minutes", "-1"),
		"unknown pending provider": fmt.Sprintf(pending, "online_meeting_provider", "'zoom'"),
	} {
		if _, err := db.ExecContext(ctx, statement); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf(pending, "reminder_mode, reminder_minutes", "'on', 15")); err != nil {
		t.Fatalf("valid pending creation rejected: %v", err)
	}
	var mode, meeting string
	if err := db.QueryRowContext(ctx, `SELECT reminder_mode, online_meeting_mode FROM calendar_pending_event_creation`).Scan(&mode, &meeting); err != nil ||
		mode != "on" || meeting != "unspecified" {
		t.Fatalf("pending modes = (%q, %q, %v), want on and the unspecified default", mode, meeting, err)
	}
}
