package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

func utcMidnight(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// chooseRadio picks a segment of a switcher, which assistive technology reads
// as a radio button.
func (h *harness) chooseRadio(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RoleRadio, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

// switchTo picks a period and waits for it to sync.
func (h *harness) switchTo(label string, kind PeriodKind) {
	h.t.Helper()
	h.chooseRadio(label)
	if h.cal.Period().Kind() != kind {
		h.t.Fatalf("after choosing %q the period is %v", label, h.cal.Period().Kind())
	}
	h.waitSynced()
}

func (h *harness) requirePeriod(kind PeriodKind, start, end time.Time) {
	h.t.Helper()
	period := h.cal.Period()
	if period.Kind() != kind || !period.View().Range().Start().Equal(start) || !period.View().Range().End().Equal(end) {
		r := period.View().Range()
		h.t.Fatalf("period = %v %v..%v, want %v %v..%v", period.Kind(), r.Start(), r.End(), kind, start, end)
	}
}

func TestPeriodSwitcherShowsEachPeriodAroundTheAnchorAndCachesItSeparately(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.mustHave(ui.RoleRadioGroup, "Calendar period")
	h.requirePeriod(PeriodWeek, utcMidnight(2030, 1, 7), utcMidnight(2030, 1, 14))

	steps := []struct {
		label      string
		kind       PeriodKind
		start, end time.Time
	}{
		{"Day", PeriodDay, utcMidnight(2030, 1, 9), utcMidnight(2030, 1, 10)},
		{"Work week", PeriodWorkWeek, utcMidnight(2030, 1, 7), utcMidnight(2030, 1, 12)},
		{"Month", PeriodMonth, utcMidnight(2030, 1, 1), utcMidnight(2030, 2, 1)},
		{"Week", PeriodWeek, utcMidnight(2030, 1, 7), utcMidnight(2030, 1, 14)},
	}
	for _, step := range steps {
		h.switchTo(step.label, step.kind)
		h.requirePeriod(step.kind, step.start, step.end)
		if h.cal.anchor != date(2030, time.January, 9) {
			t.Fatalf("anchor after %q = %v, want the date kept", step.label, h.cal.anchor)
		}
		if _, ok := h.cache.State(h.cal.Period().View()); !ok {
			t.Fatalf("%q did not cache its own view", step.label)
		}
	}
	for _, step := range steps {
		if _, ok := h.cache.State(applicationtest.ViewBetween(h.cal.Period().View().AccountID(), step.start, step.end)); !ok {
			t.Fatalf("the %q view is not cached after switching away", step.label)
		}
	}
}

func TestToolbarCommandsAndTitlesNameThePeriod(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.mustHave(ui.RoleButton, "Previous week")
	h.mustHave(ui.RoleButton, "Next week")

	cases := []struct {
		label, previous, next, title string
	}{
		{"Day", "Previous day", "Next day", "Wednesday, January 9, 2030"},
		{"Work week", "Previous work week", "Next work week", "January 2030"},
		{"Month", "Previous month view", "Next month view", "January 2030"},
	}
	for _, tc := range cases {
		h.chooseRadio(tc.label)
		h.waitSynced()
		h.mustHave(ui.RoleButton, tc.previous)
		h.mustHave(ui.RoleButton, tc.next)
		if !h.tt.HasText(tc.title) {
			t.Fatalf("%s: title %q missing; texts=%q", tc.label, tc.title, h.tt.Texts())
		}
	}
	// The mini month keeps its own month buttons.
	h.mustHave(ui.RoleButton, "Previous month")
	h.mustHave(ui.RoleButton, "Next month")
}

func TestStepAndTodayMoveByThePeriodAndKeepTheLayout(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.SetLayout(LayoutAgenda)

	h.switchTo("Day", PeriodDay)
	h.click("Next day")
	h.requirePeriod(PeriodDay, utcMidnight(2030, 1, 10), utcMidnight(2030, 1, 11))
	h.waitSynced()
	h.click("Previous day")
	h.click("Previous day")
	h.requirePeriod(PeriodDay, utcMidnight(2030, 1, 8), utcMidnight(2030, 1, 9))
	h.waitSynced()
	h.click("Go to today")
	h.requirePeriod(PeriodDay, utcMidnight(2030, 1, 9), utcMidnight(2030, 1, 10))
	h.waitSynced()

	h.switchTo("Work week", PeriodWorkWeek)
	h.click("Next work week")
	h.requirePeriod(PeriodWorkWeek, utcMidnight(2030, 1, 14), utcMidnight(2030, 1, 19))
	h.waitSynced()
	if h.cal.showsToday() {
		t.Fatal("next work week does not show today")
	}

	h.switchTo("Month", PeriodMonth)
	h.click("Next month view")
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 2, 1), utcMidnight(2030, 3, 1))
	h.waitSynced()
	h.click("Go to today")
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 1, 1), utcMidnight(2030, 2, 1))
	h.waitSynced()
	if h.cal.Layout() != LayoutAgenda {
		t.Fatalf("layout = %v after switching periods, want the agenda kept", h.cal.Layout())
	}
	h.mustHaveSelectable(ui.RoleList, "Events this month")
}

