package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	persistcalendar "einfach-mail/internal/persistence/calendar"
)

func eventIDOf(t *testing.T, id string) domainshared.EventID {
	t.Helper()
	eid, err := domainshared.NewEventID(id)
	if err != nil {
		t.Fatal(err)
	}
	return eid
}

// masterChange mirrors Graph's seriesMaster record: the full property set.
func masterChange(t *testing.T, id, subject string, allDay bool) domaincalendar.DeltaChange {
	t.Helper()
	var patch domaincalendar.SeriesTemplatePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetLocation(domainshared.Some("Room A"))
	patch.SetIsAllDay(allDay)
	patch.SetOriginalStartTimeZone(domainshared.Some("Europe/Berlin"))
	patch.SetOriginalEndTimeZone(domainshared.Some("Europe/Berlin"))
	return domaincalendar.NewSeriesMasterChange(eventIDOf(t, id), patch)
}

// instanceChange mirrors Graph's sparse occurrence record: id, series id, start and end only.
func instanceChange(t *testing.T, id, master string, start, end time.Time) domaincalendar.DeltaChange {
	t.Helper()
	instance, err := domaincalendar.NewSeriesInstance(eventIDOf(t, master), start, end)
	if err != nil {
		t.Fatal(err)
	}
	return domaincalendar.NewSeriesInstanceChange(eventIDOf(t, id), instance)
}

func nextPage(n string, changes ...domaincalendar.DeltaChange) domaincalendar.DeltaPage {
	return domaincalendar.NewDeltaPage(
		changes,
		domaincalendar.NextDeltaPage(domaincalendar.NewDeltaLink("https://example.test/cal/next-"+n)),
	)
}

func finalPage(n string, changes ...domaincalendar.DeltaChange) domaincalendar.DeltaPage {
	return domaincalendar.NewDeltaPage(
		changes,
		domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/cal/delta-"+n)),
	)
}

func commitPages(
	t *testing.T,
	env *calendarTestEnv,
	view domaincalendar.ViewReference,
	pages ...domaincalendar.DeltaPage,
) {
	t.Helper()
	for i, page := range pages {
		if _, err := env.cache.CommitCalendarDeltaPage(context.Background(), view, page, view.Range().Start()); err != nil {
			t.Fatalf("CommitCalendarDeltaPage %d: %v", i+1, err)
		}
	}
}

type shownEvent struct {
	id      string
	subject string
}

func listShown(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference) []shownEvent {
	t.Helper()
	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	shown := make([]shownEvent, 0, len(events))
	for _, event := range events {
		subject, _ := event.Subject().Get()
		shown = append(shown, shownEvent{id: event.ID().Value(), subject: subject})
	}
	return shown
}

func requireShown(t *testing.T, got []shownEvent, want ...shownEvent) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("shown events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("shown events = %v, want %v", got, want)
		}
	}
}

