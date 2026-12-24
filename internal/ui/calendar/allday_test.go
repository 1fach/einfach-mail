package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

func domainDateOf(t *testing.T, year int, month time.Month, day int) domaincalendar.Date {
	t.Helper()
	value, err := domaincalendar.NewDate(year, month, day)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// allDayZoneCases are dates where converting the picked wall time to UTC, or
// adding 24 hours of elapsed time, lands on the wrong day. last is the
// inclusive last day, and the draft carries the next day as its exclusive end.
var allDayZoneCases = []struct {
	name        string
	start, last [3]int
}{
	{"europe spring clock change", [3]int{2030, 3, 31}, [3]int{2030, 3, 31}},
	{"europe autumn clock change", [3]int{2030, 10, 27}, [3]int{2030, 10, 27}},
	{"us spring clock change", [3]int{2030, 3, 10}, [3]int{2030, 3, 10}},
	{"us autumn clock change", [3]int{2030, 11, 3}, [3]int{2030, 11, 3}},
	{"multi-day over the europe spring change", [3]int{2030, 3, 29}, [3]int{2030, 3, 31}},
	{"month end", [3]int{2030, 1, 31}, [3]int{2030, 1, 31}},
	{"year end", [3]int{2030, 12, 31}, [3]int{2030, 12, 31}},
	{"multi-day over the year end", [3]int{2030, 12, 30}, [3]int{2031, 1, 2}},
	{"leap day", [3]int{2028, 2, 29}, [3]int{2028, 2, 29}},
	{"multi-day over a leap day", [3]int{2028, 2, 28}, [3]int{2028, 3, 1}},
}

func TestAllDayCreationCarriesThePickedDatesInEveryZone(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	for _, zoneName := range []string{"Europe/Berlin", "America/Los_Angeles"} {
		zone := mustZone(t, zoneName)
		for _, tc := range allDayZoneCases {
			// The wall time is ignored, though 23:30 is already the next day in UTC west of Greenwich.
			for _, hour := range []int{0, 23} {
				start := date(tc.start[0], time.Month(tc.start[1]), tc.start[2])
				last := date(tc.last[0], time.Month(tc.last[1]), tc.last[2])
				week := periodForZone(PeriodWeek, account, start, zone, time.Monday)
				c := newCreateComposer(week, week.Start(), domaincalendar.PendingEventCreation{}, false, "New event")
				c.subject, c.allDay = "Synthetic offsite", true
				c.start = time.Date(start.Year, start.Month, start.Day, hour, 30, 0, 0, zone)
				c.end = time.Date(last.Year, last.Month, last.Day, hour, 30, 0, 0, zone)

				creation, draftErr := c.buildCreation(week, nil)
				if draftErr != draftOK {
					t.Fatalf("%s %s %02d:30: draft error = %v", zoneName, tc.name, hour, draftErr)
				}
				gotStart, gotEnd, allDay := creation.Draft().Time().AllDay()
				wantStart := domainDateOf(t, tc.start[0], time.Month(tc.start[1]), tc.start[2])
				wantEnd := domaincalendar.DateOf(time.Date(tc.last[0], time.Month(tc.last[1]), tc.last[2]+1, 0, 0, 0, 0, time.UTC))
				if !allDay || gotStart != wantStart || gotEnd != wantEnd {
					t.Fatalf("%s %s %02d:30: draft = (%v, %v, %v), want (%v, %v, true)",
						zoneName, tc.name, hour, gotStart, gotEnd, allDay, wantStart, wantEnd)
				}
			}
		}
	}
}

func TestAllDayCreationRefusesEndBeforeStartAndDatesOutsideTheWeek(t *testing.T) {
	zone := mustZone(t, "Europe/Berlin")
	week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(2030, time.January, 9), zone, time.Monday)
	build := func(start, last components.Date) draftError {
		c := newCreateComposer(week, week.Start(), domaincalendar.PendingEventCreation{}, false, "New event")
		c.subject, c.allDay = "Synthetic offsite", true
		c.start = time.Date(start.Year, start.Month, start.Day, 9, 0, 0, 0, zone)
		c.end = time.Date(last.Year, last.Month, last.Day, 9, 0, 0, 0, zone)
		_, err := c.buildCreation(week, nil)
		return err
	}
	if got := build(date(2030, time.January, 9), date(2030, time.January, 8)); got != draftInvalidDates {
		t.Errorf("end date before start date = %v, want draftInvalidDates", got)
	}
	if got := build(date(2030, time.January, 9), date(2030, time.January, 9)); got != draftOK {
		t.Errorf("a one-day event (same start and end date) = %v, want draftOK", got)
	}
	if got := build(date(2030, time.January, 13), date(2030, time.January, 14)); got != draftOutsideShownPeriod {
		t.Errorf("end date in the next week = %v, want draftOutsideShownPeriod", got)
	}
	if got := build(date(2030, time.January, 6), date(2030, time.January, 7)); got != draftOutsideShownPeriod {
		t.Errorf("start date in the previous week = %v, want draftOutsideShownPeriod", got)
	}
	if text := draftErrorText(draftInvalidDates); text == "" {
		t.Error("draftInvalidDates has no message")
	}
}