func TestMonthStepClampsTheAnchorToTheShorterMonth(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.ShowDate(date(2030, time.January, 31))
	h.waitSynced()
	h.switchTo("Month", PeriodMonth)
	h.click("Next month view")
	if h.cal.anchor != date(2030, time.February, 28) {
		t.Fatalf("anchor = %v, want February 28", h.cal.anchor)
	}
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 2, 1), utcMidnight(2030, 3, 1))
}

func TestMiniMonthDayNamesItsRelationToTheShownPeriod(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.mustHave(ui.RoleButton, "Wednesday, January 9, 2030, today, in the shown week")

	h.switchTo("Day", PeriodDay)
	h.mustHave(ui.RoleButton, "Wednesday, January 9, 2030, today, the shown day")
	h.mustHave(ui.RoleButton, "Thursday, January 10, 2030")

	h.switchTo("Work week", PeriodWorkWeek)
	h.mustHave(ui.RoleButton, "Friday, January 11, 2030, in the shown work week")
	h.mustHave(ui.RoleButton, "Saturday, January 12, 2030")

	h.switchTo("Month", PeriodMonth)
	h.mustHave(ui.RoleButton, "Thursday, January 31, 2030, in the shown month")
	h.mustHave(ui.RoleButton, "Friday, February 1, 2030")
}

func TestMiniMonthDayShowsThePeriodOfTheShownKind(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.switchTo("Work week", PeriodWorkWeek)
	h.click("Next month")
	h.click("Monday, February 18, 2030")
	h.requirePeriod(PeriodWorkWeek, utcMidnight(2030, 2, 18), utcMidnight(2030, 2, 23))
	// A weekend day belongs to the work week just ended, and is the anchor.
	h.waitSynced()
	h.click("Saturday, February 23, 2030")
	h.requirePeriod(PeriodWorkWeek, utcMidnight(2030, 2, 18), utcMidnight(2030, 2, 23))
	if h.cal.anchor != date(2030, time.February, 23) {
		t.Fatalf("anchor = %v, want the Saturday kept", h.cal.anchor)
	}
	h.switchTo("Day", PeriodDay)
	h.requirePeriod(PeriodDay, utcMidnight(2030, 2, 23), utcMidnight(2030, 2, 24))
}

// On a weekend the work week just ended is the one that holds today, so Today
// is disabled there and moving by weeks and back lands on it.
func TestTodayOnAWeekendIsTheWorkWeekJustEnded(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	saturday := components.ClockAt(time.UTC, time.Date(2030, time.January, 12, 10, 0, 0, 0, time.UTC))
	v := NewView(Options{Account: h.account, Clock: &saturday, SkipInitialLoad: true})
	t.Cleanup(v.Close)
	v.SetPeriod(PeriodWorkWeek)

	if v.Period().Start() != date(2030, time.January, 7) || !v.showsToday() {
		t.Fatalf("work week on Saturday starts %v, showsToday %v", v.Period().Start(), v.showsToday())
	}
	v.ChangePeriod(1)
	if v.showsToday() || v.Period().Start() != date(2030, time.January, 14) {
		t.Fatalf("next work week starts %v, showsToday %v", v.Period().Start(), v.showsToday())
	}
	v.ShowToday()
	if !v.showsToday() || v.Period().Start() != date(2030, time.January, 7) {
		t.Fatalf("Today shows %v, showsToday %v", v.Period().Start(), v.showsToday())
	}
	v.SetPeriod(PeriodDay)
	if v.Period().Start() != date(2030, time.January, 12) || !v.showsToday() {
		t.Fatalf("day on Saturday = %v, showsToday %v", v.Period().Start(), v.showsToday())
	}
}

