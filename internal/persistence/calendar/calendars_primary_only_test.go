package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
)

func TestSeriesWritesRejectSecondaryViews(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	team := secondaryView(env, "team")
	syncViewDelta(t, env, team)

	creation := applicationtest.RecurringCreation(team, "Standup")
	master := applicationtest.SeriesMaster(team, eventIDOf(t, "master-1"), "Standup")
	versioned := applicationtest.VersionedSeriesMaster(master)
	update := applicationtest.SeriesMasterUpdate(versioned, "Renamed")
	for name, err := range map[string]error{
		"create recurring": env.cache.CommitRecurringEventCreation(ctx, creation, applicationtest.CreatedSeriesMaster(creation, "new")),
		"update series":    env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)),
		"delete series":    env.cache.CommitSeriesMasterDeletion(ctx, versioned),
	} {
		if !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s on a secondary view = %v, want ErrUnsupportedOperation", name, err)
		}
	}
}

// A primary write must read and change primary rows only, even when a
// secondary calendar's rows carry the same ids or markers.
func TestPrimaryWritesIgnoreSecondaryRows(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := applicationtest.View(env.accountID)
	team := secondaryView(env, "team")
	start := primary.Range().Start().Add(9 * time.Hour)
	syncViewDelta(t, env, primary, timedUpsert(t, "same-id", "Primary event", start, start.Add(time.Hour)))
	commitPages(t, env, team, finalPage("t1",
		masterChange(t, "master-1", "Team series", false),
		instanceChange(t, "same-id", "master-1", start.Add(24*time.Hour), start.Add(25*time.Hour)),
	))
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team series"})

	db := env.accountDB.DB()
	if _, err := db.ExecContext(ctx, `UPDATE calendar_view_sync_state SET write_sync_required = 1 WHERE calendar_id <> ''`); err != nil {
		t.Fatal(err)
	}
	if required, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || required {
		t.Fatalf("AccountHasCalendarWriteSyncRequired = (%t, %v); a secondary marker is not a primary write marker", required, err)
	}
	if views, err := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID); err != nil || len(views) != 0 {
		t.Fatalf("CalendarWriteSyncRequiredViews = (%d, %v); want none", len(views), err)
	}

	// Confirming a primary write clears primary markers and keeps the secondary ones.
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, primary); err != nil {
		t.Fatal(err)
	}
	primaryEvents, _ := env.cache.ListEvents(ctx, primary)
	versioned := applicationtest.Versioned(primaryEvents[0])
	update := applicationtest.Update(versioned, "Moved")
	if err := env.cache.CommitEventUpdate(ctx, update, applicationtest.UpdatedOccurrence(update)); err != nil {
		t.Fatal(err)
	}
	var secondaryMarked, primaryMarked int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_view_sync_state WHERE calendar_id <> '' AND write_sync_required = 1`).Scan(&secondaryMarked)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_view_sync_state WHERE calendar_id = '' AND write_sync_required = 1`).Scan(&primaryMarked)
	if secondaryMarked == 0 || primaryMarked != 0 {
		t.Fatalf("markers after a primary write: secondary=%d primary=%d; want secondary kept, primary cleared", secondaryMarked, primaryMarked)
	}
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team series"})
	requireTeamSeriesMembership(t, env)

	// A primary deletion keeps the team series membership of the same id.
	if err := env.cache.CommitEventDeletion(ctx, versioned); err != nil {
		t.Fatal(err)
	}
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team series"})
	requireTeamSeriesMembership(t, env)
}

func requireTeamSeriesMembership(t *testing.T, env *calendarTestEnv) {
	t.Helper()
	var instances int
	err := env.accountDB.DB().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM calendar_series_instance WHERE calendar_id <> '' AND event_id = 'same-id'`).Scan(&instances)
	if err != nil || instances == 0 {
		t.Fatalf("team series instances of same-id = %d, %v; a primary write must keep them", instances, err)
	}
}

// The calendars table refuses the values the cache decoder validates again, so
// a damaged row can only come from outside the application.
func TestCalendarsTableRefusesInvalidValues(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	db := env.accountDB.DB()
	insert := func(id, color string, primary, canEdit, visible, order int) error {
		_, err := db.ExecContext(ctx, `INSERT INTO calendars (account_id, calendar_id, name, color, is_primary, can_edit, visible, sort_order)
			VALUES (?1, ?2, 'Name', ?3, ?4, ?5, ?6, ?7)`, env.accountID.Value(), id, color, primary, canEdit, visible, order)
		return err
	}
	for name, row := range map[string]func() error{
		"non-canonical color": func() error { return insert("a", "LIGHTBLUE", 0, 0, 1, 0) },
		"primary flag of 2":   func() error { return insert("b", "auto", 2, 0, 1, 0) },
		"edit flag of 2":      func() error { return insert("c", "auto", 0, 2, 1, 0) },
		"visible flag of 2":   func() error { return insert("d", "auto", 0, 0, 2, 0) },
		"negative order":      func() error { return insert("e", "auto", 0, 0, 1, -1) },
	} {
		if err := row(); err == nil {
			t.Errorf("%s: the calendars table accepted the row", name)
		}
	}
	if err := insert("ok", "auto", 1, 1, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := insert("second", "auto", 1, 0, 1, 1); err == nil {
		t.Error("the calendars table accepted a second primary calendar")
	}
	if got, err := env.cache.ListCalendars(ctx, env.accountID); err != nil || len(got) != 1 {
		t.Fatalf("ListCalendars() = %d, %v; a valid sort order 0 row must load", len(got), err)
	}
}