func loadedComposer(t *testing.T, week CalendarPeriod, event domaincalendar.Occurrence) *composer {
	t.Helper()
	c := newEditComposer("Edit calendar event")
	c.loadEvent(applicationtest.Versioned(event), week.Zone())
	if c.phase != phaseEditing {
		t.Fatalf("loadEvent phase = %v, err = %v", c.phase, c.err)
	}
	return c
}

func TestEditingAnAllDayEventShowsAndWritesInclusiveDatesInEveryZone(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	for _, zoneName := range []string{"Europe/Berlin", "America/Los_Angeles"} {
		zone := mustZone(t, zoneName)
		for _, tc := range allDayZoneCases {
			start := date(tc.start[0], time.Month(tc.start[1]), tc.start[2])
			last := date(tc.last[0], time.Month(tc.last[1]), tc.last[2])
			week := periodForZone(PeriodWeek, account, start, zone, time.Monday)
			event := applicationtest.AllDayOccurrence(week.View(), "all-day", "Synthetic offsite",
				domainDateOf(t, tc.start[0], time.Month(tc.start[1]), tc.start[2]),
				domaincalendar.DateOf(time.Date(tc.last[0], time.Month(tc.last[1]), tc.last[2]+1, 0, 0, 0, 0, time.UTC)))

			c := loadedComposer(t, week, event)
			if !c.allDay || components.DateOf(c.start) != start || components.DateOf(c.end) != last {
				t.Fatalf("%s %s: form = (all-day %v, %v..%v), want all-day %v..%v",
					zoneName, tc.name, c.allDay, components.DateOf(c.start), components.DateOf(c.end), start, last)
			}
			if _, got := c.buildUpdate(zone); got != draftNoChanges {
				t.Fatalf("%s %s: an untouched all-day form = %v, want draftNoChanges", zoneName, tc.name, got)
			}

			c.end = c.start
			update, got := c.buildUpdate(zone)
			if tc.start == tc.last {
				if got != draftNoChanges {
					t.Fatalf("%s %s: a one-day event kept as one day = %v, want draftNoChanges", zoneName, tc.name, got)
				}
				continue
			}
			if got != draftOK {
				t.Fatalf("%s %s: shrink draft error = %v", zoneName, tc.name, got)
			}
			gotStart, gotEnd, allDay := update.Draft().Time().AllDay()
			wantEnd := domaincalendar.DateOf(time.Date(tc.start[0], time.Month(tc.start[1]), tc.start[2]+1, 0, 0, 0, 0, time.UTC))
			if !allDay || gotStart != domainDateOf(t, tc.start[0], time.Month(tc.start[1]), tc.start[2]) || gotEnd != wantEnd {
				t.Fatalf("%s %s: update = (%v, %v, %v)", zoneName, tc.name, gotStart, gotEnd, allDay)
			}
		}
	}
}