func TestSeriesOccurrencesInheritMasterAcrossPageOrder(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		pages func(t *testing.T, view domaincalendar.ViewReference) []domaincalendar.DeltaPage
	}{
		{
			name: "occurrences on an earlier page than the master",
			pages: func(t *testing.T, view domaincalendar.ViewReference) []domaincalendar.DeltaPage {
				start := view.Range().Start().Add(9 * time.Hour)
				return []domaincalendar.DeltaPage{
					nextPage("1",
						instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
						instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
					),
					finalPage("1", masterChange(t, "master-1", "Weekly sync", false)),
				}
			},
		},
		{
			name: "master on an earlier page than the occurrences",
			pages: func(t *testing.T, view domaincalendar.ViewReference) []domaincalendar.DeltaPage {
				start := view.Range().Start().Add(9 * time.Hour)
				return []domaincalendar.DeltaPage{
					nextPage("1", masterChange(t, "master-1", "Weekly sync", false)),
					finalPage("1",
						instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
						instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
					),
				}
			},
		},
		{
			name: "occurrences before the master on one page",
			pages: func(t *testing.T, view domaincalendar.ViewReference) []domaincalendar.DeltaPage {
				start := view.Range().Start().Add(9 * time.Hour)
				return []domaincalendar.DeltaPage{
					finalPage("1",
						instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
						instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
						masterChange(t, "master-1", "Weekly sync", false),
					),
				}
			},
		},
		{
			name: "master before the occurrences on one page",
			pages: func(t *testing.T, view domaincalendar.ViewReference) []domaincalendar.DeltaPage {
				start := view.Range().Start().Add(9 * time.Hour)
				return []domaincalendar.DeltaPage{
					finalPage("1",
						masterChange(t, "master-1", "Weekly sync", false),
						instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
						instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
					),
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newCalendarTestEnv(t)
			view := applicationtest.View(env.accountID)

			commitPages(t, env, view, tc.pages(t, view)...)

			requireShown(t, listShown(t, env, view),
				shownEvent{"occ-1", "Weekly sync"},
				shownEvent{"occ-2", "Weekly sync"},
			)
			events, err := env.cache.ListEvents(context.Background(), view)
			if err != nil {
				t.Fatal(err)
			}
			if location, _ := events[0].Location().Get(); location != "Room A" {
				t.Fatalf("occurrence location = %q, want the series location", location)
			}
			if zone, _ := events[0].OriginalStartTimeZone().Get(); zone != "Europe/Berlin" {
				t.Fatalf("occurrence original zone = %q, want the series zone", zone)
			}
		})
	}
}

func TestSeriesAllDayFlagComesFromMaster(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	day := view.Range().Start().Add(24 * time.Hour)

	commitPages(t, env, view, finalPage("1",
		instanceChange(t, "occ-1", "master-1", day, day.Add(24*time.Hour)),
		masterChange(t, "master-1", "Company holiday", true),
	))

	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil || len(events) != 1 || !events[0].Time().IsAllDay() {
		t.Fatalf("events = (%v, %v), want one all-day occurrence", events, err)
	}
}

func TestSeriesMasterRenameUpdatesCachedOccurrences(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1",
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
		instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
	))

	// Later round: only the master changes.
	var rename domaincalendar.SeriesTemplatePatch
	rename.SetSubject(domainshared.Some("Weekly planning"))
	commitPages(t, env, view, finalPage("2", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master-1"), rename)))

	requireShown(t, listShown(t, env, view),
		shownEvent{"occ-1", "Weekly planning"},
		shownEvent{"occ-2", "Weekly planning"},
	)
}

func TestSeriesOccurrenceChangeUsesCachedMaster(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1",
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
	))

	// Later round: a new occurrence and a moved occurrence arrive without the master.
	commitPages(t, env, view, finalPage("2",
		instanceChange(t, "occ-1", "master-1", start.Add(time.Hour), start.Add(90*time.Minute)),
		instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
	))

	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil || len(events) != 2 {
		t.Fatalf("events = (%v, %v), want 2", events, err)
	}
	moved, _, _ := events[0].Time().Timed()
	if events[0].ID().Value() != "occ-1" || !moved.Equal(start.Add(time.Hour)) {
		t.Fatalf("occ-1 start = %v, want the moved instant", moved)
	}
	requireShown(t, listShown(t, env, view),
		shownEvent{"occ-1", "Weekly sync"},
		shownEvent{"occ-2", "Weekly sync"},
	)
}

func TestSeriesMasterRemovalRemovesOccurrences(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1",
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
		instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
		timedUpsert(t, "single-1", "One-off", start.Add(48*time.Hour), start.Add(49*time.Hour)),
	))
	commitPages(t, env, view, finalPage("2", domaincalendar.NewRemovedChange(eventIDOf(t, "master-1"))))

	requireShown(t, listShown(t, env, view), shownEvent{"single-1", "One-off"})

	// A new occurrence of the removed series is an orphan again.
	_, err := env.cache.CommitCalendarDeltaPage(
		context.Background(),
		view,
		finalPage("3", instanceChange(t, "occ-3", "master-1", start, start.Add(30*time.Minute))),
		start,
	)
	if !errors.Is(err, appcalendar.ErrSeriesMasterMissing) {
		t.Fatalf("occurrence of a removed series error = %v, want ErrSeriesMasterMissing", err)
	}
}

