package calendar

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// failingCalendar makes the sync of one secondary calendar fail with err.
func failingCalendar(id string, err error) func(*harness) {
	return func(h *harness) {
		good := h.provider.DeltaFn
		h.provider.DeltaFn = func(view domaincalendar.ViewReference, link domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
			if calendarID, secondary := view.CalendarID().Get(); secondary && calendarID.Value() == id {
				return appcalendar.DeltaResponse{}, err
			}
			return good(view, link)
		}
	}
}

// deltaCount is the number of delta calls the provider has seen for a calendar.
func (h *harness) deltaCount(id string) int {
	count := 0
	for _, view := range h.provider.DeltaViews {
		if calendarID, secondary := view.CalendarID().Get(); secondary && calendarID.Value() == id {
			count++
		}
	}
	return count
}

func (h *harness) waitIdle() {
	h.t.Helper()
	h.waitFor("the load to end", func() bool { return !h.cal.status.active() })
}

func TestOneListedCalendarKeepsPlainEventLabels(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.Calendars = []domaincalendar.Calendar{applicationtest.Must(domaincalendar.NewCalendar(domaincalendar.CalendarInput{
			AccountID: h.view.AccountID(), ID: mustCalendarID(h.t, mainCalendarID), Name: "Calendar",
			Color: domaincalendar.CalendarColorLightBlue, IsPrimary: true, CanEdit: true, Visible: true,
		}))}
		h.cache.SeedCalendars(h.provider.Calendars...)
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.mustHave(ui.RoleCheckBox, "Show Calendar, your calendar")
	h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	texts := func() int {
		count := 0
		for _, text := range h.tt.Texts() {
			if text == "Calendar" {
				count++
			}
		}
		return count
	}
	before := texts()
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	if after := texts(); after != before {
		t.Fatalf("the details of an only calendar's event name the calendar (%d texts, was %d)", after, before)
	}
}

func TestTwoListedCalendarsNameTheirEvents(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedCalendars(nil, map[string][]domaincalendar.Occurrence{
			"":             {h.event("standup", "Synthetic standup", 9*time.Hour)},
			teamCalendarID: {h.event("release", "Synthetic release", 33*time.Hour)},
		})
		h.provider.Calendars = h.provider.Calendars[:2]
		h.cache.SeedCalendars(h.provider.Calendars...)
	})
	h.waitSynced()
	h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup, Calendar")
	h.mustHave(ui.RoleButton, "Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
}

func TestCalendarSyncReportsAreNotedForTheCurrentRequestOnly(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	rejected := appcalendar.SyncReport{SecondaryFailures: map[domaincalendar.CalendarID]error{mustCalendarID(t, teamCalendarID): appshared.ErrDeltaCursorRejected}}

	h.cal.noteCalendarSync(h.cal.requestID+1, rejected)
	if h.cal.calendarWarn || h.cal.cursorRejected {
		t.Fatal("a report of a request the view no longer waits for was applied")
	}
	h.cal.noteCalendarSync(h.cal.requestID, rejected)
	if !h.cal.calendarWarn || !h.cal.cursorRejected {
		t.Fatalf("a rejected secondary cursor: warn=%t rejected=%t", h.cal.calendarWarn, h.cal.cursorRejected)
	}
	h.cal.noteCalendarSync(h.cal.requestID, appcalendar.SyncReport{})
	if h.cal.calendarWarn || h.cal.cursorRejected {
		t.Fatalf("a clean report kept the warning: warn=%t rejected=%t", h.cal.calendarWarn, h.cal.cursorRejected)
	}
	h.cal.noteCalendarSync(h.cal.requestID, appcalendar.SyncReport{CalendarListErr: appshared.ErrDeltaCursorRejected})
	if !h.cal.calendarWarn || !h.cal.cursorRejected {
		t.Fatalf("a rejected calendar list cursor: warn=%t rejected=%t", h.cal.calendarWarn, h.cal.cursorRejected)
	}
	h.cal.noteCalendarSync(h.cal.requestID, appcalendar.SyncReport{CalendarListErr: errors.New("synthetic list failure")})
	if !h.cal.calendarWarn || h.cal.cursorRejected {
		t.Fatalf("a plain list failure: warn=%t rejected=%t, want a warning without a rebuild", h.cal.calendarWarn, h.cal.cursorRejected)
	}
}

