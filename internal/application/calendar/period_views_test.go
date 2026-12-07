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

// localPeriodView is the view of the days local days that start on the given
// date in zone, as a calendar period of that length is synced.
func localPeriodView(
	t *testing.T,
	account domainshared.AccountID,
	zone *time.Location,
	year int,
	month time.Month,
	day, days int,
) domaincalendar.ViewReference {
	t.Helper()
	start := time.Date(year, month, day, 0, 0, 0, 0, zone)
	end := time.Date(year, month, day+days, 0, 0, 0, 0, zone)
	viewRange, err := domaincalendar.NewViewRange(
		start.UTC(), end.UTC(),
		domaincalendar.DateOf(time.Date(year, month, day, 12, 0, 0, 0, time.UTC)),
		domaincalendar.DateOf(time.Date(year, month, day+days, 12, 0, 0, 0, time.UTC)),
	)
	if err != nil {
		t.Fatalf("NewViewRange() error = %v", err)
	}
	return domaincalendar.NewViewReference(account, viewRange)
}

func newYork(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("time zone data unavailable: %v", err)
	}
	return zone
}

// Every period syncs, rebuilds and loads on its own exact range: a period that
// has not synced does not become writable because another one did.
func TestPeriodViewsSyncAndLoadIndependently(t *testing.T) {
	t.Parallel()
	zone := newYork(t)
	cases := []struct {
		name  string
		start [3]int
		days  int
		// hours is the length of the period: a daylight-saving change makes
		// a period an hour shorter or longer than whole days.
		hours int
	}{
		{"day", [3]int{2030, 1, 9}, 1, 24},
		{"work week", [3]int{2030, 1, 7}, 5, 5 * 24},
		{"week", [3]int{2030, 1, 7}, 7, 7 * 24},
		{"leap february", [3]int{2028, 2, 1}, 29, 29 * 24},
		{"february", [3]int{2030, 2, 1}, 28, 28 * 24},
		{"thirty-one-day month", [3]int{2030, 1, 1}, 31, 31 * 24},
		{"spring forward day", [3]int{2030, 3, 10}, 1, 23},
		{"spring forward week", [3]int{2030, 3, 4}, 7, 7*24 - 1},
		{"fall back week", [3]int{2030, 10, 28}, 7, 7*24 + 1},
		{"fall back month", [3]int{2030, 11, 1}, 30, 30*24 + 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCalendarFixture(t)
			view := localPeriodView(t, f.account, zone, tc.start[0], time.Month(tc.start[1]), tc.start[2], tc.days)
			if got := view.Range().End().Sub(view.Range().Start()); got != time.Duration(tc.hours)*time.Hour {
				t.Fatalf("period length = %v, want %dh", got, tc.hours)
			}
			f.view = view

			// Nothing synced: loading shows the cache and keeps writes blocked.
			snapshot, err := f.workflow.LoadCachedView(context.Background(), view)
			if err != nil || len(snapshot.Events) != 0 {
				t.Fatalf("LoadCachedView() = %d events, %v", len(snapshot.Events), err)
			}

			start := view.Range().Start().Add(10 * time.Hour)
			change := upsert(t, view, "a")
			f.provider.Deltas = []applicationtest.CalendarDeltaStep{page("done", true, 100, change)}
			if _, err := f.workflow.SyncView(context.Background(), view); err != nil {
				t.Fatalf("SyncView() error = %v", err)
			}
			snapshot, err = f.workflow.LoadCachedView(context.Background(), view)
			if err != nil || len(snapshot.Events) != 1 {
				t.Fatalf("LoadCachedView() after sync = %d events, %v", len(snapshot.Events), err)
			}
			if !snapshot.Events[0].Time().Overlaps(view.Range()) {
				t.Fatalf("event at %v lies outside the period", start)
			}

			f.provider.Deltas = []applicationtest.CalendarDeltaStep{page("rebuilt", true, 100, upsert(t, view, "b"))}
			if _, err := f.workflow.RebuildView(context.Background(), view); err != nil {
				t.Fatalf("RebuildView() error = %v", err)
			}
		})
	}
}

