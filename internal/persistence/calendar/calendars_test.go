package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func testCalendar(
	t *testing.T,
	env *calendarTestEnv,
	id, name string,
	color domaincalendar.CalendarColor,
	primary bool,
	order int,
) domaincalendar.Calendar {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewCalendar(domaincalendar.CalendarInput{
		AccountID: env.accountID,
		ID:        applicationtest.Must(domaincalendar.NewCalendarID(id)),
		Name:      name, Color: color, IsPrimary: primary, CanEdit: !primary, Visible: true, SortOrder: order,
	}))
}

func calendarIDs(calendars []domaincalendar.Calendar) []string {
	ids := make([]string, 0, len(calendars))
	for _, cal := range calendars {
		ids = append(ids, cal.ID().Value())
	}
	return ids
}

func secondaryView(env *calendarTestEnv, id string) domaincalendar.ViewReference {
	return applicationtest.View(env.accountID).ForCalendar(applicationtest.Must(domaincalendar.NewCalendarID(id)))
}

func TestCalendarListRoundTripsAndOrdersPrimaryFirst(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	if got, err := env.cache.ListCalendars(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("ListCalendars() on an empty cache = (%v, %v)", got, err)
	}
	list := []domaincalendar.Calendar{
		testCalendar(t, env, "z-last", "Zeta", domaincalendar.CalendarColorLightTeal, false, 2),
		testCalendar(t, env, "b-second", "Beta", domaincalendar.CalendarColorLightGray, false, 1),
		testCalendar(t, env, "a-second", "Alpha", domaincalendar.CalendarColorAuto, false, 1),
		testCalendar(t, env, "p", "Calendar", domaincalendar.CalendarColorLightBlue, true, 0),
	}
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, list); err != nil {
		t.Fatal(err)
	}
	got, err := env.cache.ListCalendars(ctx, env.accountID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"p", "a-second", "b-second", "z-last"}
	if ids := calendarIDs(got); len(ids) != 4 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] || ids[3] != want[3] {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	if !got[0].IsPrimary() || got[0].CanEdit() || got[0].Color() != domaincalendar.CalendarColorLightBlue || got[0].Name() != "Calendar" || !got[0].Visible() {
		t.Fatalf("primary = %v name %q", got[0], got[0].Name())
	}
	if got[1].Color() != domaincalendar.CalendarColorAuto || !got[1].CanEdit() || got[1].SortOrder() != 1 {
		t.Fatalf("secondary = %v", got[1])
	}
	reopened := env.reopen(t)
	if again, err := reopened.ListCalendars(ctx, env.accountID); err != nil || len(again) != 4 {
		t.Fatalf("ListCalendars() after reopen = (%d, %v)", len(again), err)
	}
}