func TestACheckboxChangeWhileLoadingIsRevertedAndNotStored(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	id := mustCalendarID(t, teamCalendarID)
	h.change(func() { h.cal.status = statusSyncing })
	h.cal.calendarBox(id).Set(false) // The check box toggled before it called back.
	h.cal.SetCalendarVisible(id, false)
	if !h.cal.calendarBox(id).Peek() {
		t.Fatal("the flag of a change dropped while loading was not restored")
	}
	h.change(func() { h.cal.status = statusUpToDate })
	calendars, err := h.cache.ListCalendars(h.cal.ctx, h.view.AccountID())
	if err != nil {
		t.Fatal(err)
	}
	for _, calendar := range calendars {
		if calendar.ID() == id && !calendar.Visible() {
			t.Fatal("a change dropped while loading was stored")
		}
	}
}

func TestCheckboxesAreDisabledWhileLoading(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	if h.mustHave(ui.RoleCheckBox, "Show Team Releases").Disabled {
		t.Fatal("a check box is disabled although nothing loads")
	}
	h.change(func() { h.cal.status = statusSyncing })
	if !h.mustHave(ui.RoleCheckBox, "Show Team Releases").Disabled {
		t.Fatal("a check box is enabled while the view loads")
	}
}

func TestShowingACalendarSyncsOnlyWhatNeedsIt(t *testing.T) {
	t.Run("hiding a calendar that has not synced does not sync it", func(t *testing.T) {
		h := newMultiCalendarHarness(t, nil)
		h.waitSynced()
		before := h.deltaCount(teamCalendarID)
		delete(h.cal.syncedCalendars, mustCalendarID(t, teamCalendarID))
		h.clickCheckbox("Show Team Releases")
		h.waitIdle()
		if got := h.deltaCount(teamCalendarID); got != before {
			t.Fatalf("hiding synced the calendar: %d delta calls, was %d", got, before)
		}
	})
	t.Run("the primary calendar is never synced as a secondary", func(t *testing.T) {
		h := newMultiCalendarHarness(t, nil)
		h.waitSynced()
		h.clickCheckbox("Show Calendar, your calendar")
		h.waitIdle()
		h.clickCheckbox("Show Calendar, your calendar")
		h.waitIdle()
		if got := h.deltaCount(mainCalendarID); got != 0 {
			t.Fatalf("the primary calendar was synced as a secondary %d times", got)
		}
	})
	t.Run("a calendar that has synced shows again without a sync", func(t *testing.T) {
		h := newMultiCalendarHarness(t, nil)
		h.waitSynced()
		before := h.deltaCount(teamCalendarID)
		h.clickCheckbox("Show Team Releases")
		h.waitIdle()
		h.clickCheckbox("Show Team Releases")
		h.waitIdle()
		if got := h.deltaCount(teamCalendarID); got != before {
			t.Fatalf("showing a synced calendar synced it again: %d delta calls, was %d", got, before)
		}
	})
}

func TestShowingACalendarReportsItsSyncFailure(t *testing.T) {
	hidden := map[string]bool{teamCalendarID: false}
	show := func(t *testing.T, failure error) *harness {
		t.Helper()
		h := newMultiCalendarHarness(t, hidden, failingCalendar(teamCalendarID, failure))
		h.waitSynced()
		h.clickCheckbox("Show Team Releases")
		h.waitIdle()
		return h
	}
	t.Run("a sign-in failure fails the load", func(t *testing.T) {
		h := show(t, appshared.ErrSignInRequired)
		if h.cal.status != statusFailed || !errors.Is(h.cal.statusErr, appshared.ErrSignInRequired) {
			t.Fatalf("status = %v, %v; want a failed load asking for a sign-in", h.cal.status, h.cal.statusErr)
		}
	})
	t.Run("a cancellation fails the load", func(t *testing.T) {
		h := show(t, context.Canceled)
		if h.cal.status != statusFailed || !errors.Is(h.cal.statusErr, context.Canceled) {
			t.Fatalf("status = %v, %v; want a failed load", h.cal.status, h.cal.statusErr)
		}
	})
	t.Run("another failure only warns", func(t *testing.T) {
		h := show(t, errors.New("synthetic secondary failure"))
		if h.cal.status != statusUpToDate || !h.cal.calendarWarn || !h.tt.HasText(calendarsNotRefreshedMessage) {
			t.Fatalf("status = %v, warn = %t; want an up-to-date view with a warning", h.cal.status, h.cal.calendarWarn)
		}
	})
}

