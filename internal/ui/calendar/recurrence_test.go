package calendar

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

const seriesLabel = "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup"

// seedSeriesEvent makes the first sync return one event of a series.
func (h *harness) seedSeriesEvent(kind domaincalendar.OccurrenceKind) {
	h.t.Helper()
	event := h.event("occurrence-1", "Synthetic standup", 9*time.Hour)
	start, end, _ := event.Time().Timed()
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(false)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(event.Subject())
	patch.SetTime(timePatch)
	masterID := applicationtest.Must(domainshared.NewEventID("series-1"))
	if kind == domaincalendar.OccurrenceSeriesException {
		patch.SetSeriesException(masterID)
	} else {
		patch.SetSeriesInstance(masterID)
	}
	link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
	page := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{domaincalendar.NewUpsertChange(event.ID(), patch)},
		domaincalendar.CompletedDeltaRound(link))
	h.provider.Deltas = append(h.provider.Deltas, applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(page, 64),
	})
}

// openSeriesDialog selects the seeded series event and opens its dialog, which
// asks what to change.
func (h *harness) openSeriesDialog() {
	h.t.Helper()
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
	h.click(seriesLabel)
	h.click("Edit…")
	h.waitFor("scope choice", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseChooseScope })
}

func (h *harness) chooseScopeButton(scope string) {
	h.t.Helper()
	h.clickButton(scope)
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
}

func capabilitiesWithoutRecurring() domainaccount.CalendarCapabilities {
	return domainaccount.NewCalendarCapabilities(
		domainaccount.CalendarActionViewEvents,
		domainaccount.CalendarActionCreateEvent,
		domainaccount.CalendarActionUpdateEvent,
		domainaccount.CalendarActionDeleteEvent,
		domainaccount.CalendarActionWriteAllDayEvents,
		domainaccount.CalendarActionWriteEventReminders,
		domainaccount.CalendarActionWriteOnlineMeetings,
	)
}

func TestNewRepeatingEventSendsTheRecurrenceTheControlsDescribeAndSyncsTheWeek(t *testing.T) {
	var sent []domaincalendar.EventCreation
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateRecurringFn = func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			sent = append(sent, creation)
			return applicationtest.CreatedSeriesMaster(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event…")
	if !h.tt.HasText(repeatNone) {
		t.Fatal("the Repeat picker is missing")
	}

	h.change(func() {
		form := &h.cal.composer.repeat
		form.choice, form.interval = repeatWeekly, 2
		form.days[time.Wednesday] = true
		form.ends, form.count = endsAfter, 6
		h.cal.composer.subject = "Synthetic standup"
	})
	h.waitFor("summary", func() bool { return h.tt.HasText("Every 2 weeks on Mon, Wed, 6 times.") })
	for _, key := range []string{"Mon", "Wed"} {
		if info := h.mustHave(ui.RoleCheckBox, key); !info.Checked {
			t.Errorf("the %s box is not checked", key)
		}
	}

	syncsBefore := h.provider.Count("CalendarDeltaPage")
	h.clickButton("Create event")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if len(sent) != 1 || h.provider.Count("CreateEvent") != 0 {
		t.Fatalf("sent %d recurring creations and %d one-off ones, want one recurring", len(sent), h.provider.Count("CreateEvent"))
	}
	recurrence, ok := sent[0].Draft().Recurrence().Get()
	if !ok {
		t.Fatal("the creation carries no recurrence")
	}
	pattern, span := recurrence.Pattern(), recurrence.Range()
	occurrences, _ := span.Occurrences()
	if pattern.Type() != domaincalendar.RecurrenceWeekly || pattern.Interval() != 2 ||
		len(pattern.DaysOfWeek()) != 2 || pattern.FirstDayOfWeek() != time.Monday ||
		span.Type() != domaincalendar.RecurrenceRangeNumbered || occurrences != 6 || span.TimeZone() != "UTC" {
		t.Fatalf("recurrence = %+v %+v", pattern, span)
	}
	h.waitFor("the new series is synced", func() bool { return h.provider.Count("CalendarDeltaPage") > syncsBefore })
}

func TestRepeatControlsRefuseWhatTheFormCannotSend(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(form *repeatForm)
		want draftError
	}{
		"weekly without a day": {func(f *repeatForm) { f.choice, f.days = repeatWeekly, [7]bool{} }, draftRepeatNeedsDay},
		"weekly not on the start day": {func(f *repeatForm) {
			f.choice, f.days = repeatWeekly, [7]bool{}
			f.days[time.Friday] = true
		}, draftRepeatStartNotOnDay},
		"ending before the first occurrence": {func(f *repeatForm) {
			f.choice, f.ends = repeatDaily, endsOnDay
			f.endDate = f.endDate.AddDate(-1, 0, 0)
		}, draftRepeatEndBeforeStart},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.waitSynced()
			h.click("New event…")
			h.cal.composer.subject = "Synthetic standup"
			tc.set(&h.cal.composer.repeat)
			h.tt.Frame()
			h.clickButton("Create event")
			h.waitFor("validation", func() bool { return h.tt.HasText(draftErrorText(tc.want)) })
			if h.provider.Count("CreateRecurringEvent") != 0 {
				t.Fatal("an invalid repeat was sent")
			}
		})
	}
}

func TestRepeatControlsNeedTheRecurringCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		caps domainaccount.CalendarCapabilities
		want bool
	}{
		"graph":                        {domainaccount.FullCalendarCapabilities(), true},
		"without recurring (ews-like)": {capabilitiesWithoutRecurring(), false},
	} {
		h := newHarness(t, tc.caps, nil)
		h.waitSynced()
		h.click("New event…")
		if got := h.tt.HasText(repeatNone); got != tc.want {
			t.Errorf("%s: Repeat picker shown = %v, want %v", name, got, tc.want)
		}
	}
}

func TestDetailsMarkRepeatingEventsAndRefuseToEditThemWithoutTheCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		kind        domaincalendar.OccurrenceKind
		caps        domainaccount.CalendarCapabilities
		wantLabel   string
		unsupported bool
	}{
		"instance":              {domaincalendar.OccurrenceSeriesInstance, domainaccount.FullCalendarCapabilities(), repeatingEventLabel, false},
		"exception":             {domaincalendar.OccurrenceSeriesException, domainaccount.FullCalendarCapabilities(), editedOccurrenceLabel, false},
		"account without write": {domaincalendar.OccurrenceSeriesInstance, capabilitiesWithoutRecurring(), repeatingEventLabel, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.caps, func(h *harness) { h.seedSeriesEvent(tc.kind) })
			h.waitSynced()
			h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
			h.click(seriesLabel)
			h.mustHave(ui.RoleText, tc.wantLabel)
			if got := h.tt.HasText(repeatingUnsupportedNote); got != tc.unsupported {
				t.Errorf("unsupported note shown = %v, want %v", got, tc.unsupported)
			}
			if edit := h.mustHave(ui.RoleButton, "Edit…"); edit.Disabled != tc.unsupported {
				t.Errorf("Edit disabled = %v, want %v", edit.Disabled, tc.unsupported)
			}
		})
	}
}

func TestEditingOneOccurrenceLoadsAndUpdatesOnlyThatEvent(t *testing.T) {
	var updated []domaincalendar.EventUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			updated = append(updated, update)
			return applicationtest.UpdatedOccurrence(update), nil
		}
	})
	h.openSeriesDialog()
	h.mustHave(ui.RoleButton, "Entire series")
	h.chooseScopeButton("This occurrence")
	if h.provider.Count("LoadVersionedEvent") != 1 || h.provider.Count("LoadVersionedSeriesMaster") != 0 {
		t.Fatal("choosing this occurrence did not load only the occurrence")
	}
	if !h.tt.HasText(occurrenceScopeNote) || h.tt.HasText(repeatNone) {
		t.Fatal("an occurrence edit must say it changes one occurrence and offer no Repeat controls")
	}
	h.cal.composer.subject = "Synthetic standup moved"
	h.click("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updated) != 1 || h.provider.Count("UpdateSeriesMaster") != 0 {
		t.Fatalf("updates = %d, series updates = %d", len(updated), h.provider.Count("UpdateSeriesMaster"))
	}
	if kind := h.cal.composer.versioned.Occurrence().Kind(); kind != domaincalendar.OccurrenceSeriesInstance {
		t.Fatalf("the loaded occurrence kind = %v, want an instance", kind)
	}
}

