package calendar_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func calID(t *testing.T, value string) domaincalendar.CalendarID {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewCalendarID(value))
}

func (f *calendarFixture) calendar(t *testing.T, id string, primary, visible bool) domaincalendar.Calendar {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewCalendar(domaincalendar.CalendarInput{
		AccountID: f.account, ID: calID(t, id), Name: "Synthetic " + id,
		IsPrimary: primary, CanEdit: !primary, Visible: visible,
	}))
}

// withCalendars scripts discovery: primary plus the named secondaries, and a
// DeltaFn that completes every view with one event named after its calendar.
func (f *calendarFixture) withCalendars(t *testing.T, secondary ...string) {
	t.Helper()
	list := []domaincalendar.Calendar{f.calendar(t, "primary", true, true)}
	for _, id := range secondary {
		list = append(list, f.calendar(t, id, false, true))
	}
	f.provider.Calendars = list
	f.provider.DeltaFn = func(view domaincalendar.ViewReference, _ domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
		name := "primary"
		if id, ok := view.CalendarID().Get(); ok {
			name = id.Value()
		}
		step := page("done-"+name, true, 10, upsert(t, view, name))
		return step.Response, nil
	}
}

func snapshotEventIDs(snapshot appcalendar.Snapshot) []string {
	var ids []string
	for _, event := range snapshot.Events {
		ids = append(ids, event.ID().Value())
	}
	return ids
}

func TestSyncViewDiscoversCalendarsAndSyncsVisibleSecondariesOnly(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team", "holidays")
	ctx := context.Background()
	if err := f.cache.ReplaceCalendars(ctx, f.account, f.provider.Calendars); err != nil {
		t.Fatal(err)
	}
	if err := f.workflow.SetCalendarVisible(ctx, calID(t, "holidays"), false); err != nil {
		t.Fatal(err)
	}
	f.provider.DeltaViews = nil
	report, err := f.workflow.SyncView(ctx, f.view)
	if err != nil || report.CalendarListErr != nil || len(report.SecondaryFailures) != 0 || report.ResponseCount != 2 {
		t.Fatalf("SyncView() = %v, %v", report, err)
	}
	if len(f.provider.DeltaViews) != 2 || !f.provider.DeltaViews[0].IsPrimaryCalendar() ||
		f.provider.DeltaViews[1].CalendarID() != domainshared.Some(calID(t, "team")) {
		t.Fatalf("synced views = %v; want primary then team only", f.provider.DeltaViews)
	}
	snapshot, err := f.workflow.LoadCachedView(ctx, f.view)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(snapshotEventIDs(snapshot), ","); got != "event-primary,event-team" {
		t.Fatalf("events = %q; the hidden calendar must not contribute events", got)
	}
	if len(snapshot.Calendars) != 3 || !snapshot.Calendars[0].IsPrimary() {
		t.Fatalf("calendars = %d, primary first = %t", len(snapshot.Calendars), snapshot.Calendars[0].IsPrimary())
	}
	if !snapshot.SyncedCalendars[calID(t, "team")] || snapshot.SyncedCalendars[calID(t, "holidays")] {
		t.Fatalf("SyncedCalendars = %v; team synced, hidden holidays never synced", snapshot.SyncedCalendars)
	}
	if snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("WriteReadiness = %v; the primary view synced", snapshot.WriteReadiness)
	}
	redacttest.AssertHides(t, snapshot, "team", "holidays")
	redacttest.AssertHides(t, report, "team", "holidays")
}

func TestSyncViewKeepsPrimarySyncWhenDiscoveryFails(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncView(ctx, f.view); err != nil {
		t.Fatal(err)
	}
	listFailure := errors.New("synthetic discovery failure")
	f.provider.CalendarsErr = listFailure
	report, err := f.workflow.SyncView(ctx, f.view)
	if err != nil || !errors.Is(report.CalendarListErr, listFailure) {
		t.Fatalf("SyncView() = %v, %v; want success with CalendarListErr", report, err)
	}
	snapshot, _ := f.workflow.LoadCachedView(ctx, f.view)
	if len(snapshot.Calendars) != 2 {
		t.Fatalf("cached calendars = %d; a failed discovery must keep the cached list", len(snapshot.Calendars))
	}
	if report.ResponseCount != 2 {
		t.Fatalf("ResponseCount = %d; the primary and the cached visible secondary still sync", report.ResponseCount)
	}
}