func TestTheSyncWarningNeedsAWarningAndAFinishedLoad(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	if h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Fatal("a notice without a failure")
	}
	h.change(func() { h.cal.calendarWarn = true })
	if !h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Fatal("a failure without a notice")
	}
	h.change(func() { h.cal.status = statusSyncing })
	if h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Fatal("a notice while the view loads")
	}
}

func TestEventKeysTellCalendarsApart(t *testing.T) {
	date := components.DateOf(time.Date(2019, time.January, 7, 0, 0, 0, 0, time.UTC))
	id := applicationtest.Must(domainshared.NewEventID("same"))
	primary := eventKey(agendaKey{date: date, eventID: id})
	team := eventKey(agendaKey{date: date, calendarID: teamCalendarID, eventID: id})
	other := eventKey(agendaKey{date: date, calendarID: holidaysCalendarID, eventID: id})
	if primary == team || team == other || primary == other {
		t.Fatalf("keys collide: %q %q %q", primary, team, other)
	}
}

func TestSecondaryInvitationsCannotBeAnswered(t *testing.T) {
	organizer := domaincalendar.NewParticipant(
		applicationtest.Must(domainmail.ParseRecipient("organizer@example.test")), domainshared.Some("Synthetic Organizer"))
	invite := func(p *domaincalendar.OccurrencePatch) {
		p.SetIsOrganizer(domainshared.Some(false))
		p.SetOrganizer(domainshared.Some(organizer))
		p.SetMyResponse(domainshared.Some(domaincalendar.ResponseNotResponded))
	}
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedCalendars(nil, map[string][]domaincalendar.Occurrence{})
		h.provider.DeltaFn = func(domaincalendar.ViewReference, domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
			event := h.event("invite", "Synthetic invitation", 9*time.Hour)
			start, end, _ := event.Time().Timed()
			var timePatch domaincalendar.OccurrenceTimePatch
			timePatch.SetStart(start)
			timePatch.SetEnd(end)
			timePatch.SetIsAllDay(false)
			var patch domaincalendar.OccurrencePatch
			patch.SetSubject(event.Subject())
			patch.SetTime(timePatch)
			invite(&patch)
			delta := domaincalendar.NewDeltaPage([]domaincalendar.DeltaChange{domaincalendar.NewUpsertChange(event.ID(), patch)},
				domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/calendar/delta")))
			return appcalendar.NewDeltaPageResponse(delta, 64), nil
		}
	})
	h.waitSynced()
	primaryInvites, secondaryInvites := 0, 0
	for _, event := range h.cal.events {
		if !event.CanRespond() {
			continue
		}
		if event.Reference().IsPrimaryCalendar() {
			primaryInvites++
			if !h.cal.canRespond(event) {
				t.Error("an invitation of the primary calendar cannot be answered")
			}
			continue
		}
		secondaryInvites++
		if h.cal.canRespond(event) {
			t.Error("an invitation of a secondary calendar can be answered")
		}
	}
	if primaryInvites == 0 || secondaryInvites == 0 {
		t.Fatalf("saw %d primary and %d secondary invitations, want both", primaryInvites, secondaryInvites)
	}
}

