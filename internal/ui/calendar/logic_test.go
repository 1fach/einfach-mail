package calendar

import (
	"fmt"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

func date(year int, month time.Month, day int) components.Date {
	return components.Date{Year: year, Month: month, Day: day}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("zone %s unavailable: %v", name, err)
	}
	return zone
}

func TestWeekBoundsFollowMondayAcrossDST(t *testing.T) {
	zone := mustZone(t, "America/New_York")
	account := applicationtest.AccountID("calendar")
	week := periodForZone(PeriodWeek, account, date(2030, time.March, 10), zone, time.Monday)

	if week.Start() != date(2030, time.March, 4) {
		t.Fatalf("Start() = %v, want 2030-03-04", week.Start())
	}
	r := week.View().Range()
	if got, want := r.End().Sub(r.Start()), 7*24*time.Hour-time.Hour; got != want {
		t.Fatalf("week length = %v, want %v", got, want)
	}
	if r.StartDate().Day() != 4 || r.EndDateExclusive().Day() != 11 {
		t.Fatalf("dates = %v..%v", r.StartDate(), r.EndDateExclusive())
	}
	if week.ZoneLabel() != "America/New_York" || week.IsUTCFallback() {
		t.Fatalf("zone label = %q fallback = %v", week.ZoneLabel(), week.IsUTCFallback())
	}
}

func TestWeekRejectsADayThatIsNotItsFirstWeekdayAndKeepsAccount(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	week := periodForZone(PeriodWeek, account, date(2030, time.January, 9), time.UTC, time.Monday)
	if week.Start() != date(2030, time.January, 7) {
		t.Fatalf("Start() = %v", week.Start())
	}
	if !week.View().Equal(applicationtest.View(account)) {
		t.Fatal("UTC week view differs from the synthetic fixture week")
	}
	if _, ok := week.WithStart(date(2030, time.January, 8)); ok {
		t.Fatal("WithStart accepted a Tuesday")
	}
	next, ok := week.WithStart(date(2030, time.January, 14))
	if !ok || next.View().AccountID() != account {
		t.Fatalf("next week ok=%v account preserved=%v", ok, next.View().AccountID() == account)
	}
}

func TestUnnamedZoneFallsBackToUTC(t *testing.T) {
	week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(2030, time.January, 9), time.FixedZone("", 3600), time.Monday)
	if !week.IsUTCFallback() || week.ZoneLabel() != utcZoneLabel || week.Zone() != time.UTC {
		t.Fatalf("fallback = %v label = %q", week.IsUTCFallback(), week.ZoneLabel())
	}
}

func TestMonthGridAndMonthOfWeek(t *testing.T) {
	grid := monthGridOf(date(2030, time.January, 17), time.Monday)
	if grid.monthStart != date(2030, time.January, 1) {
		t.Fatalf("monthStart = %v", grid.monthStart)
	}
	if grid.weeks[0][0] != date(2029, time.December, 31) || grid.weeks[5][6] != date(2030, time.February, 10) {
		t.Fatalf("grid bounds = %v..%v", grid.weeks[0][0], grid.weeks[5][6])
	}
	if grid.inMonth(date(2029, time.December, 31)) || !grid.inMonth(date(2030, time.January, 31)) {
		t.Fatal("inMonth misclassifies padding days")
	}
	for _, tc := range []struct{ week, want components.Date }{
		{date(2029, time.December, 31), date(2030, time.January, 1)},
		{date(2030, time.January, 28), date(2030, time.January, 1)},
	} {
		if got := monthOfWeek(tc.week); got != tc.want {
			t.Errorf("monthOfWeek(%v) = %v, want %v", tc.week, got, tc.want)
		}
	}
	if got := addMonths(date(2030, time.January, 31), 1); got != date(2030, time.February, 1) {
		t.Fatalf("addMonths = %v", got)
	}
}