func TestEditingTheSeriesSendsOnlyTheChangedTemplateUnlessTheScheduleChanges(t *testing.T) {
	var updates []domaincalendar.SeriesMasterUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedSeriesMaster(update), nil
		}
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	if h.provider.Count("LoadVersionedSeriesMaster") != 1 || h.provider.Count("LoadVersionedEvent") != 0 {
		t.Fatal("choosing the series did not load only the series")
	}
	if h.cal.composer.subject != "Series" || h.cal.composer.scheduleLocked {
		t.Fatalf("series form = %q, locked %v", h.cal.composer.subject, h.cal.composer.scheduleLocked)
	}
	if !h.tt.HasText(repeatWeekly) {
		t.Fatal("the series' weekly repeat is not shown")
	}

	// A renamed title with an untouched schedule is a template-only update.
	h.cal.composer.subject = "Synthetic standup renamed"
	h.click("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 || updates[0].ChangesSchedule() {
		t.Fatalf("title-only update = %d updates, changes schedule %v", len(updates), len(updates) == 1 && updates[0].ChangesSchedule())
	}
	if h.provider.Count("CalendarDeltaPage") != 1 {
		t.Fatal("a template update synced the week; only a schedule change must")
	}
}

func TestChangingTheSeriesScheduleSendsItAndSyncsTheWeek(t *testing.T) {
	var updates []domaincalendar.SeriesMasterUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedSeriesMaster(update), nil
		}
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	composer := h.cal.composer
	composer.start, composer.end = composer.start.Add(time.Hour), composer.end.Add(2*time.Hour)
	composer.repeat.interval = 2
	syncsBefore := h.provider.Count("CalendarDeltaPage")
	h.tt.Frame()
	h.clickButton("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 || !updates[0].ChangesSchedule() {
		t.Fatalf("schedule update = %d updates", len(updates))
	}
	draft := updates[0].Draft()
	start, end, _ := draft.Time().Timed()
	if start.Hour() != 10 || end.Hour() != 12 || draft.Recurrence().Pattern().Interval() != 2 {
		t.Fatalf("draft = %v-%v every %d", start, end, draft.Recurrence().Pattern().Interval())
	}
	h.waitFor("the changed series is synced", func() bool { return h.provider.Count("CalendarDeltaPage") > syncsBefore })
}

func TestDeletingTheSeriesAsksAboutEveryOccurrenceAndDeletesTheMaster(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	h.click("Delete…")
	h.waitFor("confirmation", func() bool { return h.tt.HasText(h.cal.composer.deleteMessage()) })
	if !h.tt.HasText("every occurrence") {
		t.Fatal("the confirmation does not say the whole series goes")
	}
	h.click("Delete")
	h.waitFor("deleted", func() bool { return h.tt.HasText("Appointment deleted from the calendar.") })
	if h.provider.Count("DeleteSeriesMaster") != 1 || h.provider.Count("DeleteEvent") != 0 {
		t.Fatalf("series deletes = %d, occurrence deletes = %d", h.provider.Count("DeleteSeriesMaster"), h.provider.Count("DeleteEvent"))
	}
}

func TestDeletingOneOccurrenceDoesNotTouchTheSeries(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
	})
	h.openSeriesDialog()
	h.chooseScopeButton("This occurrence")
	h.click("Delete…")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("removes only this occurrence") })
	h.click("Delete")
	h.waitFor("deleted", func() bool { return h.tt.HasText("Appointment deleted from the calendar.") })
	if h.provider.Count("DeleteEvent") != 1 || h.provider.Count("DeleteSeriesMaster") != 0 {
		t.Fatalf("occurrence deletes = %d, series deletes = %d", h.provider.Count("DeleteEvent"), h.provider.Count("DeleteSeriesMaster"))
	}
}

func TestCancellingTheScopeChoiceLoadsAndWritesNothing(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
	})
	h.openSeriesDialog()
	h.clickButton("Cancel")
	if h.cal.composer != nil {
		t.Fatal("cancelling the scope choice left the dialog open")
	}
	for _, call := range []string{"LoadVersionedEvent", "LoadVersionedSeriesMaster", "UpdateEvent", "UpdateSeriesMaster"} {
		if h.provider.Count(call) != 0 {
			t.Errorf("%s ran after cancelling the scope choice", call)
		}
	}
}

func TestSeriesLoadFailureIsShownAndNothingIsWritten(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.LoadSeriesFn = func(domaincalendar.ViewReference, domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error) {
			return domaincalendar.VersionedSeriesMaster{}, appcalendar.ErrEventNotEditable
		}
	})
	h.openSeriesDialog()
	h.clickButton("Entire series")
	h.waitFor("load failure", func() bool {
		return h.cal.composer != nil && h.cal.composer.phase == phaseLoadFailed &&
			errors.Is(h.cal.composer.err, appcalendar.ErrEventNotEditable)
	})
	if h.provider.Count("UpdateSeriesMaster") != 0 {
		t.Fatal("a series that failed to load was written")
	}
}