func TestSwitchingPeriodDropsSelectionAndOpenListsAndIgnoresStaleLoads(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("a", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	if !h.cal.selected.IsSome() {
		t.Fatal("the event was not selected")
	}
	h.cal.moreOpen(date(2030, time.January, 7)).Set(true)
	staleID := h.cal.requestID
	stale := appcalendar.Snapshot{Events: []domaincalendar.Occurrence{h.event("old", "Stale week event", 10*time.Hour)}}

	h.chooseRadio("Month")
	if h.cal.selected.IsSome() || h.cal.moreOpen(date(2030, time.January, 7)).Peek() || len(h.cal.events) != 0 {
		t.Fatal("switching period kept the selection, an open list or the old events")
	}
	// The week's load finishing late must not fill the month.
	h.cal.finishRefresh(staleID, stale, nil, nil)
	if len(h.cal.events) != 0 || h.cal.status == statusUpToDate && h.tt.HasText("Stale week event") {
		t.Fatalf("a stale week load put %d events in the month", len(h.cal.events))
	}
	h.waitSynced()
	if h.tt.HasText("Stale week event") {
		t.Fatal("the stale event is shown")
	}
}

// The rebuild command and the explanation of a rejected sync position name the
// period they belong to.
func TestRebuildNamesTheShownPeriod(t *testing.T) {
	for _, tc := range []struct{ label, noun string }{
		{"Day", "day"}, {"Work week", "work week"}, {"Week", "week"}, {"Month", "month"},
	} {
		t.Run(tc.noun, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.waitSynced()
			h.chooseRadio(tc.label)
			h.waitSynced()
			h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrDeltaCursorRejected}}
			h.clickButton("Sync")
			h.waitFor("rejection", func() bool { return h.cal.status == statusFailed })
			h.mustHave(ui.RoleAlert, "The calendar server rejected this "+tc.noun+"'s saved sync position. Rebuild the "+tc.noun+" to download it again.")
			h.mustHave(ui.RoleButton, "Rebuild this "+tc.noun)
			h.provider.Deltas = nil
			h.clickButton("Rebuild this " + tc.noun)
			h.waitSynced()
		})
	}
}

func TestWriteReadinessMessageNamesTheShownPeriod(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.chooseRadio("Month")
	h.waitSynced()
	h.change(func() { h.cal.writeReadiness = appshared.CalendarViewSyncRequired })
	h.tt.Frame()
	if !h.tt.HasText("Sync this calendar month before creating, editing, or deleting appointments.") {
		t.Fatalf("texts = %q", h.tt.Texts())
	}
}

// A view without a workflow shows what switching period leaves behind, since
// nothing loads over it.
func viewAt(t *testing.T, h *harness, now time.Time) *View {
	t.Helper()
	clock := components.ClockAt(time.UTC, now)
	v := NewView(Options{Account: h.account, Clock: &clock, SkipInitialLoad: true})
	t.Cleanup(v.Close)
	return v
}

func TestSwitchingPeriodResetsWhatBelongedToTheOldOne(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	v := viewAt(t, h, time.Date(2030, time.January, 2, 10, 0, 0, 0, time.UTC))
	cancelled := false
	v.refreshCancel = func() { cancelled = true }
	requestID := v.requestID
	v.events = []domaincalendar.Occurrence{{}}
	v.status = statusUpToDate
	v.lastSync = time.Unix(1, 0)
	v.hoursOpened = true
	v.selected = domainshared.Some(agendaKey{})
	v.writeReadiness = appshared.CalendarWriteReady
	v.miniMonth = date(2000, time.January, 1)
	v.moreOpen(date(2030, time.January, 2)).Set(true)

	v.SetPeriod(PeriodWorkWeek)

	switch {
	case !cancelled || v.refreshCancel != nil:
		t.Error("the running refresh was not cancelled")
	case v.requestID == requestID:
		t.Error("an answer to the old period's request would still apply")
	case v.events != nil || !v.lastSync.IsZero() || v.status != statusIdle:
		t.Errorf("events %v, lastSync %v, status %v", v.events, v.lastSync, v.status)
	case v.hoursOpened:
		t.Error("the hours scroll was not reset")
	case v.selected.IsSome() || v.moreOpen(date(2030, time.January, 2)).Peek():
		t.Error("the selection or an open list stayed")
	case v.writeReadiness != appshared.CalendarViewSyncRequired:
		t.Errorf("writeReadiness = %v", v.writeReadiness)
	case v.miniMonth != date(2030, time.January, 1):
		// The work week of Monday Dec 31 is mostly in January.
		t.Errorf("miniMonth = %v, want the week's mostly-covered month", v.miniMonth)
	}
}

func TestNewEventOnAWeekendOfAWorkWeekStartsOnItsFirstDay(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	v := viewAt(t, h, time.Date(2030, time.January, 12, 10, 0, 0, 0, time.UTC))
	v.SetPeriod(PeriodWorkWeek)
	if got, want := v.newEventDay(), date(2030, time.January, 7); got != want {
		t.Fatalf("new event day = %v, want %v: the anchor lies outside the period", got, want)
	}
}

// A period that cannot be represented leaves the shown one, and the switcher
// shows the shown one rather than the choice that failed.
func TestSetPeriodThatCannotBeShownKeepsTheSwitcherOnTheShownPeriod(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	v := viewAt(t, h, time.Date(2030, time.January, 2, 10, 0, 0, 0, time.UTC))
	shown := v.Period()
	v.anchor = components.Date{Year: 2030, Month: time.January, Day: 40} // names no day, so no day view exists
	v.periodChoice.Set(int(PeriodDay))

	v.SetPeriod(PeriodDay)

	if v.Period() != shown {
		t.Fatalf("the period changed to %v", v.Period().Start())
	}
	if v.periodChoice.Peek() != int(shown.Kind()) {
		t.Fatalf("the switcher shows %d, the period is %v", v.periodChoice.Peek(), shown.Kind())
	}
}