func TestReplaceCalendarsKeepsVisibilityAndPrunesRemovedSecondaryViews(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := testCalendar(t, env, "p", "Calendar", domaincalendar.CalendarColorAuto, true, 0)
	keep := testCalendar(t, env, "keep", "Keep", domaincalendar.CalendarColorLightGreen, false, 1)
	drop := testCalendar(t, env, "drop", "Drop", domaincalendar.CalendarColorLightRed, false, 2)
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, []domaincalendar.Calendar{primary, keep, drop}); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.SetCalendarVisible(ctx, env.accountID, keep.ID(), false); err != nil {
		t.Fatal(err)
	}
	start := applicationtest.View(env.accountID).Range().Start().Add(9 * time.Hour)
	for _, view := range []domaincalendar.ViewReference{
		applicationtest.View(env.accountID), secondaryView(env, "keep"), secondaryView(env, "drop"),
	} {
		syncViewDelta(t, env, view, timedUpsert(t, "event-"+viewName(view), "Synthetic", start, start.Add(time.Hour)))
	}

	renamed := testCalendar(t, env, "keep", "Renamed", domaincalendar.CalendarColorLightPink, false, 5)
	added := testCalendar(t, env, "new", "Brand new", domaincalendar.CalendarColorAuto, false, 6)
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, []domaincalendar.Calendar{primary, renamed, added}); err != nil {
		t.Fatal(err)
	}
	got, err := env.cache.ListCalendars(ctx, env.accountID)
	if err != nil {
		t.Fatal(err)
	}
	if ids := calendarIDs(got); len(ids) != 3 || ids[1] != "keep" || ids[2] != "new" {
		t.Fatalf("calendars = %v", ids)
	}
	if got[1].Visible() || got[1].Name() != "Renamed" || got[1].Color() != domaincalendar.CalendarColorLightPink {
		t.Fatalf("kept calendar = visible %t name %q color %v; visibility must survive, details refresh", got[1].Visible(), got[1].Name(), got[1].Color())
	}
	if !got[2].Visible() || !got[0].Visible() {
		t.Fatal("new and primary calendars must be shown")
	}
	if shown := listShown(t, env, applicationtest.View(env.accountID)); len(shown) != 1 {
		t.Fatalf("primary events = %v; the primary view must never be pruned", shown)
	}
	if shown := listShown(t, env, secondaryView(env, "keep")); len(shown) != 1 {
		t.Fatalf("kept secondary events = %v", shown)
	}
	if shown := listShown(t, env, secondaryView(env, "drop")); len(shown) != 0 {
		t.Fatalf("removed calendar still has events: %v", shown)
	}
	var viewRows, eventRows int
	db := env.accountDB.DB()
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_view_sync_state WHERE calendar_id = 'drop'`).Scan(&viewRows)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_events WHERE calendar_id = 'drop'`).Scan(&eventRows)
	if viewRows != 0 || eventRows != 0 {
		t.Fatalf("rows of the removed calendar: views %d events %d", viewRows, eventRows)
	}

	// With no secondary calendar listed every secondary view goes; the primary stays.
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, []domaincalendar.Calendar{primary}); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_view_sync_state WHERE calendar_id <> ''`).Scan(&viewRows)
	if viewRows != 0 {
		t.Fatalf("secondary views left after an empty secondary list: %d", viewRows)
	}
	if shown := listShown(t, env, applicationtest.View(env.accountID)); len(shown) != 1 {
		t.Fatalf("primary events after the last prune = %v", shown)
	}
}

func viewName(view domaincalendar.ViewReference) string {
	if id, ok := view.CalendarID().Get(); ok {
		return id.Value()
	}
	return "primary"
}

func TestReplaceCalendarsRejectsInvalidListsWithoutChangingTheCache(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := testCalendar(t, env, "p", "Calendar", domaincalendar.CalendarColorAuto, true, 0)
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, []domaincalendar.Calendar{primary}); err != nil {
		t.Fatal(err)
	}
	other := applicationtest.Must(domaincalendar.NewCalendar(domaincalendar.CalendarInput{
		AccountID: env.otherID, ID: applicationtest.Must(domaincalendar.NewCalendarID("o")), Name: "Other",
	}))
	for name, list := range map[string][]domaincalendar.Calendar{
		"duplicate":     {primary, primary},
		"two primaries": {primary, testCalendar(t, env, "q", "Second", domaincalendar.CalendarColorAuto, true, 1)},
		"foreign":       {primary, other},
	} {
		if err := env.cache.ReplaceCalendars(ctx, env.accountID, list); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: ReplaceCalendars() = %v, want ErrCacheInvalidData", name, err)
		}
	}
	if got, err := env.cache.ListCalendars(ctx, env.accountID); err != nil || len(got) != 1 {
		t.Fatalf("calendars after rejected replacements = (%d, %v)", len(got), err)
	}
}

func TestSetCalendarVisibleUpdatesOneCalendar(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := testCalendar(t, env, "p", "Calendar", domaincalendar.CalendarColorAuto, true, 0)
	team := testCalendar(t, env, "team", "Team", domaincalendar.CalendarColorAuto, false, 1)
	if err := env.cache.ReplaceCalendars(ctx, env.accountID, []domaincalendar.Calendar{primary, team}); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.SetCalendarVisible(ctx, env.accountID, team.ID(), false); err != nil {
		t.Fatal(err)
	}
	got, _ := env.cache.ListCalendars(ctx, env.accountID)
	if !got[0].Visible() || got[1].Visible() {
		t.Fatalf("visibility = %t, %t; only the team calendar was hidden", got[0].Visible(), got[1].Visible())
	}
	if err := env.cache.SetCalendarVisible(ctx, env.accountID, team.ID(), true); err != nil {
		t.Fatal(err)
	}
	if got, _ = env.cache.ListCalendars(ctx, env.accountID); !got[1].Visible() {
		t.Fatal("calendar not shown again")
	}
	// Setting the stored value again still finds the calendar.
	if err := env.cache.SetCalendarVisible(ctx, env.accountID, team.ID(), true); err != nil {
		t.Fatalf("SetCalendarVisible(unchanged) = %v", err)
	}
	missing := applicationtest.Must(domaincalendar.NewCalendarID("missing"))
	if err := env.cache.SetCalendarVisible(ctx, env.accountID, missing, true); !errors.Is(err, appcalendar.ErrCalendarNotFound) {
		t.Fatalf("SetCalendarVisible(missing) = %v", err)
	}
}

func TestCalendarListRejectsOtherAccountsAndDamagedRows(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	id := applicationtest.Must(domaincalendar.NewCalendarID("x"))
	if _, err := env.cache.ListCalendars(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ListCalendars(other) = %v", err)
	}
	if err := env.cache.ReplaceCalendars(ctx, env.otherID, nil); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ReplaceCalendars(other) = %v", err)
	}
	if err := env.cache.SetCalendarVisible(ctx, env.otherID, id, true); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("SetCalendarVisible(other) = %v", err)
	}

	db := env.accountDB.DB()
	insert := func(id, name string, primary, order int) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO calendars (account_id, calendar_id, name, color, is_primary, can_edit, visible, sort_order)
			VALUES (?1, ?2, ?3, 'auto', ?4, 0, 1, ?5)`, env.accountID.Value(), id, name, primary, order); err != nil {
			t.Fatal(err)
		}
	}
	for name, row := range map[string]struct{ id, name string }{
		"control character in the name": {"ok", "Bad\x07Name"},
		"padded name":                   {"ok", " padded "},
		"bidi mark in the name":         {"ok", "Bad‮Name"},
		"control character in the id":   {"bad\nid", "Name"},
	} {
		if _, err := db.ExecContext(ctx, `DELETE FROM calendars`); err != nil {
			t.Fatal(err)
		}
		insert(row.id, row.name, 0, 0)
		if _, err := env.cache.ListCalendars(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: ListCalendars() = %v, want ErrCacheInvalidData", name, err)
		}
	}
}

