package calendar

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

const (
	mainCalendarID     = "cal-main"
	teamCalendarID     = "cal-team"
	holidaysCalendarID = "cal-holidays"
)

func mustCalendarID(t *testing.T, id string) domaincalendar.CalendarID {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewCalendarID(id))
}

// seedCalendars lists a primary, an editable team and a read-only holiday
// calendar, and makes each calendar's sync return its own events.
func (h *harness) seedCalendars(visible map[string]bool, events map[string][]domaincalendar.Occurrence) {
	h.t.Helper()
	account := h.view.AccountID()
	build := func(id, name string, color domaincalendar.CalendarColor, primary, canEdit bool, order int) domaincalendar.Calendar {
		shown, known := visible[id]
		return applicationtest.Must(domaincalendar.NewCalendar(domaincalendar.CalendarInput{
			AccountID: account, ID: mustCalendarID(h.t, id), Name: name, Color: color,
			IsPrimary: primary, CanEdit: canEdit, Visible: !known || shown, SortOrder: order,
		}))
	}
	h.provider.Calendars = []domaincalendar.Calendar{
		build(mainCalendarID, "Calendar", domaincalendar.CalendarColorLightBlue, true, true, 0),
		build(teamCalendarID, "Team Releases", domaincalendar.CalendarColorLightGreen, false, true, 1),
		build(holidaysCalendarID, "Company Holidays", domaincalendar.CalendarColorLightOrange, false, false, 2),
	}
	h.cache.SeedCalendars(h.provider.Calendars...)
	h.provider.DeltaFn = func(view domaincalendar.ViewReference, _ domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
		key := ""
		if id, secondary := view.CalendarID().Get(); secondary {
			key = id.Value()
		}
		return deltaOf(events[key]...), nil
	}
}

// deltaOf is a completed delta round that adds events.
func deltaOf(events ...domaincalendar.Occurrence) appcalendar.DeltaResponse {
	changes := make([]domaincalendar.DeltaChange, 0, len(events))
	for _, event := range events {
		start, end, _ := event.Time().Timed()
		var timePatch domaincalendar.OccurrenceTimePatch
		timePatch.SetStart(start)
		timePatch.SetEnd(end)
		timePatch.SetIsAllDay(false)
		var patch domaincalendar.OccurrencePatch
		patch.SetSubject(event.Subject())
		patch.SetTime(timePatch)
		changes = append(changes, domaincalendar.NewUpsertChange(event.ID(), patch))
	}
	link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
	return appcalendar.NewDeltaPageResponse(domaincalendar.NewDeltaPage(changes, domaincalendar.CompletedDeltaRound(link)), 64)
}

func newMultiCalendarHarness(t *testing.T, visible map[string]bool, adjust ...func(*harness)) *harness {
	t.Helper()
	return newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedCalendars(visible, map[string][]domaincalendar.Occurrence{
			"":                 {h.event("standup", "Synthetic standup", 9*time.Hour)},
			teamCalendarID:     {h.event("release", "Synthetic release", 33*time.Hour)},
			holidaysCalendarID: {h.event("holiday", "Synthetic holiday", 57*time.Hour)},
		})
		for _, change := range adjust {
			change(h)
		}
	})
}

func TestCalendarListShowsEveryCalendarWithAColorAndAToggle(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.waitFor("every calendar's events", func() bool {
		return h.tt.HasText("Synthetic standup") && h.tt.HasText("Synthetic release") && h.tt.HasText("Synthetic holiday")
	})

	for _, name := range []string{"Show Calendar, your calendar", "Show Team Releases", "Show Company Holidays, read-only"} {
		if info := h.mustHave(ui.RoleCheckBox, name); !info.Checked {
			t.Errorf("%q is not checked although every calendar starts shown", name)
		}
	}
	h.mustHave(ui.RoleGroup, "Calendars")
	// Each event names its calendar once more than one is listed.
	h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup, Calendar")
	h.mustHave(ui.RoleButton, "Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
	h.mustHave(ui.RoleButton, "Wednesday, January 9, 09:00 UTC–10:00 UTC, Synthetic holiday, Company Holidays")
}

func TestEventsUseTheirCalendarsColors(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	p := theme.Light()
	want := map[string]theme.CalendarColors{
		"event-standup": p.CalendarColors(domaincalendar.CalendarColorLightBlue.ThemeIndex()),
		"event-release": p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex()),
		"event-holiday": p.CalendarColors(domaincalendar.CalendarColorLightOrange.ThemeIndex()),
	}
	seen := 0
	for _, event := range h.cal.periodAgenda().events {
		colors, known := want[event.key.eventID.Value()]
		if !known {
			continue
		}
		seen++
		if got := h.cal.colorsOf(event, p); got != colors {
			t.Errorf("%s colors = %+v, want %+v", event.key.eventID.Value(), got, colors)
		}
	}
	if seen != len(want) {
		t.Fatalf("saw %d of %d events", seen, len(want))
	}
	if want["event-standup"] == want["event-release"] || want["event-release"] == want["event-holiday"] {
		t.Fatal("calendars must not share a color")
	}
}

