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
	"einfach-mail/internal/ui/theme"
)

func TestHealthyCalendarHasNoBannerRowNoReadyNoticeAndNoToast(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.tt.Advance(time.Second)

	if got := h.cal.notices(); len(got) != 0 {
		t.Fatalf("notices = %+v, want none while everything is fine", got)
	}
	for _, text := range h.tt.Texts() {
		if text == syncedToast || text == "Calendar is ready." || text == "Calendar is ready to sync." {
			t.Errorf("a healthy calendar says %q", text)
		}
	}
	// With no banner the grid starts right under the header strip.
	if grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds; grid.Y != theme.PaneHeaderHeight {
		t.Errorf("the grid starts at y=%v, want the header's bottom (%v): an empty row is left between them", grid.Y, theme.PaneHeaderHeight)
	}
}

func TestBannersThatNeedActionStayInlineAndHaveNoDismissButton(t *testing.T) {
	t.Run("a failed sync", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}
		})
		h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
		h.mustHave(ui.RoleAlert, "The calendar service is unavailable. Check your connection and sync again.")
		h.requirePersistent()
	})
	t.Run("a rejected sync position offers the rebuild", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrDeltaCursorRejected}}
		})
		h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
		h.mustHave(ui.RoleButton, "Rebuild this week")
		h.requirePersistent()
	})
	t.Run("a calendar that did not refresh", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
		h.waitSynced()
		h.change(func() { h.cal.calendarWarn = true })
		h.tt.Frame()
		if !h.tt.HasText(calendarsNotRefreshedMessage) {
			t.Fatalf("no partial refresh banner; texts=%q", h.tt.Texts())
		}
		h.requirePersistent()
	})
	t.Run("the system zone falling back to UTC", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
		h.waitSynced()
		h.change(func() {
			h.cal.period = periodForZone(PeriodWeek, h.view.AccountID(), h.cal.period.Start(), time.FixedZone("", 3600), time.Monday)
		})
		h.tt.Frame()
		if !h.tt.HasText(utcFallbackMessage) {
			t.Fatalf("no UTC banner; texts=%q", h.tt.Texts())
		}
		h.requirePersistent()
	})
	t.Run("a write that waits for a sync", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
		h.waitSynced()
		h.change(func() { h.cal.writeReadiness = appshared.CalendarAccountSyncRequired })
		h.tt.Frame()
		if !h.tt.HasText(writeReadinessMessage(appshared.CalendarAccountSyncRequired, PeriodWeek)) {
			t.Fatalf("no write readiness banner; texts=%q", h.tt.Texts())
		}
		h.requirePersistent()
	})
	t.Run("a saved creation of unknown outcome", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
		h.waitSynced()
		h.click("New event…")
		h.cal.composer.subject = "Synthetic retry"
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
		}
		h.click("Create event")
		h.waitFor("unresolved", func() bool { return h.tt.HasText("The saved draft remains unresolved.") })
		h.click("Cancel")
		h.waitFor("banner", func() bool { return h.cal.pendingCreation.IsSome() })
		h.requirePersistent()
		h.tt.Advance(time.Minute)
		if !h.cal.pendingCreation.IsSome() || len(h.cal.notices()) == 0 {
			t.Fatal("the saved creation's banner went away by itself")
		}
	})
}

// requirePersistent fails if the banner can be closed, or a toast stands in
// for it.
func (h *harness) requirePersistent() {
	h.t.Helper()
	if h.hasButton("Dismiss") {
		h.t.Error("the banner has a Dismiss button; a banner that needs action must stay until it is resolved")
	}
	if len(h.cal.notices()) == 0 {
		h.t.Error("the calendar reports no notice")
	}
}

func TestRequestedSyncSaysSoInAToastAndAutomaticOnesStaySilent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.tt.Advance(time.Second)
	if h.tt.HasText(syncedToast) {
		t.Fatal("the automatic first sync announced itself")
	}

	h.clickButton("Sync")
	h.waitFor("toast", func() bool { return h.tt.HasText(syncedToast) })
	h.mustHave(ui.RoleButton, "Dismiss")
}

func TestFailedRequestedSyncKeepsItsBannerAndShowsNoSuccessToast(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}
	h.clickButton("Sync")
	h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
	h.tt.Advance(time.Second)
	if h.tt.HasText(syncedToast) {
		t.Fatal("a failed sync announced success")
	}
	h.mustHave(ui.RoleAlert, "The calendar service is unavailable. Check your connection and sync again.")
}

func TestSlotMenuSyncAnnouncesLikeTheSyncButton(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.rightClickSlot("Tuesday, January 8", 14)
	h.chooseItem("Sync calendars")
	h.waitFor("toast", func() bool { return h.tt.HasText(syncedToast) })
}