func TestLanesShareWidthWithinOverlappingClusters(t *testing.T) {
	spans := []eventSpan{
		{startMinute: 9 * 60, endMinute: 10 * 60},
		{startMinute: 9*60 + 30, endMinute: 11 * 60},
		{startMinute: 10 * 60, endMinute: 10*60 + 30},
		{startMinute: 12 * 60, endMinute: 12*60 + 5},
		{allDay: true},
	}
	got := placeDay(spans)
	want := []placement{
		{top: 540, height: 60, lane: 0, lanes: 2},
		{top: 570, height: 90, lane: 1, lanes: 2},
		{top: 600, height: 30, lane: 0, lanes: 2},
		{top: 720, height: minDrawnMinutes, lane: 0, lanes: 1},
		{allDay: true, allDayRow: 0},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("placement %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	late := placeDay([]eventSpan{{startMinute: minutesPerDay - 5, endMinute: minutesPerDay}})
	if late[0].top != minutesPerDay-minDrawnMinutes {
		t.Fatalf("late event top = %d", late[0].top)
	}
}

func TestAgendaOrdersDaysAndLabelsEventsCrossingMidnight(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	week := periodForZone(PeriodWeek, account, date(2030, time.January, 7), time.UTC, time.Monday)
	view := week.View()
	start := view.Range().Start()
	late := applicationtest.Occurrence(view, "late", "Late", start.Add(23*time.Hour), start.Add(25*time.Hour))
	early := applicationtest.Occurrence(view, "early", "Early", start.Add(8*time.Hour), start.Add(9*time.Hour))
	agenda := buildPeriodAgenda([]domaincalendar.Occurrence{late, early}, week, date(2030, time.January, 7), 24)

	monday := agenda.dayEvents(agenda.days[0])
	if len(monday) != 2 || monday[0].event.ID() != early.ID() {
		t.Fatalf("Monday events = %d, first = %v", len(monday), monday[0].event.ID())
	}
	if monday[1].timeLabel != "23:00 · continues" {
		t.Fatalf("Monday late label = %q", monday[1].timeLabel)
	}
	tuesday := agenda.dayEvents(agenda.days[1])
	if len(tuesday) != 1 || tuesday[0].timeLabel != "Until 01:00" || tuesday[0].span.startMinute != 0 {
		t.Fatalf("Tuesday = %+v", tuesday)
	}
	if !agenda.days[0].isToday || agenda.days[1].isToday {
		t.Fatal("today flag misplaced")
	}
	// Tuesday's continuation starts at midnight, so the hours open there.
	if agenda.time.openingMinute() != 0 {
		t.Fatalf("openingMinute = %d", agenda.time.openingMinute())
	}
	if agenda.positionOf(tuesday[0].key) != 2 {
		t.Fatalf("positionOf = %d", agenda.positionOf(tuesday[0].key))
	}
}

func TestResolveLocalRefusesSkippedAndRepeatedMinutes(t *testing.T) {
	zone := mustZone(t, "America/New_York")
	wall := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2030, month, day, hour, minute, 0, 0, time.UTC)
	}
	if _, ok := resolveLocal(wall(time.March, 10, 2, 30), zone); ok {
		t.Fatal("accepted a skipped minute")
	}
	if _, ok := resolveLocal(wall(time.November, 3, 1, 30), zone); ok {
		t.Fatal("accepted a repeated minute")
	}
	got, ok := resolveLocal(wall(time.January, 7, 9, 0), zone)
	if !ok || !got.Equal(time.Date(2030, time.January, 7, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("resolveLocal = %v, %v", got, ok)
	}
}

func TestBuildCreationValidatesTheDraft(t *testing.T) {
	week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(2030, time.January, 7), time.UTC, time.Monday)
	c := newCreateComposer(week, week.Start(), domaincalendar.PendingEventCreation{}, false, "New")
	if _, err := c.buildCreation(week, nil); err != draftMissingSubject {
		t.Fatalf("empty subject = %v", err)
	}
	c.subject = "  Planning  "
	c.end = c.start
	if _, err := c.buildCreation(week, nil); err != draftInvalidTime {
		t.Fatalf("empty range = %v", err)
	}
	c.start = c.start.AddDate(0, 0, 7)
	c.end = c.start.Add(time.Hour)
	if _, err := c.buildCreation(week, nil); err != draftOutsideShownPeriod {
		t.Fatalf("next week = %v", err)
	}
	c.start, c.end = c.start.AddDate(0, 0, -7), c.end.AddDate(0, 0, -7)
	creation, err := c.buildCreation(week, nil)
	if err != draftOK || creation.Draft().Subject() != "Planning" || creation.Draft().TimeZone().Value() != "UTC" {
		t.Fatalf("creation err = %v", err)
	}
}

func TestBuildUpdateKeepsUnchangedInstantsAndDetectsNoChanges(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	view := applicationtest.View(account)
	start := view.Range().Start().Add(10*time.Hour + 17*time.Second)
	event := applicationtest.Occurrence(view, "e", "Synthetic", start, start.Add(time.Hour))
	c := newEditComposer("Edit")
	c.loadEvent(applicationtest.Versioned(event), time.UTC)
	if c.phase != phaseEditing {
		t.Fatalf("phase = %v", c.phase)
	}
	if _, err := c.buildUpdate(time.UTC); err != draftNoChanges {
		t.Fatalf("unchanged = %v", err)
	}
	c.subject = "Renamed"
	update, err := c.buildUpdate(time.UTC)
	if err != draftOK {
		t.Fatalf("renamed = %v", err)
	}
	if got, _, _ := update.Draft().Time().Timed(); !got.Equal(start) {
		t.Fatalf("start = %v, want the exact original %v", got, start)
	}
}

func TestComposerGatesAndTerminalFailures(t *testing.T) {
	caps := domainaccount.FullCalendarCapabilities()
	c := newEditComposer("Edit")
	c.phase, c.err = phaseUpdateFailed, appshared.ErrServiceUnavailable
	if !c.editReady() || !c.canSubmit(caps) {
		t.Fatal("a definite failure should allow another attempt")
	}
	c.err = fmt.Errorf("update event: %w", appcalendar.ErrEventChanged)
	if c.editReady() || c.showFields(caps) || c.canDelete(caps) {
		t.Fatal("a changed event must not be written again")
	}
	c.phase = phaseSubmitting
	if !c.writeInFlight() {
		t.Fatal("submitting is a write in flight")
	}
	if c.canSubmit(domainaccount.ViewOnlyCalendarCapabilities()) {
		t.Fatal("view-only accounts cannot submit edits")
	}
}