func TestSecondaryViewsAreIsolatedFromThePrimaryView(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := applicationtest.View(env.accountID)
	team, holidays := secondaryView(env, "team"), secondaryView(env, "holidays")
	start := primary.Range().Start().Add(9 * time.Hour)

	syncViewDelta(t, env, primary, timedUpsert(t, "same-id", "Primary event", start, start.Add(time.Hour)))
	if state, err := env.cache.EnsureView(ctx, team); err != nil || state.LastSynchronizedAt().IsSome() {
		t.Fatalf("EnsureView(team) = (%v, %v); a secondary view starts unsynced", state, err)
	}
	syncViewDelta(t, env, team, timedUpsert(t, "same-id", "Team event", start, start.Add(time.Hour)))
	syncViewDelta(t, env, holidays, timedUpsert(t, "holiday", "Holiday", start, start.Add(time.Hour)))

	requireShown(t, listShown(t, env, primary), shownEvent{"same-id", "Primary event"})
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team event"})
	requireShown(t, listShown(t, env, holidays), shownEvent{"holiday", "Holiday"})
	events, _ := env.cache.ListEvents(ctx, team)
	if !events[0].Reference().Equal(team) {
		t.Fatal("a secondary event must carry its secondary view reference")
	}

	// A delta page for one calendar removes only that calendar's event.
	page := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{domaincalendar.NewRemovedChange(eventIDOf(t, "same-id"))},
		domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/cal/d2")),
	)
	if _, err := env.cache.CommitCalendarDeltaPage(ctx, team, page, start); err != nil {
		t.Fatal(err)
	}
	requireShown(t, listShown(t, env, primary), shownEvent{"same-id", "Primary event"})
	requireShown(t, listShown(t, env, team))

	// A snapshot replacement of a secondary view leaves the primary view's cursor alone.
	state, err := env.cache.ReplaceCalendarSnapshot(ctx, holidays, nil, start)
	if err != nil || state.Mode() != appcalendar.SyncSnapshot {
		t.Fatalf("ReplaceCalendarSnapshot(holidays) = (%v, %v)", state, err)
	}
	if primaryState, _ := env.cache.EnsureView(ctx, primary); primaryState.Mode() != appcalendar.SyncIncremental || !primaryState.DeltaLink().IsSome() {
		t.Fatalf("primary state changed by a secondary snapshot: %v", primaryState)
	}
	requireShown(t, listShown(t, env, holidays))
}