func TestHidingACalendarRemovesItsEventsAndShowingBringsThemBack(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.waitFor("team event", func() bool { return h.tt.HasText("Synthetic release") })

	h.clickCheckbox("Show Team Releases")
	h.waitFor("team calendar hidden", func() bool {
		return h.cal.status == statusUpToDate && !h.tt.HasText("Synthetic release")
	})
	if !h.tt.HasText("Synthetic standup") || !h.tt.HasText("Synthetic holiday") {
		t.Fatalf("hiding one calendar hid others; texts=%q", h.tt.Texts())
	}
	if h.mustHave(ui.RoleCheckBox, "Show Team Releases").Checked {
		t.Fatal("the hidden calendar's check box is still checked")
	}
	calendars, err := h.cache.ListCalendars(h.cal.ctx, h.view.AccountID())
	if err != nil {
		t.Fatal(err)
	}
	for _, calendar := range calendars {
		if calendar.ID().Value() == teamCalendarID && calendar.Visible() {
			t.Fatal("the cache still shows the hidden calendar")
		}
	}

	h.clickCheckbox("Show Team Releases")
	h.waitFor("team calendar shown again", func() bool {
		return h.cal.status == statusUpToDate && h.tt.HasText("Synthetic release")
	})
}

func TestShowingAnUnsyncedCalendarSyncsItWithoutAManualRefresh(t *testing.T) {
	h := newMultiCalendarHarness(t, map[string]bool{teamCalendarID: false})
	h.waitSynced()
	if h.tt.HasText("Synthetic release") {
		t.Fatal("a hidden calendar's events are shown")
	}
	for _, view := range h.provider.DeltaViews {
		if id, secondary := view.CalendarID().Get(); secondary && id.Value() == teamCalendarID {
			t.Fatal("a hidden calendar was synced")
		}
	}

	h.clickCheckbox("Show Team Releases")
	h.waitFor("team events after showing", func() bool {
		return h.cal.status == statusUpToDate && h.tt.HasText("Synthetic release")
	})
	synced := false
	for _, view := range h.provider.DeltaViews {
		if id, secondary := view.CalendarID().Get(); secondary && id.Value() == teamCalendarID {
			synced = true
		}
	}
	if !synced {
		t.Fatal("showing the calendar did not sync it")
	}
}

func TestCheckboxesWaitWhileTheViewLoads(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.change(func() { h.cal.status = statusSyncing })
	before := len(h.provider.DeltaViews)
	h.cal.SetCalendarVisible(mustCalendarID(t, teamCalendarID), false)
	if len(h.provider.DeltaViews) != before || h.cal.status != statusSyncing {
		t.Fatal("a change while loading started another load")
	}
}

func TestSecondaryEventsAreReadOnly(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.waitFor("team event", func() bool { return h.tt.HasText("Synthetic release") })

	h.click("Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
	if !h.tt.HasText(secondaryReadOnlyNote) {
		t.Fatalf("no read-only note for a secondary event; texts=%q", h.tt.Texts())
	}
	if h.tt.HasText("Edit…") || h.tt.HasText("Delete…") {
		t.Fatal("a secondary event offers edit actions")
	}
	if !h.tt.HasText("Team Releases") {
		t.Fatal("the details do not name the calendar")
	}
	for _, event := range h.cal.events {
		if !event.Reference().IsPrimaryCalendar() && h.cal.canOpenEvent(event) {
			t.Fatal("canOpenEvent allows a secondary event")
		}
	}

	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup, Calendar")
	h.mustHave(ui.RoleButton, "Edit…")
	if h.tt.HasText(secondaryReadOnlyNote) {
		t.Fatal("a primary event carries the read-only note")
	}
}

func TestAgendaShowsCalendarNamesAndColors(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.cal.SetLayout(LayoutAgenda)
	h.tt.Frame()
	h.mustHaveSelectable(ui.RoleListItem, "Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
	h.mustHaveSelectable(ui.RoleListItem, "Wednesday, January 9, 09:00 UTC–10:00 UTC, Synthetic holiday, Company Holidays")
}

func TestASecondaryFailureWarnsAndOffersARebuild(t *testing.T) {
	h := newMultiCalendarHarness(t, nil, func(h *harness) {
		good := h.provider.DeltaFn
		h.provider.DeltaFn = func(view domaincalendar.ViewReference, link domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
			if id, secondary := view.CalendarID().Get(); secondary && id.Value() == holidaysCalendarID {
				return appcalendar.DeltaResponse{}, appshared.ErrDeltaCursorRejected
			}
			return good(view, link)
		}
	})
	h.waitSynced()
	h.waitFor("sync warning", func() bool { return h.tt.HasText(calendarsNotRefreshedMessage) })
	if !h.cal.cursorRejected {
		t.Fatal("a rejected cursor was not noted")
	}
	h.mustHave(ui.RoleButton, "Rebuild this week")
	if !h.tt.HasText("Synthetic standup") || !h.tt.HasText("Synthetic release") {
		t.Fatal("a failing calendar hid the others")
	}
}

func TestACalendarListFailureWarnsWithoutARebuild(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CalendarsErr = errors.New("synthetic discovery failure")
	})
	h.waitSynced()
	h.waitFor("sync warning", func() bool { return h.tt.HasText(calendarsNotRefreshedMessage) })
	if h.cal.cursorRejected || h.tt.HasText("Rebuild this week") {
		t.Fatal("a discovery failure offered a rebuild")
	}
}

func TestSingleCalendarAccountsKeepPlainLabels(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	if h.tt.HasText("Calendars") {
		t.Fatal("an account that lists no calendars shows a calendar list")
	}
}

func TestEveryDomainColorHasAThemeToken(t *testing.T) {
	for color := domaincalendar.CalendarColorAuto; color <= domaincalendar.CalendarColorLightRed; color++ {
		token := color.ThemeIndex()
		if token < -1 || token >= theme.CalendarColorCount {
			t.Errorf("%v maps to token %d, outside the theme's %d", color, token, theme.CalendarColorCount)
		}
	}
	if got := domaincalendar.CalendarColorLightRed.ThemeIndex() + 1; got != theme.CalendarColorCount {
		t.Errorf("the domain has %d tokens, the theme %d", got, theme.CalendarColorCount)
	}
}