const (
	windowsZone = "W. Europe Standard Time"
	customZone  = "Customized Time Zone"
)

// zonedSeries is a weekly series the provider keeps in zone, as Graph does
// with the Windows zone names it reports for IANA zones.
func zonedSeries(view domaincalendar.ViewReference, id domainshared.EventID, zone string) domaincalendar.VersionedSeriesMaster {
	day := view.Range().Start().AddDate(0, 0, 1)
	pattern := applicationtest.Must(domaincalendar.NewWeeklyRecurrencePattern(1, []time.Weekday{day.Weekday()}, time.Sunday))
	span := applicationtest.Must(domaincalendar.NewNoEndRecurrenceRange(domaincalendar.DateOf(day), zone))
	return applicationtest.VersionedSeriesMaster(applicationtest.Must(domaincalendar.NewSeriesMaster(domaincalendar.SeriesMasterInput{
		Reference:  view,
		ID:         id,
		Subject:    "Synthetic standup",
		Time:       applicationtest.Must(domaincalendar.NewTimedOccurrence(day.Add(9*time.Hour), day.Add(10*time.Hour))),
		Recurrence: applicationtest.Must(domaincalendar.NewRecurrence(pattern, span)),
	})))
}

func TestSeriesInAnUnmappedZoneKeepsItsScheduleAndSavesOnlyTheTemplate(t *testing.T) {
	var updates []domaincalendar.SeriesMasterUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.LoadSeriesFn = func(view domaincalendar.ViewReference, id domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error) {
			return zonedSeries(view, id, customZone), nil
		}
		h.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedSeriesMaster(update), nil
		}
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	h.tt.Frame()

	if !h.cal.composer.scheduleLocked || !h.tt.HasText(seriesScheduleLockedNote) {
		t.Fatalf("a series in %q is not locked; note shown %v", customZone, h.tt.HasText(seriesScheduleLockedNote))
	}
	for _, hidden := range []string{"Starts", "Ends", "Repeat", "Repeat every", "Repeat on"} {
		if slices.Contains(h.tt.Texts(), hidden) {
			t.Errorf("%q is shown for a series whose schedule is locked", hidden)
		}
	}

	h.cal.composer.subject = "Synthetic standup renamed"
	h.tt.Frame()
	h.clickButton("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 || updates[0].ChangesSchedule() {
		t.Fatalf("locked series update = %d updates, changes schedule %v", len(updates), len(updates) == 1 && updates[0].ChangesSchedule())
	}
	draft := updates[0].Draft()
	if draft.Subject() != "Synthetic standup renamed" || draft.Recurrence().Range().TimeZone() != customZone {
		t.Fatalf("draft = %q in %q, want the renamed title in %q", draft.Subject(), draft.Recurrence().Range().TimeZone(), customZone)
	}
}

func TestSeriesInAWindowsZoneEditsItsScheduleInTheMappedZone(t *testing.T) {
	var updates []domaincalendar.SeriesMasterUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.LoadSeriesFn = func(view domaincalendar.ViewReference, id domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error) {
			return zonedSeries(view, id, windowsZone), nil
		}
		h.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedSeriesMaster(update), nil
		}
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	h.tt.Frame()

	composer := h.cal.composer
	if composer.scheduleLocked || h.tt.HasText(seriesScheduleLockedNote) {
		t.Fatalf("a series in %q is locked", windowsZone)
	}
	for _, shown := range []string{"Starts", "Ends", "Repeat every"} {
		if !slices.Contains(h.tt.Texts(), shown) {
			t.Errorf("%q is not shown for an editable series", shown)
		}
	}
	if !h.tt.HasText("Times use Europe/Berlin (" + windowsZone + ").") {
		t.Errorf("the form does not name the series' zone; texts = %v", h.tt.Texts())
	}

	composer.start, composer.end = composer.start.Add(time.Hour), composer.end.Add(time.Hour)
	h.tt.Frame()
	h.clickButton("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 || !updates[0].ChangesSchedule() {
		t.Fatalf("schedule update = %d updates", len(updates))
	}
	draft := updates[0].Draft()
	start, _, _ := draft.Time().Timed()
	if draft.TimeZone() != windowsZone || draft.Recurrence().Range().TimeZone() != windowsZone || start.UTC().Hour() != 10 {
		t.Fatalf("draft = %q / %q starting %v, want the series' own zone and 11:00 Berlin", draft.TimeZone(), draft.Recurrence().Range().TimeZone(), start)
	}
}