func TestConfirmedWritesAnnounceWhenTheirDialogCloses(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
				return applicationtest.CreatedOccurrence(creation, "created"), nil
			}
		})
		h.waitSynced()
		h.click("New event…")
		h.cal.composer.subject = "Synthetic planning"
		h.click("Create event")
		h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
		if h.tt.HasText(eventCreatedToast) {
			t.Fatal("the toast shows while the dialog still says the same")
		}
		h.click("Done")
		h.waitFor("toast", func() bool { return h.tt.HasText(eventCreatedToast) })
	})
	t.Run("updated", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.seedDelta(h.event("e", "Synthetic review", 9*time.Hour))
		})
		h.waitSynced()
		h.waitFor("event", func() bool { return h.tt.HasText("Synthetic review") })
		h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic review")
		h.click("Edit…")
		h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
		h.cal.composer.subject = "Synthetic review (moved)"
		h.click("Save changes")
		h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
		h.click("Done")
		h.waitFor("toast", func() bool { return h.tt.HasText(eventUpdatedToast) })
	})
	t.Run("deleted", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.seedDelta(h.event("d", "Synthetic obsolete", 9*time.Hour))
		})
		h.waitSynced()
		h.waitFor("event", func() bool { return h.tt.HasText("Synthetic obsolete") })
		h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic obsolete")
		h.click("Delete…")
		h.waitFor("confirmation", func() bool { return h.tt.HasText("Delete “Synthetic obsolete”?") })
		h.click("Delete")
		h.waitFor("deleted", func() bool { return h.tt.HasText("Appointment deleted from the calendar.") })
		h.click("Done")
		h.waitFor("toast", func() bool { return h.tt.HasText(eventDeletedToast) })
	})
	t.Run("response sent", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
		h.waitSynced()
		h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
		h.click(invitationRow)
		h.click("Accept")
		h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
		h.click("Send response")
		h.waitFor("sent", func() bool { return h.cal.responder.phase == responseSent })
		h.waitSynced()
		h.click("Done")
		h.waitFor("toast", func() bool { return h.tt.HasText(responseSentToast) })
	})
}

func TestUncertainWriteNeverAnnouncesSuccess(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
		}
	})
	h.waitSynced()
	h.click("New event…")
	h.cal.composer.subject = "Synthetic retry"
	h.click("Create event")
	h.waitFor("unresolved", func() bool { return h.tt.HasText("The saved draft remains unresolved.") })
	h.click("Cancel")
	h.waitFor("banner", func() bool { return h.cal.pendingCreation.IsSome() })
	h.tt.Advance(time.Second)
	for _, toast := range []string{eventCreatedToast, eventUpdatedToast, eventDeletedToast, responseSentToast, syncedToast} {
		if h.tt.HasText(toast) {
			t.Errorf("an unconfirmed write announced %q", toast)
		}
	}
}

func TestEmptyPeriodThatLoadsShowsASpinnerInPlace(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	if _, ok := h.tt.AccessByRole(ui.RoleStatus, loadingEventsLabel); ok {
		t.Fatal("a synced calendar shows a spinner")
	}
	h.change(func() { h.cal.status = statusSyncing })
	h.tt.Frame()
	h.mustHave(ui.RoleStatus, loadingEventsLabel)
	if len(h.cal.notices()) != 0 {
		t.Errorf("loading shows a banner: %+v", h.cal.notices())
	}
	// The spinner lets the pointer reach the slots under it.
	spinner := h.mustHave(ui.RoleStatus, loadingEventsLabel).Bounds
	h.tt.RightClickAt(ui.Point{X: spinner.X + spinner.W/2, Y: spinner.Y + spinner.H/2})
	h.tt.Frame()
	if len(h.menu()) == 0 {
		t.Error("the loading spinner swallows the right-click of the slots under it")
	}
}

func TestWriteReadinessBannerWaitsForTheSyncToEnd(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.writeReadiness = appshared.CalendarAccountSyncRequired
	h.cal.status = statusSyncing
	h.tt.Frame()
	if got := h.cal.notices(); len(got) != 0 {
		t.Fatalf("a banner offers a sync while one runs: %+v", got)
	}
}

func TestPartialRefreshAnnouncesNothingAndKeepsItsBanner(t *testing.T) {
	h := newMultiCalendarHarness(t, map[string]bool{teamCalendarID: false}, failingCalendar(teamCalendarID, errors.New("synthetic secondary failure")))
	h.waitSynced()
	h.clickCheckbox("Show Team Releases")
	h.waitIdle()
	if !h.cal.calendarWarn {
		t.Fatal("the secondary calendar's failure did not warn")
	}
	h.clickButton("Sync")
	h.waitIdle()
	h.tt.Advance(time.Second)
	if h.tt.HasText(syncedToast) {
		t.Error("a sync that left a calendar stale announced that the calendar is up to date")
	}
	if !h.tt.HasText(calendarsNotRefreshedMessage) {
		t.Error("the stale calendar's banner is gone")
	}
}

func TestClosingTheResponseDialogWithoutSendingAnnouncesNothing(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	h.click("Cancel")
	h.tt.Advance(time.Second)
	if h.cal.responder != nil || h.tt.HasText(responseSentToast) {
		t.Fatalf("closed = %v, toast shown = %v", h.cal.responder == nil, h.tt.HasText(responseSentToast))
	}
}