// Syncing one period leaves a different period of the same account unsynced,
// and an event write needs its own period's sync.
func TestSyncingOnePeriodDoesNotReadyAnother(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	day := applicationtest.ViewBetween(f.account, time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC), time.Date(2030, 1, 8, 0, 0, 0, 0, time.UTC))
	month := applicationtest.ViewBetween(f.account, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2030, 2, 1, 0, 0, 0, 0, time.UTC))
	if _, err := f.workflow.SyncView(context.Background(), day); err != nil {
		t.Fatalf("SyncView(day) error = %v", err)
	}
	snapshot, err := f.workflow.LoadCachedView(context.Background(), month)
	if err != nil || snapshot.WriteReadiness == appshared.CalendarWriteReady {
		t.Fatalf("month snapshot = readiness %v, %v; want it blocked until the month syncs", snapshot.WriteReadiness, err)
	}
	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(month, "From the month")); !errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired) {
		t.Fatalf("CreateEvent(month) error = %v, want ErrCalendarWriteSyncRequired", err)
	}
	if f.provider.Count("CreateEvent") != 0 {
		t.Fatal("a creation was dispatched from an unsynced period")
	}
}

// A creation whose outcome is unknown stays the account's saved creation
// while other periods load, refuses a second creation from any of them, and
// is recovered once, never resent, after the person switches period.
func TestSavedCreationSurvivesSwitchingPeriod(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	utc := func(month time.Month, day int) time.Time { return time.Date(2030, month, day, 0, 0, 0, 0, time.UTC) }
	week := applicationtest.ViewBetween(f.account, utc(1, 7), utc(1, 14))
	day := applicationtest.ViewBetween(f.account, utc(1, 9), utc(1, 10))
	workWeek := applicationtest.ViewBetween(f.account, utc(1, 7), utc(1, 12))
	month := applicationtest.ViewBetween(f.account, utc(1, 1), utc(2, 1))
	ctx := context.Background()
	for _, view := range []domaincalendar.ViewReference{week, day, workWeek, month} {
		if _, err := f.workflow.SyncView(ctx, view); err != nil {
			t.Fatalf("SyncView() error = %v", err)
		}
	}
	f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	creation := applicationtest.Creation(week, "Staged under the week")
	if _, err := f.workflow.CreateEvent(ctx, creation); !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) {
		t.Fatalf("CreateEvent(week) error = %v, want ErrCreationOutcomeUnknown", err)
	}

	for name, view := range map[string]domaincalendar.ViewReference{"day": day, "work week": workWeek, "month": month} {
		snapshot, err := f.workflow.LoadCachedView(ctx, view)
		if err != nil {
			t.Fatalf("LoadCachedView(%s) error = %v", name, err)
		}
		pending, found := snapshot.PendingCreation.Get()
		if !found || pending.IsRejected() || pending.Creation().ID() != creation.ID() {
			t.Fatalf("%s did not show the saved week creation", name)
		}
		if _, err := f.workflow.CreateEvent(ctx, applicationtest.Creation(view, "Second from "+name)); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
			t.Fatalf("CreateEvent(%s) error = %v, want ErrCreationAlreadyPending", name, err)
		}
	}

	outcome, err := f.workflow.RecoverEventCreation(ctx, creation)
	if err != nil || outcome.Kind != appcalendar.CreationCached {
		t.Fatalf("RecoverEventCreation() = %v, %v; want the creation confirmed", outcome.Kind, err)
	}
	if f.provider.Count("CreateEvent") != 1 || f.provider.Count("RecoverEventCreation") != 1 {
		t.Fatalf("calls: create %d, recover %d; want one each",
			f.provider.Count("CreateEvent"), f.provider.Count("RecoverEventCreation"))
	}
	snapshot, err := f.workflow.LoadCachedView(ctx, month)
	if err != nil || len(snapshot.Events) != 1 || snapshot.PendingCreation.IsSome() {
		t.Fatalf("month after recovery = %d events, pending %v, %v", len(snapshot.Events), snapshot.PendingCreation.IsSome(), err)
	}
}