func TestEditingTogglesBetweenTimedAndAllDay(t *testing.T) {
	zone := mustZone(t, "America/Los_Angeles")
	week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(2030, time.March, 10), zone, time.Monday)
	start := time.Date(2030, time.March, 10, 9, 0, 0, 0, zone) // the day clocks go forward in Los Angeles
	timed := applicationtest.Occurrence(week.View(), "timed", "Synthetic offsite", start.UTC(), start.Add(time.Hour).UTC())

	c := loadedComposer(t, week, timed)
	if c.allDay {
		t.Fatal("a timed event loaded as all-day")
	}
	c.allDay = true
	update, got := c.buildUpdate(zone)
	if got != draftOK {
		t.Fatalf("timed to all-day draft error = %v", got)
	}
	gotStart, gotEnd, allDay := update.Draft().Time().AllDay()
	if !allDay || gotStart != domainDateOf(t, 2030, time.March, 10) || gotEnd != domainDateOf(t, 2030, time.March, 11) {
		t.Fatalf("timed to all-day = (%v, %v, %v), want 2030-03-10 to 2030-03-11", gotStart, gotEnd, allDay)
	}

	allDayEvent := applicationtest.AllDayOccurrence(week.View(), "all-day", "Synthetic offsite",
		domainDateOf(t, 2030, time.March, 10), domainDateOf(t, 2030, time.March, 11))
	c = loadedComposer(t, week, allDayEvent)
	c.allDay = false
	update, got = c.buildUpdate(zone)
	if got != draftOK {
		t.Fatalf("all-day to timed draft error = %v", got)
	}
	gotTimedStart, gotTimedEnd, timedOK := update.Draft().Time().Timed()
	wantStart := time.Date(2030, time.March, 10, 9, 0, 0, 0, zone).UTC()
	wantEnd := time.Date(2030, time.March, 10, 9, 30, 0, 0, zone).UTC()
	if !timedOK || !gotTimedStart.Equal(wantStart) || !gotTimedEnd.Equal(wantEnd) {
		t.Fatalf("all-day to timed = (%v, %v, %v), want %v to %v", gotTimedStart, gotTimedEnd, timedOK, wantStart, wantEnd)
	}
}

func (h *harness) seedAllDayDelta(id, subject string, start, endExclusive domaincalendar.Date) domaincalendar.Occurrence {
	event := applicationtest.AllDayOccurrence(h.view, id, subject, start, endExclusive)
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start.MidnightUTC())
	timePatch.SetEnd(endExclusive.MidnightUTC())
	timePatch.SetIsAllDay(true)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(event.Subject())
	patch.SetTime(timePatch)
	link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
	page := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{domaincalendar.NewUpsertChange(event.ID(), patch)},
		domaincalendar.CompletedDeltaRound(link),
	)
	h.provider.Deltas = append(h.provider.Deltas, applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(page, 64),
	})
	return event
}

func (h *harness) clickCheckbox(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RoleCheckBox, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func (h *harness) clickSwitch(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RoleSwitch, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func TestComposerOffersAllDayOnlyWithTheCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		caps domainaccount.CalendarCapabilities
		want bool
	}{
		"graph":                 {domainaccount.FullCalendarCapabilities(), true},
		"timed-only (ews-like)": {domainaccount.TimedCalendarCapabilities(), false},
	} {
		h := newHarness(t, tc.caps, nil)
		h.waitSynced()
		h.click("New event")
		h.mustHave(ui.RoleDialog, "")
		if _, found := h.tt.AccessByRole(ui.RoleSwitch, "All day"); found != tc.want {
			t.Errorf("%s: All day toggle present = %v, want %v", name, found, tc.want)
		}
	}
}

func TestCreateAllDayEventFromTheComposer(t *testing.T) {
	var sent []domaincalendar.EventCreation
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			sent = append(sent, creation)
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event")
	if _, found := h.tt.AccessByRole(ui.RoleGroup, "Starts time"); !found {
		t.Fatal("a timed event does not ask for a start time")
	}
	h.clickSwitch("All day")
	if !h.cal.composer.allDay {
		t.Fatal("the All day toggle did not turn all-day on")
	}
	if _, found := h.tt.AccessByRole(ui.RoleGroup, "Starts time"); found {
		t.Error("an all-day event still asks for a start time")
	}
	h.mustHave(ui.RolePopUpButton, "First day")
	h.mustHave(ui.RolePopUpButton, "Last day")

	zone := h.cal.period.Zone()
	h.cal.composer.subject = "Synthetic offsite"
	h.cal.composer.start = time.Date(2030, time.January, 8, 23, 30, 0, 0, zone)
	h.cal.composer.end = time.Date(2030, time.January, 9, 0, 0, 0, 0, zone)
	h.click("Create event")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })

	if len(sent) != 1 {
		t.Fatalf("CreateEvent calls = %d, want 1", len(sent))
	}
	start, end, allDay := sent[0].Draft().Time().AllDay()
	if !allDay || start != domainDateOf(t, 2030, time.January, 8) || end != domainDateOf(t, 2030, time.January, 10) {
		t.Fatalf("sent (%v, %v, %v), want the all-day dates 2030-01-08 to 2030-01-10 (exclusive)", start, end, allDay)
	}
	h.click("Done")
	h.waitFor("event shown", func() bool { return h.tt.HasText("Synthetic offsite") })
}