func TestSeriesOccurrenceWithoutMasterFailsTheRound(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	ctx := context.Background()

	// Mid-round the orphan is held back, never shown with invented fields.
	commitPages(t, env, view, nextPage("1", instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute))))
	requireShown(t, listShown(t, env, view))

	// The round cannot complete while a series is missing.
	_, err := env.cache.CommitCalendarDeltaPage(ctx, view, finalPage("1"), start)
	if !errors.Is(err, appcalendar.ErrSeriesMasterMissing) {
		t.Fatalf("completing a round with an orphan occurrence error = %v, want ErrSeriesMasterMissing", err)
	}
	state, err := env.cache.EnsureView(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if state.LastSynchronizedAt().IsSome() || !state.NextLink().IsSome() {
		t.Fatalf("state = %v, want an incomplete round that keeps its next link", state)
	}
	requireShown(t, listShown(t, env, view))

	// Retrying with the master delivered completes the round.
	commitPages(t, env, view, finalPage("1", masterChange(t, "master-1", "Weekly sync", false)))
	requireShown(t, listShown(t, env, view), shownEvent{"occ-1", "Weekly sync"})
}

func TestSeriesReplacementScanRebuildsTemplatesAndOccurrences(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	ctx := context.Background()
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1",
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute)),
	))

	if _, err := env.cache.BeginCalendarFullResync(
		ctx,
		view,
		domainshared.Some(domaincalendar.NewDeltaLink("https://example.test/cal/reset-1")),
	); err != nil {
		t.Fatal(err)
	}

	// The rescan delivers the occurrence before the renamed master.
	commitPages(t, env, view, nextPage("2", instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute))))
	requireShown(t, listShown(t, env, view), shownEvent{"occ-1", "Weekly sync"})

	commitPages(t, env, view, finalPage("2", masterChange(t, "master-1", "Weekly planning", false)))
	requireShown(t, listShown(t, env, view), shownEvent{"occ-1", "Weekly planning"})

	// A scan that never delivers the master fails instead of reusing the stale template.
	if _, err := env.cache.BeginCalendarFullResync(
		ctx,
		view,
		domainshared.Some(domaincalendar.NewDeltaLink("https://example.test/cal/reset-2")),
	); err != nil {
		t.Fatal(err)
	}
	_, err := env.cache.CommitCalendarDeltaPage(
		ctx,
		view,
		finalPage("3", instanceChange(t, "occ-1", "master-1", start, start.Add(30*time.Minute))),
		start,
	)
	if !errors.Is(err, appcalendar.ErrSeriesMasterMissing) {
		t.Fatalf("replacement without the master error = %v, want ErrSeriesMasterMissing", err)
	}
	requireShown(t, listShown(t, env, view), shownEvent{"occ-1", "Weekly planning"})
}

// exceptionChange mirrors Graph's exception record: every field of its own
// plus the id of the series master it belongs to.
func exceptionChange(
	t *testing.T,
	id, master, subject string,
	start, end time.Time,
) domaincalendar.DeltaChange {
	t.Helper()
	patch, _ := timedUpsert(t, id, subject, start, end).Upsert()
	return domaincalendar.NewSeriesExceptionChange(eventIDOf(t, id), eventIDOf(t, master), patch)
}

// seriesWithException is a master with an occurrence and a moved first occurrence.
func seriesWithException(t *testing.T, start time.Time) []domaincalendar.DeltaChange {
	t.Helper()
	return []domaincalendar.DeltaChange{
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-2", "master-1", start.Add(24*time.Hour), start.Add(24*time.Hour+30*time.Minute)),
		exceptionChange(t, "exc-1", "master-1", "Weekly sync (moved)", start.Add(time.Hour), start.Add(90*time.Minute)),
		timedUpsert(t, "single-1", "One-off", start.Add(48*time.Hour), start.Add(49*time.Hour)),
	}
}