func TestSecondaryReplacementScanDoesNotBlockPrimaryWrites(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := applicationtest.View(env.accountID)
	team := secondaryView(env, "team")
	start := primary.Range().Start().Add(9 * time.Hour)
	syncViewDelta(t, env, primary)
	syncViewDelta(t, env, team, timedUpsert(t, "e1", "Team event", start, start.Add(time.Hour)))

	if _, err := env.cache.BeginCalendarFullResync(ctx, team, domainshared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatal(err)
	}
	if state, _ := env.cache.EnsureView(ctx, team); !state.ReplacementActive() {
		t.Fatal("secondary replacement scan did not start")
	}
	if active, err := env.cache.AccountHasActiveReplacement(ctx, env.accountID); err != nil || active {
		t.Fatalf("AccountHasActiveReplacement = (%t, %v); a secondary scan must not block primary writes", active, err)
	}
	requireShown(t, listShown(t, env, team), shownEvent{"e1", "Team event"})
	commitPages(t, env, team, finalPage("2", timedUpsert(t, "e2", "Team event 2", start, start.Add(time.Hour))))
	requireShown(t, listShown(t, env, team), shownEvent{"e2", "Team event 2"})
	if active, _ := env.cache.AccountHasActiveReplacement(ctx, env.accountID); active {
		t.Fatal("scan finished but the account reports a replacement")
	}

	// A primary scan still blocks.
	if _, err := env.cache.BeginCalendarFullResync(ctx, primary, domainshared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatal(err)
	}
	if active, _ := env.cache.AccountHasActiveReplacement(ctx, env.accountID); !active {
		t.Fatal("a primary replacement scan must report an active replacement")
	}
}