const writeBlockedNote = "Sync every calendar view already synced for this account before writing calendar changes."

// Browsing other periods and then creating a series marks every synced period.
// The creation's own sync clears them all, so the series stays editable.
func TestCreatingASeriesAfterBrowsingPeriodsLeavesTheSeriesEditable(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.CreateRecurringFn = func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			return applicationtest.CreatedSeriesMaster(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.switchTo("Day", PeriodDay)
	h.switchTo("Month", PeriodMonth)
	h.switchTo("Week", PeriodWeek)

	h.click("New event…")
	h.cal.composer.subject = "Synthetic standup"
	h.cal.composer.repeat.choice = repeatDaily
	h.tt.Frame()
	h.clickButton("Create event")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	h.waitFor("every marked period synced", func() bool {
		marked, _ := h.cache.AccountHasCalendarWriteSyncRequired(context.Background(), h.view.AccountID())
		return !marked && h.cal.status == statusUpToDate
	})
	h.clickButton("Done")

	if h.tt.HasText(writeBlockedNote) || h.cal.writeReadiness != appshared.CalendarWriteReady {
		t.Fatalf("writes are still blocked after the series synced; readiness = %v", h.cal.writeReadiness)
	}
	h.click(seriesLabel)
	if edit := h.mustHave(ui.RoleButton, "Edit…"); edit.Disabled {
		t.Error("Edit… is disabled after creating a series")
	}
	if del := h.mustHave(ui.RoleButton, "Delete…"); del.Disabled {
		t.Error("Delete… is disabled after creating a series")
	}
	if news := h.mustHave(ui.RoleButton, "New event…"); news.Disabled {
		t.Error("New event… is disabled after creating a series")
	}
}

// The Sync action of the write notice syncs every period a write left marked,
// not only the one on screen.
func TestSyncActionClearsEveryPeriodAWriteMarked(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.switchTo("Day", PeriodDay)
	h.switchTo("Week", PeriodWeek)
	ctx := context.Background()
	if err := h.cache.MarkCalendarWriteSyncRequired(ctx, h.view); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired() error = %v", err)
	}
	// Showing the day syncs only the day, so the week stays marked.
	h.switchTo("Day", PeriodDay)
	h.waitFor("write notice", func() bool { return h.tt.HasText(writeBlockedNote) })
	if h.cal.writeReadiness != appshared.CalendarAccountSyncRequired {
		t.Fatalf("readiness = %v, want an account-wide sync", h.cal.writeReadiness)
	}

	h.clickButton("Sync")
	h.waitFor("writes ready", func() bool { return h.cal.writeReadiness == appshared.CalendarWriteReady })
	if marked, _ := h.cache.AccountHasCalendarWriteSyncRequired(ctx, h.view.AccountID()); marked {
		t.Fatal("a period is still marked after Sync")
	}
	if h.tt.HasText(writeBlockedNote) {
		t.Error("the write notice is still shown")
	}
}

// A schedule edit marks every synced period, as a creation does, and syncs
// them all so the series stays editable.
func TestChangingTheSeriesScheduleAfterBrowsingPeriodsLeavesWritesReady(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
		h.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
			return applicationtest.UpdatedSeriesMaster(update), nil
		}
	})
	h.waitSynced()
	h.switchTo("Day", PeriodDay)
	h.switchTo("Month", PeriodMonth)
	h.switchTo("Week", PeriodWeek)
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")
	composer := h.cal.composer
	composer.start, composer.end = composer.start.Add(time.Hour), composer.end.Add(time.Hour)
	h.tt.Frame()
	h.clickButton("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	h.waitFor("every marked period synced", func() bool {
		marked, _ := h.cache.AccountHasCalendarWriteSyncRequired(context.Background(), h.view.AccountID())
		return !marked && h.cal.status == statusUpToDate
	})
	if h.cal.writeReadiness != appshared.CalendarWriteReady {
		t.Fatalf("readiness = %v after the schedule edit synced, want ready", h.cal.writeReadiness)
	}
}