func TestSyncViewRejectsInvalidDiscoveryWithoutReplacingTheCache(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncView(ctx, f.view); err != nil {
		t.Fatal(err)
	}
	f.provider.Calendars = []domaincalendar.Calendar{f.calendar(t, "x", true, true), f.calendar(t, "x", false, true)}
	report, err := f.workflow.SyncView(ctx, f.view)
	if err != nil || !errors.Is(report.CalendarListErr, domaincalendar.ErrDuplicateCalendarID) {
		t.Fatalf("SyncView() = %v, %v", report, err)
	}
	if got := f.cache.Count("ReplaceCalendars"); got != 1 {
		t.Fatalf("ReplaceCalendars calls = %d, want 1", got)
	}
}

func TestSyncViewIgnoresUnsupportedDiscoveryAndStopsOnSessionFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newCalendarFixture(t)
	report, err := f.workflow.SyncView(ctx, f.view)
	if err != nil || report.CalendarListErr != nil {
		t.Fatalf("unsupported discovery = %v, %v; want a plain success", report, err)
	}
	for _, stop := range []error{appshared.ErrSignInRequired, appshared.ErrAccountMismatch, context.Canceled, context.DeadlineExceeded} {
		f := newCalendarFixture(t)
		f.provider.CalendarsErr = stop
		if _, err := f.workflow.SyncView(ctx, f.view); !errors.Is(err, stop) {
			t.Fatalf("SyncView() with %v = %v", stop, err)
		}
		if f.provider.Count("CalendarDeltaPage") != 0 {
			t.Fatalf("%v: events synced after a stopping discovery failure", stop)
		}
		if f.recovery.CalendarWriteReadiness(f.view) == appshared.CalendarWriteReady {
			t.Fatalf("%v: view marked write-ready", stop)
		}
	}
}

func TestSyncViewHandlesDiscoveryStoreFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, stop := range []error{appshared.ErrSignInRequired, appshared.ErrAccountMismatch, context.Canceled, context.DeadlineExceeded} {
		f := newCalendarFixture(t)
		f.withCalendars(t, "team")
		f.cache.Fail("ReplaceCalendars", stop)
		if _, err := f.workflow.SyncView(ctx, f.view); !errors.Is(err, stop) {
			t.Fatalf("SyncView() with store failure %v = %v", stop, err)
		}
		if f.provider.Count("CalendarDeltaPage") != 0 {
			t.Fatalf("%v: events synced after a stopping store failure", stop)
		}
	}
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	storeFailure := errors.New("synthetic store failure")
	f.cache.Fail("ReplaceCalendars", storeFailure)
	report, err := f.workflow.SyncView(ctx, f.view)
	if err != nil || !errors.Is(report.CalendarListErr, storeFailure) {
		t.Fatalf("SyncView() = %v, %v; want success with CalendarListErr", report, err)
	}
}

func TestSyncViewRecordsSecondaryFailuresAndContinues(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "a", "b", "c")
	boom := errors.New("synthetic secondary failure")
	scripted := f.provider.DeltaFn
	f.provider.DeltaFn = func(view domaincalendar.ViewReference, link domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
		if id, ok := view.CalendarID().Get(); ok && id == calID(t, "b") {
			return appcalendar.DeltaResponse{}, boom
		}
		return scripted(view, link)
	}
	report, err := f.workflow.SyncView(context.Background(), f.view)
	if err != nil {
		t.Fatalf("SyncView() error = %v; a secondary failure must not fail the sync", err)
	}
	if len(report.SecondaryFailures) != 1 || !errors.Is(report.SecondaryFailures[calID(t, "b")], boom) {
		t.Fatalf("SecondaryFailures = %v", report.SecondaryFailures)
	}
	if report.ResponseCount != 3 {
		t.Fatalf("ResponseCount = %d, want primary + a + c", report.ResponseCount)
	}
	snapshot, _ := f.workflow.LoadCachedView(context.Background(), f.view)
	if snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatal("primary view must stay write-ready")
	}
	if got := strings.Join(snapshotEventIDs(snapshot), ","); got != "event-primary,event-a,event-c" {
		t.Fatalf("events = %q", got)
	}
}