func TestEventTextUsesTheCalendarsTextColors(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	p := theme.Light()
	colors := p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex())
	for _, event := range h.cal.periodAgenda().events {
		if event.key.eventID.Value() != "event-release" {
			continue
		}
		selected := false
		look := eventLook{
			selected: func() bool { return selected },
			colors:   func() theme.CalendarColors { return h.cal.colorsOf(event, p) },
		}
		if got := look.textColor(); got != colors.Text {
			t.Errorf("unselected text = %v, want %v", got, colors.Text)
		}
		selected = true
		if got := look.textColor(); got != colors.SelectedText {
			t.Errorf("selected text = %v, want %v", got, colors.SelectedText)
		}
		return
	}
	t.Fatal("no release event")
}

func TestShowingAnUnsyncedCalendarKeepsItsCheckboxCheckedWhileItSyncs(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h := newMultiCalendarHarness(t, map[string]bool{teamCalendarID: false}, func(h *harness) {
		good := h.provider.DeltaFn
		h.provider.DeltaFn = func(view domaincalendar.ViewReference, link domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
			if id, secondary := view.CalendarID().Get(); secondary && id.Value() == teamCalendarID {
				once.Do(func() { close(started) })
				<-release
			}
			return good(view, link)
		}
	})
	t.Cleanup(func() { close(release) })
	h.waitSynced()

	h.clickCheckbox("Show Team Releases")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the team calendar's sync never started")
	}
	h.waitFor("the cached view while the sync runs", func() bool { return h.cal.status == statusSyncing })
	if !h.mustHave(ui.RoleCheckBox, "Show Team Releases").Checked {
		t.Fatal("the check box fell back to unchecked while the calendar syncs")
	}
	for range 5 {
		h.tt.Frame()
		if !h.mustHave(ui.RoleCheckBox, "Show Team Releases").Checked {
			t.Fatal("the check box flickered back to unchecked while the calendar syncs")
		}
	}

	release <- struct{}{}
	h.waitFor("team events after showing", func() bool {
		return h.cal.status == statusUpToDate && h.tt.HasText("Synthetic release")
	})
	if !h.mustHave(ui.RoleCheckBox, "Show Team Releases").Checked {
		t.Fatal("the check box is unchecked after the sync")
	}
}

func TestTogglingASyncedCalendarKeepsAnotherCalendarsSyncWarning(t *testing.T) {
	h := newMultiCalendarHarness(t, nil, failingCalendar(holidaysCalendarID, appshared.ErrDeltaCursorRejected))
	h.waitSynced()
	h.waitFor("sync warning", func() bool { return h.tt.HasText(calendarsNotRefreshedMessage) })

	h.clickCheckbox("Show Team Releases")
	h.waitIdle()
	if h.tt.HasText("Synthetic release") {
		t.Fatal("the team calendar is still shown")
	}
	if !h.cal.calendarWarn || !h.cal.cursorRejected || !h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Fatalf("toggling a synced calendar dropped the other calendar's warning: warn=%t rejected=%t", h.cal.calendarWarn, h.cal.cursorRejected)
	}
	h.mustHave(ui.RoleButton, "Rebuild this week")
}

func TestSwitchingPeriodsClearsTheSyncWarningsEvenWhenTheNewPeriodFailsToLoad(t *testing.T) {
	h := newMultiCalendarHarness(t, nil, failingCalendar(holidaysCalendarID, appshared.ErrDeltaCursorRejected))
	h.waitSynced()
	h.waitFor("sync warning", func() bool { return h.tt.HasText(calendarsNotRefreshedMessage) })
	if !h.cal.cursorRejected {
		t.Fatal("a rejected cursor was not noted")
	}

	h.cache.Fail("ListEvents", errors.New("synthetic cache failure"))
	h.cal.ChangePeriod(1)
	h.waitFor("the new period's failed load", func() bool { return h.cal.status == statusFailed })
	if h.cal.calendarWarn || h.cal.cursorRejected {
		t.Fatalf("the previous period's warnings stayed: warn=%t rejected=%t", h.cal.calendarWarn, h.cal.cursorRejected)
	}
	if h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Fatal("the previous period's sync warning is still shown")
	}
}