func TestWriteMarkersAndCreationsBelongToThePrimaryCalendarOnly(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := applicationtest.View(env.accountID)
	team := secondaryView(env, "team")
	start := primary.Range().Start().Add(9 * time.Hour)
	syncViewDelta(t, env, primary, timedUpsert(t, "same-id", "Primary event", start, start.Add(time.Hour)))
	syncViewDelta(t, env, team, timedUpsert(t, "same-id", "Team event", start, start.Add(time.Hour)))

	// Secondary views reject every write path.
	creation := applicationtest.Creation(team, "Nope")
	teamEvent, _ := env.cache.ListEvents(ctx, team)
	versioned := applicationtest.Versioned(teamEvent[0])
	update := applicationtest.Update(versioned, "Nope")
	for name, err := range map[string]error{
		"mark":    env.cache.MarkCalendarWriteSyncRequired(ctx, team),
		"stage":   func() error { _, err := env.cache.StageEventCreation(ctx, creation); return err }(),
		"reject":  env.cache.MarkEventCreationRejected(ctx, creation),
		"discard": env.cache.DiscardEventCreation(ctx, creation),
		"commit":  env.cache.CommitEventCreation(ctx, creation, teamEvent[0]),
		"update":  env.cache.CommitEventUpdate(ctx, update, applicationtest.UpdatedOccurrence(update)),
		"delete":  env.cache.CommitEventDeletion(ctx, versioned),
	} {
		if !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s on a secondary view = %v, want ErrUnsupportedOperation", name, err)
		}
	}
	if _, found, err := env.cache.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("PendingEventCreation = (%t, %v); a secondary write must not stage a marker", found, err)
	}
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team event"})

	// Marking from the primary view marks primary views only.
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, primary); err != nil {
		t.Fatal(err)
	}
	marked, err := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID)
	if err != nil || len(marked) != 1 || !marked[0].IsPrimaryCalendar() {
		t.Fatalf("CalendarWriteSyncRequiredViews = (%d views, %v), want only the primary view", len(marked), err)
	}
	var secondaryMarked int
	_ = env.accountDB.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM calendar_view_sync_state WHERE calendar_id <> '' AND write_sync_required = 1`).Scan(&secondaryMarked)
	if secondaryMarked != 0 {
		t.Fatalf("%d secondary views were marked by a primary write", secondaryMarked)
	}
	syncViewDelta(t, env, team) // A secondary sync does not clear the primary marker.
	if required, _ := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); !required {
		t.Fatal("a secondary sync cleared the primary write marker")
	}

	// A confirmed primary update and deletion leave a same-id event of another calendar alone.
	primaryEvents, _ := env.cache.ListEvents(ctx, primary)
	primaryVersioned := applicationtest.Versioned(primaryEvents[0])
	primaryUpdate := applicationtest.Update(primaryVersioned, "Moved")
	if err := env.cache.CommitEventUpdate(ctx, primaryUpdate, applicationtest.UpdatedOccurrence(primaryUpdate)); err != nil {
		t.Fatal(err)
	}
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team event"})
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, primary); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.CommitEventDeletion(ctx, primaryVersioned); err != nil {
		t.Fatal(err)
	}
	requireShown(t, listShown(t, env, primary))
	requireShown(t, listShown(t, env, team), shownEvent{"same-id", "Team event"})
}

func TestSeriesWithTheSameIDsStayIsolatedPerCalendar(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	primary := applicationtest.View(env.accountID)
	team := secondaryView(env, "team")
	start := primary.Range().Start().Add(9 * time.Hour)

	// Both calendars hold a master, an instance, and an exception under the same ids.
	series := func(subject string) []domaincalendar.DeltaChange {
		return []domaincalendar.DeltaChange{
			masterChange(t, "master-1", subject, false),
			instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
			exceptionChange(t, "exc-1", "master-1", subject+" (moved)", start.Add(time.Hour), start.Add(90*time.Minute)),
		}
	}
	commitPages(t, env, primary, finalPage("p1", series("Primary sync")...))
	commitPages(t, env, team, finalPage("t1", series("Team sync")...))
	requireShown(t, listShown(t, env, primary),
		shownEvent{"exc-1", "Primary sync (moved)"}, shownEvent{"occ-2", "Primary sync"})
	requireShown(t, listShown(t, env, team),
		shownEvent{"exc-1", "Team sync (moved)"}, shownEvent{"occ-2", "Team sync"})

	// Renaming the team master changes only the team's occurrences.
	commitPages(t, env, team, finalPage("t2", masterChange(t, "master-1", "Team renamed", false)))
	requireShown(t, listShown(t, env, primary),
		shownEvent{"exc-1", "Primary sync (moved)"}, shownEvent{"occ-2", "Primary sync"})
	requireShown(t, listShown(t, env, team),
		shownEvent{"exc-1", "Team sync (moved)"}, shownEvent{"occ-2", "Team renamed"})

	// A replacement scan of the team calendar that drops the master removes the
	// team series and its exception, and leaves the primary series whole.
	if _, err := env.cache.BeginCalendarFullResync(ctx, team,
		domainshared.Some(domaincalendar.NewDeltaLink("https://example.test/cal/reset-team"))); err != nil {
		t.Fatal(err)
	}
	commitPages(t, env, team, finalPage("t3", domaincalendar.NewRemovedChange(eventIDOf(t, "master-1"))))
	requireShown(t, listShown(t, env, team))
	requireShown(t, listShown(t, env, primary),
		shownEvent{"exc-1", "Primary sync (moved)"}, shownEvent{"occ-2", "Primary sync"})

	// Removing the primary master afterwards leaves the team calendar's series gone and empty,
	// and a later team sync still cannot resurrect primary rows.
	commitPages(t, env, primary, finalPage("p2", domaincalendar.NewRemovedChange(eventIDOf(t, "master-1"))))
	requireShown(t, listShown(t, env, primary))
	requireShown(t, listShown(t, env, team))
}