func TestSyncViewStopsOnSecondarySessionFailures(t *testing.T) {
	t.Parallel()
	for _, stop := range []error{appshared.ErrSignInRequired, appshared.ErrAccountMismatch, context.Canceled, context.DeadlineExceeded} {
		f := newCalendarFixture(t)
		f.withCalendars(t, "a", "b")
		scripted := f.provider.DeltaFn
		f.provider.DeltaFn = func(view domaincalendar.ViewReference, link domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
			if id, ok := view.CalendarID().Get(); ok && id == calID(t, "a") {
				return appcalendar.DeltaResponse{}, stop
			}
			return scripted(view, link)
		}
		if _, err := f.workflow.SyncView(context.Background(), f.view); !errors.Is(err, stop) {
			t.Fatalf("SyncView() with %v = %v", stop, err)
		}
		if f.provider.Count("CalendarDeltaPage") != 2 {
			t.Fatalf("%v: delta pages = %d; calendar b must not sync after the stop", stop, f.provider.Count("CalendarDeltaPage"))
		}
	}
}

func TestRebuildViewRebuildsVisibleSecondaries(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncView(ctx, f.view); err != nil {
		t.Fatal(err)
	}
	if _, err := f.workflow.RebuildView(ctx, f.view); err != nil {
		t.Fatalf("RebuildView() = %v", err)
	}
	if got := f.cache.Count("BeginCalendarFullResync"); got != 2 {
		t.Fatalf("BeginCalendarFullResync calls = %d, want primary and team", got)
	}
}

func TestLoadCachedViewHidesPrimaryEventsWhenPrimaryIsHidden(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncView(ctx, f.view); err != nil {
		t.Fatal(err)
	}
	if err := f.workflow.SetCalendarVisible(ctx, calID(t, "primary"), false); err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.workflow.LoadCachedView(ctx, f.view)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(snapshotEventIDs(snapshot), ","); got != "event-team" {
		t.Fatalf("events = %q; hidden primary must not contribute events", got)
	}
	if _, err := f.workflow.LoadCachedView(ctx, f.view.ForCalendar(calID(t, "team"))); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("LoadCachedView(secondary) = %v", err)
	}
	if err := f.workflow.SetCalendarVisible(ctx, calID(t, "gone"), true); !errors.Is(err, appcalendar.ErrCalendarNotFound) {
		t.Fatalf("SetCalendarVisible(unknown) = %v", err)
	}
}

func TestLoadCachedViewOmitsCachedEventsOfAHiddenSecondaryUntilItIsShownAgain(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncView(ctx, f.view); err != nil {
		t.Fatal(err)
	}
	team := calID(t, "team")
	events := func() string {
		snapshot, err := f.workflow.LoadCachedView(ctx, f.view)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(snapshotEventIDs(snapshot), ",")
	}
	if got := events(); !strings.Contains(got, "event-team") || !strings.Contains(got, "event-primary") {
		t.Fatalf("events = %q; want the primary and the synced secondary", got)
	}
	if err := f.workflow.SetCalendarVisible(ctx, team, false); err != nil {
		t.Fatal(err)
	}
	if got := events(); got != "event-primary" {
		t.Fatalf("events = %q; a hidden secondary must not contribute its cached events", got)
	}
	if err := f.workflow.SetCalendarVisible(ctx, team, true); err != nil {
		t.Fatal(err)
	}
	if got := events(); !strings.Contains(got, "event-team") {
		t.Fatalf("events = %q; showing the secondary again must restore its cached events", got)
	}
}