func TestAllDayEventsAreEditableOnlyWithTheCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		caps domainaccount.CalendarCapabilities
		want bool
	}{
		"graph":      {domainaccount.FullCalendarCapabilities(), true},
		"timed-only": {domainaccount.TimedCalendarCapabilities(), false},
	} {
		var event domaincalendar.Occurrence
		h := newHarness(t, tc.caps, func(h *harness) {
			event = h.seedAllDayDelta("all-day", "Synthetic offsite", domainDateOf(t, 2030, time.January, 8), domainDateOf(t, 2030, time.January, 9))
		})
		h.waitSynced()
		h.waitFor("event", func() bool { return h.tt.HasText("Synthetic offsite") })
		if got := h.cal.canOpenEvent(event); got != tc.want {
			t.Errorf("%s: canOpenEvent(all-day) = %v, want %v", name, got, tc.want)
		}
	}
}

func TestEditAllDayEventDatesAndToggleToTimed(t *testing.T) {
	var updates []domaincalendar.EventUpdate
	var event domaincalendar.Occurrence
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event = h.seedAllDayDelta("all-day", "Synthetic offsite", domainDateOf(t, 2030, time.January, 8), domainDateOf(t, 2030, time.January, 9))
		h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedOccurrence(update), nil
		}
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic offsite") })

	h.cal.OpenEventComposer(event)
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	if !h.cal.composer.allDay {
		t.Fatal("an all-day event opened with the All day toggle off")
	}
	zone := h.cal.period.Zone()
	h.cal.composer.end = time.Date(2030, time.January, 10, 12, 0, 0, 0, zone) // Thursday, inclusive
	h.click("Save changes")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	start, end, allDay := updates[0].Draft().Time().AllDay()
	if !allDay || start != domainDateOf(t, 2030, time.January, 8) || end != domainDateOf(t, 2030, time.January, 11) {
		t.Fatalf("first update = (%v, %v, %v), want 2030-01-08 to 2030-01-11 (exclusive)", start, end, allDay)
	}

	h.click("Done")
	h.waitFor("reloaded", func() bool { return h.cal.composer == nil })
	h.cal.OpenEventComposer(applicationtest.UpdatedOccurrence(updates[0]))
	h.waitFor("loaded again", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.clickSwitch("All day")
	h.click("Save changes")
	h.waitFor("second update", func() bool { return len(updates) == 2 })
	if _, _, timed := updates[1].Draft().Time().Timed(); !timed {
		t.Fatal("turning All day off must send a timed event")
	}
}

func TestToggleAnExistingTimedEventToAllDayFromTheComposer(t *testing.T) {
	var updates []domaincalendar.EventUpdate
	var event domaincalendar.Occurrence
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event = h.event("timed", "Synthetic review", 33*time.Hour) // Tuesday 09:00 UTC
		h.seedDelta(event)
		h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedOccurrence(update), nil
		}
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic review") })

	h.cal.OpenEventComposer(event)
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	if h.cal.composer.allDay {
		t.Fatal("a timed event opened with the All day toggle on")
	}
	h.clickSwitch("All day")
	h.click("Save changes")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	start, end, allDay := updates[0].Draft().Time().AllDay()
	if !allDay || start != domainDateOf(t, 2030, time.January, 8) || end != domainDateOf(t, 2030, time.January, 9) {
		t.Fatalf("update = (%v, %v, %v), want the all-day event on 2030-01-08", start, end, allDay)
	}
}