func TestSeriesMasterRemovalRemovesItsExceptions(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))
	requireShown(t, listShown(t, env, view),
		shownEvent{"exc-1", "Weekly sync (moved)"},
		shownEvent{"occ-2", "Weekly sync"},
		shownEvent{"single-1", "One-off"},
	)

	// Graph deletes the series: one removal for the master id, nothing for the exception.
	commitPages(t, env, view, finalPage("2", domaincalendar.NewRemovedChange(eventIDOf(t, "master-1"))))

	requireShown(t, listShown(t, env, view), shownEvent{"single-1", "One-off"})
}

func TestSeriesMasterRemovalRemovesItsExceptionsOnReplacementScan(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))
	if _, err := env.cache.BeginCalendarFullResync(
		context.Background(),
		view,
		domainshared.Some(domaincalendar.NewDeltaLink("https://example.test/cal/reset-1")),
	); err != nil {
		t.Fatal(err)
	}

	commitPages(t, env, view,
		nextPage("2", seriesWithException(t, start)...),
		finalPage("2", domaincalendar.NewRemovedChange(eventIDOf(t, "master-1"))),
	)

	requireShown(t, listShown(t, env, view), shownEvent{"single-1", "One-off"})
}

func TestSeriesExceptionRemovalKeepsTheRestOfTheSeries(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))
	commitPages(t, env, view, finalPage("2", domaincalendar.NewRemovedChange(eventIDOf(t, "exc-1"))))

	requireShown(t, listShown(t, env, view),
		shownEvent{"occ-2", "Weekly sync"},
		shownEvent{"single-1", "One-off"},
	)

	// The removed exception no longer ties to the master, and the series stays intact.
	var rename domaincalendar.SeriesTemplatePatch
	rename.SetSubject(domainshared.Some("Weekly planning"))
	commitPages(t, env, view, finalPage("3", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master-1"), rename)))
	requireShown(t, listShown(t, env, view),
		shownEvent{"occ-2", "Weekly planning"},
		shownEvent{"single-1", "One-off"},
	)
}

func TestSeriesExceptionKeepsItsOwnFieldsWhenTheMasterChanges(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))
	var rename domaincalendar.SeriesTemplatePatch
	rename.SetSubject(domainshared.Some("Weekly planning"))
	commitPages(t, env, view, finalPage("2", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master-1"), rename)))

	requireShown(t, listShown(t, env, view),
		shownEvent{"exc-1", "Weekly sync (moved)"},
		shownEvent{"occ-2", "Weekly planning"},
		shownEvent{"single-1", "One-off"},
	)
}

// TestSeriesCacheUpgradedFromBeforeExceptionLinksDropsGhostExceptions covers a
// cache written before exceptions were linked to their series. Its exception
// has no link, so a master removal Graph sent while the app was closed cannot
// reach it. The upgrade must mark the view for a fresh replacement scan: the
// stale snapshot stays visible until the scan completes, and the scan then
// replaces it with what Graph still holds.
func TestSeriesCacheUpgradedFromBeforeExceptionLinksDropsGhostExceptions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))

	// Rewind the cache to schema version 18: no link table, no links, no all-day
	// marker column, no attachment flag, importance column, signature table, or reminder and
	// online meeting columns.
	db := env.accountDB.DB()
	if _, err := db.ExecContext(ctx, rewindToSchema31SQL); err != nil {
		t.Fatalf("rewind to schema 31: %v", err)
	}
	for _, statement := range []string{
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN attendees_json`,
		`ALTER TABLE calendar_events DROP COLUMN is_organizer`,
		`ALTER TABLE calendar_events DROP COLUMN organizer_json`,
		`ALTER TABLE calendar_events DROP COLUMN attendees_json`,
		`ALTER TABLE calendar_events DROP COLUMN my_response`,
		`ALTER TABLE calendar_events DROP COLUMN response_requested`,
		`ALTER TABLE calendar_events DROP COLUMN is_cancelled`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN is_organizer`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN organizer_json`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN attendees_json`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN my_response`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN response_requested`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN is_cancelled`,
		`ALTER TABLE calendar_series_template DROP COLUMN is_organizer`,
		`ALTER TABLE calendar_series_template DROP COLUMN organizer_json`,
		`ALTER TABLE calendar_series_template DROP COLUMN attendees_json`,
		`ALTER TABLE calendar_series_template DROP COLUMN my_response`,
		`ALTER TABLE calendar_series_template DROP COLUMN response_requested`,
		`ALTER TABLE calendar_series_template DROP COLUMN is_cancelled`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN recurrence_json`,
		`ALTER TABLE mail_folders DROP COLUMN unread_reported_fresh`,
		`DROP TABLE mail_folder_sync_state`,
		`DROP TABLE calendar_series_exception`,
		`DROP TABLE mail_signature`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN is_all_day`,
		`ALTER TABLE mail_messages DROP COLUMN has_attachments`,
		`ALTER TABLE mail_messages DROP COLUMN importance`,
		`DROP TABLE mail_contacts`,
		`DROP TABLE mail_master_categories`,
		`DROP TABLE mail_pending_draft_creation`,
		`ALTER TABLE mail_messages DROP COLUMN is_draft`,
		`ALTER TABLE mail_messages DROP COLUMN categories_json`,
		`ALTER TABLE mail_messages DROP COLUMN inference_classification`,
		`ALTER TABLE calendar_events DROP COLUMN reminder_minutes`,
		`ALTER TABLE calendar_events DROP COLUMN is_online_meeting`,
		`ALTER TABLE calendar_events DROP COLUMN online_meeting_provider`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN reminder_minutes`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN is_online_meeting`,
		`ALTER TABLE calendar_event_rebuild DROP COLUMN online_meeting_provider`,
		`ALTER TABLE calendar_series_template DROP COLUMN reminder_minutes`,
		`ALTER TABLE calendar_series_template DROP COLUMN is_online_meeting`,
		`ALTER TABLE calendar_series_template DROP COLUMN online_meeting_provider`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN reminder_mode`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN reminder_minutes`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN online_meeting_mode`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN online_meeting_provider`,
		`PRAGMA user_version = 18`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("rewind to schema 18 (%s): %v", statement, err)
		}
	}
	if err := env.accountDB.Close(); err != nil {
		t.Fatal(err)
	}

	upgradedDB, err := env.mgr.Open(ctx, env.accountID.Value())
	if err != nil {
		t.Fatalf("reopen upgraded cache: %v", err)
	}
	t.Cleanup(func() { _ = upgradedDB.Close() })
	cache, err := persistcalendar.NewCache(upgradedDB)
	if err != nil {
		t.Fatal(err)
	}
	upgraded := &calendarTestEnv{
		mgr: env.mgr, secrets: env.secrets, accountID: env.accountID, otherID: env.otherID,
		accountDB: upgradedDB, cache: cache,
	}

	state, err := cache.EnsureView(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if !state.ReplacementActive() || state.Request().IsSome() {
		t.Fatalf("upgraded state = %v, want a replacement scan that starts from the initial query", state)
	}
	requireShown(t, listShown(t, upgraded, view),
		shownEvent{"exc-1", "Weekly sync (moved)"},
		shownEvent{"occ-2", "Weekly sync"},
		shownEvent{"single-1", "One-off"},
	)

	// The series was deleted meanwhile, so the scan returns only the one-off event.
	commitPages(t, upgraded, view, finalPage("2", timedUpsert(t, "single-1", "One-off", start.Add(48*time.Hour), start.Add(49*time.Hour))))

	requireShown(t, listShown(t, upgraded, view), shownEvent{"single-1", "One-off"})
}