func TestSyncCalendarViewSyncsOneSecondaryWithoutWriteReadiness(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.withCalendars(t, "team")
	ctx := context.Background()
	if _, err := f.workflow.SyncCalendarView(ctx, f.view); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("SyncCalendarView(primary) = %v", err)
	}
	if f.provider.Count("CalendarDeltaPage") != 0 {
		t.Fatal("primary view synced through SyncCalendarView")
	}
	if err := f.cache.ReplaceCalendars(ctx, f.account, f.provider.Calendars); err != nil {
		t.Fatal(err)
	}
	secondary := f.view.ForCalendar(calID(t, "team"))
	other := applicationtest.AccountID("other")
	if _, err := f.workflow.SyncCalendarView(ctx, applicationtest.View(other).ForCalendar(calID(t, "team"))); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SyncCalendarView(other account) = %v", err)
	}
	report, err := f.workflow.SyncCalendarView(ctx, secondary)
	if err != nil || report.ResponseCount != 1 {
		t.Fatalf("SyncCalendarView() = %v, %v", report, err)
	}
	if f.provider.Count("ListCalendars") != 0 || f.provider.Count("CalendarDeltaPage") != 1 {
		t.Fatalf("calls = %v; one secondary sync only", f.provider.Calls())
	}
	if f.recovery.CalendarWriteReadiness(f.view) == appshared.CalendarWriteReady {
		t.Fatal("a secondary sync made the primary view write-ready")
	}
	if state, _ := f.cache.State(secondary); !state.LastSynchronizedAt().IsSome() {
		t.Fatal("secondary state not stored")
	}
}

func TestSecondaryCalendarWritesFailClosedBeforeAnyEffect(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	ctx := context.Background()
	secondary := f.view.ForCalendar(calID(t, "team"))
	start := secondary.Range().Start().Add(10 * time.Hour)
	event := applicationtest.Occurrence(secondary, "e1", "Synthetic", start, start.Add(time.Hour))
	versioned := applicationtest.Versioned(event)
	creation := applicationtest.Creation(secondary, "Synthetic")
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(secondary, event.ID(), "Synthetic"))
	invitation := applicationtest.Invitation(secondary, event.ID(), false)
	response := applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		invitation, domaincalendar.MeetingResponseAccept, false, domaincalendar.ResponseComment{}))
	calls := map[string]func() error{
		"CreateEvent":          func() error { _, err := f.workflow.CreateEvent(ctx, creation); return err },
		"RecoverEventCreation": func() error { _, err := f.workflow.RecoverEventCreation(ctx, creation); return err },
		"DiscardRejected":      func() error { return f.workflow.DiscardRejectedEventCreation(ctx, creation) },
		"LoadVersionedEvent":   func() error { _, err := f.workflow.LoadVersionedEvent(ctx, event); return err },
		"UpdateEvent": func() error {
			_, err := f.workflow.UpdateEvent(ctx, applicationtest.Update(versioned, "x"))
			return err
		},
		"DeleteEvent": func() error { _, err := f.workflow.DeleteEvent(ctx, versioned); return err },
		"LoadVersionedSeriesMaster": func() error {
			_, err := f.workflow.LoadVersionedSeriesMaster(ctx, secondary, event.ID())
			return err
		},
		"UpdateSeriesMaster": func() error {
			_, err := f.workflow.UpdateSeriesMaster(ctx, applicationtest.SeriesMasterUpdate(master, "x"))
			return err
		},
		"DeleteSeriesMaster": func() error { _, err := f.workflow.DeleteSeriesMaster(ctx, master); return err },
		"LoadVersionedInvitation": func() error {
			_, err := f.workflow.LoadVersionedInvitation(ctx, applicationtest.InvitationOccurrence(secondary, "i1"), false)
			return err
		},
		"RespondToInvitation": func() error { _, err := f.workflow.RespondToInvitation(ctx, response); return err },
	}
	cacheBefore, providerBefore := len(f.cache.Calls()), len(f.provider.Calls())
	for name, call := range calls {
		if err := call(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s on a secondary calendar = %v, want ErrUnsupportedOperation", name, err)
		}
	}
	if got := len(f.cache.Calls()); got != cacheBefore {
		t.Errorf("cache calls grew by %d: %v", got-cacheBefore, f.cache.Calls()[cacheBefore:])
	}
	if got := len(f.provider.Calls()); got != providerBefore {
		t.Errorf("provider calls grew by %d: %v", got-providerBefore, f.provider.Calls()[providerBefore:])
	}
	if _, ok := f.cache.Pending(); ok {
		t.Error("a secondary write staged a creation marker")
	}
}
