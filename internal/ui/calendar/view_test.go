package calendar

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// now is Wednesday of the synthetic fixture week, which starts 2030-01-07.
var now = time.Date(2030, time.January, 9, 10, 0, 0, 0, time.UTC)

// Regions the headless tester reports to the view, as the desktop's regional
// formats would. The existing tests run in the Monday-first 24-hour one.
var (
	regionDE = i18n.Region{Locale: "de-DE", FirstWeekday: time.Monday, HourCycle: 24}
	regionUS = i18n.Region{Locale: "en-US", FirstWeekday: time.Sunday, HourCycle: 12}
)

type harness struct {
	t           *testing.T
	account     appaccount.ConnectedAccount
	view        domaincalendar.ViewReference
	provider    *applicationtest.CalendarProvider
	cache       *applicationtest.CalendarCache
	cal         *View
	tt          *ui.Tester
	permissions []appaccount.PermissionRequest
	toggles     int
	// windowTime, set by a setup, leaves the view on the window's time rather
	// than the fixture's pinned clock.
	windowTime bool
}

// newHarness builds a Graph-shaped account, which can review permissions.
func newHarness(t *testing.T, caps domainaccount.CalendarCapabilities, setup func(h *harness)) *harness {
	t.Helper()
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), caps).WithWritePermissionReview()
	return newHarnessWithAccount(t, account, setup)
}

func newHarnessWithAccount(t *testing.T, account domainaccount.Capabilities, setup func(h *harness)) *harness {
	t.Helper()
	return newHarnessInRegion(t, regionDE, account, setup)
}

func newHarnessInRegion(t *testing.T, region i18n.Region, account domainaccount.Capabilities, setup func(h *harness)) *harness {
	t.Helper()
	return newHarnessSized(t, region, account, 1400, 900, ui.TesterOptions{}, setup)
}

func newHarnessSized(t *testing.T, region i18n.Region, account domainaccount.Capabilities, width, height int, opts ui.TesterOptions, setup func(h *harness)) *harness {
	t.Helper()
	caps := account.Calendar()
	id := applicationtest.AccountID("calendar")
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:    "Synthetic User",
		MailboxAddress: "user@example.test",
	}, account)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		t:        t,
		account:  appaccount.ConnectedAccount{Profile: profile, ProviderKind: appaccount.ProviderMicrosoftGraph},
		view:     applicationtest.View(id),
		provider: applicationtest.NewCalendarProvider(),
		cache:    applicationtest.NewCalendarCache(id),
	}
	h.provider.Capabilities = caps
	if setup != nil {
		setup(h)
	}
	workflow := appcalendar.NewCalendarWorkflow(id, h.provider, h.cache,
		appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	pinned := components.ClockAt(time.UTC, now)
	clock := &pinned
	if h.windowTime {
		clock = nil
	}
	h.cal = NewView(Options{
		Account:           h.account,
		Workflow:          workflow,
		RequestPermission: func(r appaccount.PermissionRequest) { h.permissions = append(h.permissions, r) },
		Clock:             clock,
		BuildSidebarToggle: func() {
			components.GlassIconButton(components.Fixed(components.GlassPillAction{
				ID: "sidebar-toggle", Label: "Hide sidebar", Icon: icons.SidebarCollapse, OnClick: func() { h.toggles++ },
			}))
		},
	})
	// The tester renders a frame as it starts, before it can be given a
	// region, so the view is not built until the region is set.
	regionSet := ui.NewSignal(false)
	h.tt = newTester(t, func() {
		installTheme()
		ui.Show(regionSet, func() {
			components.Shell(components.ShellSpec{
				Navigation: func() {
					h.cal.BuildPrimaryAction()
					h.cal.BuildNavigation()
				},
				Content: h.cal.BuildContent,
			})
			components.FeedbackHost()
		})
	}, float32(width), float32(height), opts)
	h.tt.SetRegion(region)
	regionSet.Set(true)
	h.tt.Frame()
	t.Cleanup(func() {
		h.cal.Close()
		h.cal.workers.Wait()
	})
	return h
}

func (h *harness) event(id, subject string, offset time.Duration) domaincalendar.Occurrence {
	start := h.view.Range().Start().Add(offset)
	return applicationtest.Occurrence(h.view, id, subject, start, start.Add(time.Hour))
}

func (h *harness) seedDelta(events ...domaincalendar.Occurrence) {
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
	page := domaincalendar.NewDeltaPage(changes, domaincalendar.CompletedDeltaRound(link))
	h.provider.Deltas = append(h.provider.Deltas, applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(page, 64),
	})
}

func (h *harness) waitFor(desc string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.tt.Frame()
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s; texts=%q", desc, h.tt.Texts())
}

// settleMotion runs frames until nothing animates, so that a control that slides
// or fades in is whole and in place before a click. The tester's frames advance
// its own clock, so it takes no wall time.
func (h *harness) settleMotion() {
	h.t.Helper()
	for range 600 {
		h.tt.Frame()
		if !h.tt.FrameRequested() {
			return
		}
	}
	h.t.Fatalf("the window never stopped moving; texts=%q", h.tt.Texts())
}

func (h *harness) waitSynced() {
	h.t.Helper()
	h.waitFor("week synced", func() bool { return h.cal.status == statusUpToDate })
}

func (h *harness) click(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("click %q: %v; texts=%q", name, err, h.tt.Texts())
	}
	h.tt.Frame()
}

// clickButton clicks the button named name, not another element showing
// the same text.
func (h *harness) clickButton(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RoleButton, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

// clickEditorButton clicks the button named name inside the open event editor,
// not the one of the same name in the Calendar behind its scrim.
func (h *harness) clickEditorButton(name string) {
	h.t.Helper()
	panel := h.editorBounds()
	for _, info := range h.tt.AccessAll() {
		if info.Role != ui.RoleButton || info.Name != name {
			continue
		}
		b := info.Bounds
		if b.W > 0 && b.X >= panel.X && b.Y >= panel.Y && b.X+b.W <= panel.X+panel.W && b.Y+b.H <= panel.Y+panel.H {
			h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			h.tt.Frame()
			return
		}
	}
	h.t.Fatalf("the event editor has no button %q", name)
}

// editorBounds is the box of the open event editor.
func (h *harness) editorBounds() ui.Rect {
	h.t.Helper()
	if h.cal.composer == nil {
		h.t.Fatalf("no event editor is open; texts=%q", h.tt.Texts())
	}
	return h.mustHave(ui.RoleDialog, h.cal.composerLabel(h.cal.composer)).Bounds
}

func (h *harness) mustHave(role ui.AccessRole, name string) ui.AccessInfo {
	h.t.Helper()
	info, ok := h.tt.AccessByRole(role, name)
	if !ok {
		h.t.Fatalf("missing %v %q; texts=%q", role, name, h.tt.Texts())
	}
	return info
}

func TestLoadsSyncsAndShowsTheWeekInGridAndAgenda(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event card", func() bool { return h.tt.HasText("Synthetic standup") })

	h.mustHave(ui.RoleHeading, "Wednesday, January 9, today")
	h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	h.mustHave(ui.RoleSeparator, "Current time 10:00")
	h.mustHave(ui.RoleHeading, "January 7 – 13, 2030")
	if h.tt.HasText("Calendar is ready.") {
		t.Fatalf("a calendar that is fine says nothing; texts=%q", h.tt.Texts())
	}
	if h.cal.writeReadiness != appshared.CalendarWriteReady {
		t.Fatalf("writeReadiness = %v", h.cal.writeReadiness)
	}

	h.click("Agenda")
	if h.cal.Layout() != LayoutAgenda {
		t.Fatalf("layout = %v", h.cal.Layout())
	}
	h.mustHaveSelectable(ui.RoleList, "Events this week")
	h.mustHaveSelectable(ui.RoleListItem, "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup")
	if !h.tt.HasText("No events") {
		t.Fatal("empty days should say so")
	}
}

func TestWeekNavigationLoadsEachWeek(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	h.click("Next week")
	if h.cal.Period().Start() != date(2030, time.January, 14) {
		t.Fatalf("week = %v", h.cal.Period().Start())
	}
	h.waitSynced()
	if h.cal.showsToday() {
		t.Fatal("next week does not show today")
	}
	h.click("Go to today")
	if h.cal.Period().Start() != date(2030, time.January, 7) {
		t.Fatalf("Today week = %v", h.cal.Period().Start())
	}
	h.waitSynced()

	h.click("Next month")
	if !h.tt.HasText("February 2030") {
		t.Fatalf("mini month did not advance; texts=%q", h.tt.Texts())
	}
	h.click("Monday, February 18, 2030")
	if h.cal.Period().Start() != date(2030, time.February, 18) {
		t.Fatalf("mini month day week = %v", h.cal.Period().Start())
	}
	h.waitSynced()
	h.mustHave(ui.RoleButton, "Wednesday, February 20, 2030, in the shown week")
}

func TestAgendaKeyboardSelectsAndOpensEvents(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("a", "First", 9*time.Hour), h.event("b", "Second", 33*time.Hour))
	})
	h.waitSynced()
	h.cal.SetLayout(LayoutAgenda)
	h.tt.Frame()

	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, First")
	if key, _ := h.cal.selected.Get(); key.eventID.Value() != "event-a" {
		t.Fatalf("selected = %v", key.eventID.Value())
	}
	h.mustHave(ui.RoleRegion, "Event details")
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if key, _ := h.cal.selected.Get(); key.eventID.Value() != "event-b" {
		t.Fatalf("after Down selected = %v", key.eventID.Value())
	}
	h.tt.Key(0, ui.KeyHome)
	h.tt.Frame()
	if key, _ := h.cal.selected.Get(); key.eventID.Value() != "event-a" {
		t.Fatalf("after Home selected = %v", key.eventID.Value())
	}
	h.tt.Key(0, ui.KeyEnter)
	h.waitFor("edit dialog loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	if h.provider.Count("LoadVersionedEvent") != 1 {
		t.Fatalf("LoadVersionedEvent calls = %d", h.provider.Count("LoadVersionedEvent"))
	}
	h.mustHave(ui.RoleDialog, "")
}

func TestCreateEventSendsOnceAndShowsTheResult(t *testing.T) {
	gate := make(chan struct{})
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			<-gate
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()

	h.click("New event")
	h.mustHave(ui.RoleDialog, "")
	h.click("Create event")
	h.waitFor("validation", func() bool { return h.tt.HasText("Enter an event title.") })

	h.cal.composer.subject = "Synthetic planning"
	h.click("Create event")
	h.waitFor("creating", func() bool { return h.tt.HasText("Creating event…") })
	if h.cal.CanNavigateAway() {
		t.Fatal("must not navigate away while the creation is in flight")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer == nil {
		t.Fatal("Escape closed the dialog during a write")
	}
	h.mustHave(ui.RoleDialog, "")
	close(gate)
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if !h.cal.CanNavigateAway() || h.provider.Count("CreateEvent") != 1 {
		t.Fatalf("CanNavigateAway=%v CreateEvent=%d", h.cal.CanNavigateAway(), h.provider.Count("CreateEvent"))
	}
	h.click("Done")
	h.waitFor("created event shown", func() bool { return h.tt.HasText("Synthetic planning") })
}

func TestUnknownCreationIsRecoveredWithoutResending(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
		}
	})
	h.waitSynced()
	h.click("New event")
	h.cal.composer.subject = "Synthetic retry"
	h.click("Create event")
	h.waitFor("unresolved", func() bool {
		return h.tt.HasText("It's still unclear whether this event exists. Check again later.")
	})
	h.click("Cancel")
	h.waitFor("pending banner", func() bool { return h.cal.pendingCreation.IsSome() })
	h.waitFor("pending banner text", func() bool {
		return h.tt.HasText("Saved event draft: Synthetic retry. This event may already exist. Check its status first.")
	})

	h.click("Check event status…")
	h.mustHave(ui.RoleDialog, "")
	h.clickButton("Check event status")
	h.waitFor("recovered", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if h.provider.Count("CreateEvent") != 1 || h.provider.Count("RecoverEventCreation") != 1 {
		t.Fatalf("CreateEvent=%d RecoverEventCreation=%d", h.provider.Count("CreateEvent"), h.provider.Count("RecoverEventCreation"))
	}
	h.click("Done")
	h.waitFor("banner cleared", func() bool { return !h.cal.pendingCreation.IsSome() })
}

func TestRejectedSavedCreationIsCleared(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		creation := applicationtest.Creation(h.view, "Synthetic rejected")
		h.cache.SeedPendingCreation(domaincalendar.RejectedEventCreation(creation))
	})
	h.waitSynced()
	h.waitFor("banner", func() bool { return h.tt.HasText("Clear rejected draft…") })
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "New event"); ok {
		t.Fatal("a saved creation replaces the New event command")
	}
	h.click("Clear rejected draft…")
	h.click("Clear rejected draft")
	h.waitFor("cleared", func() bool {
		return h.tt.HasText("The calendar server rejected this event. Correct the details and submit a new event.")
	})
	if _, ok := h.cache.Pending(); ok {
		t.Fatal("rejected creation is still pending")
	}
	if h.provider.Count("CreateEvent")+h.provider.Count("RecoverEventCreation") != 0 {
		t.Fatal("clearing a rejected creation must not contact the provider")
	}
}

func TestEditAndChangedEventRequireAccountSync(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("e", "Synthetic review", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic review") })

	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic review")
	h.click("Edit…")
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.click("Save changes")
	h.waitFor("no changes", func() bool {
		return h.tt.HasText("Change the title, time, reminder, online meeting, or attendees before saving.")
	})

	h.cal.composer.subject = "Synthetic review (moved)"
	h.click("Save changes")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	h.click("Done")
	h.waitFor("renamed", func() bool { return h.tt.HasText("Synthetic review (moved)") })

	h.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventChanged
	}
	h.click("Edit…")
	h.waitFor("loaded again", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.cal.composer.subject = "Synthetic conflict"
	h.click("Save changes")
	h.waitFor("conflict", func() bool { return h.cal.composer.phase == phaseUpdateFailed })
	if h.cal.writeReadiness != appshared.CalendarAccountSyncRequired {
		t.Fatalf("writeReadiness = %v", h.cal.writeReadiness)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Save changes"); ok {
		t.Fatal("a changed event must not be saved again")
	}
	h.click("Cancel")
	h.waitFor("sync notice", func() bool {
		return h.tt.HasText("Sync your calendar before making changes.")
	})
	if h.cal.canCreate() {
		t.Fatal("writes stay blocked until the account syncs")
	}
}

func TestDeleteAsksForConfirmationAndDeletesOnce(t *testing.T) {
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
	if h.provider.Count("DeleteEvent") != 1 {
		t.Fatalf("DeleteEvent calls = %d", h.provider.Count("DeleteEvent"))
	}
	h.click("Done")
	h.waitFor("event removed", func() bool { return !h.tt.HasText("Synthetic obsolete") })
}

func TestViewOnlyAccountHasNoWriteActions(t *testing.T) {
	h := newHarness(t, domainaccount.ViewOnlyCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("v", "Synthetic readonly", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic readonly") })
	if info := h.mustHave(ui.RoleButton, "New event"); !info.Disabled {
		t.Fatal("New event must be disabled without the create capability")
	}
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic readonly")
	h.mustHave(ui.RoleRegion, "Event details")
	for _, name := range []string{"Edit…", "Delete…"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); ok {
			t.Fatalf("%s offered to a view-only account", name)
		}
	}
	h.cal.OpenCreateComposer()
	if h.cal.composer != nil {
		t.Fatal("OpenCreateComposer bypassed the capability gate")
	}
}

func TestAccessDeniedOffersCalendarPermissionReview(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appshared.ErrAccessDenied
		}
	})
	h.waitSynced()
	h.click("New event")
	h.cal.composer.subject = "Synthetic denied"
	h.click("Create event")
	h.waitFor("review offer", func() bool { return h.tt.HasText(permissionReview) })
	// The offer slides in, and a click on its middle finds it covered until it stops.
	h.settleMotion()
	h.click(permissionReview)
	if len(h.permissions) != 1 || h.permissions[0] != appaccount.PermissionCalendarReadWrite {
		t.Fatalf("permission requests = %v", h.permissions)
	}
}

func TestWriteDeniedOffersPermissionReviewOnlyWhenAccountCanReview(t *testing.T) {
	graph := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()).
		WithWritePermissionReview()
	ews := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, tc := range []struct {
		name       string
		caps       domainaccount.Capabilities
		kind       appaccount.ProviderKind
		wantReview bool
	}{
		{"graph", graph, appaccount.ProviderMicrosoftGraph, true},
		{"ews", ews, appaccount.ProviderExchangeEws, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWithAccount(t, tc.caps, func(h *harness) {
				h.account.ProviderKind = tc.kind
				h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
					return domaincalendar.Occurrence{}, appshared.ErrAccessDenied
				}
			})
			h.waitSynced()
			h.click("New event")
			h.cal.composer.subject = "Synthetic denied"
			h.click("Create event")
			h.waitFor("denied status", func() bool {
				return h.tt.HasText("The calendar server denied access to check this event's status.")
			})

			if got := h.tt.HasText(permissionReview); got != tc.wantReview {
				t.Fatalf("review action shown = %v, want %v", got, tc.wantReview)
			}
			if tc.wantReview {
				return
			}
			for _, text := range h.tt.Texts() {
				for _, banned := range []string{"Calendars.ReadWrite", "Microsoft", "consent policy", "Review the requested"} {
					if strings.Contains(text, banned) {
						t.Fatalf("EWS denial copy %q contains %q", text, banned)
					}
				}
			}
		})
	}
}

func TestSyncDeniedOffersPermissionGuidanceOnlyWhenAccountCanReview(t *testing.T) {
	graph := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()).
		WithWritePermissionReview()
	ews := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, tc := range []struct {
		name string
		caps domainaccount.Capabilities
		kind appaccount.ProviderKind
		want string
	}{
		{"graph", graph, appaccount.ProviderMicrosoftGraph,
			"The calendar server denied calendar access. Review the requested calendar permission or your organization's consent policy."},
		{"ews", ews, appaccount.ProviderExchangeEws,
			"The calendar server denied calendar access. Check that this account is allowed to read this calendar."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWithAccount(t, tc.caps, func(h *harness) {
				h.account.ProviderKind = tc.kind
				h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrAccessDenied}}
			})
			h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
			h.mustHave(ui.RoleAlert, tc.want)
		})
	}
}

func TestSyncFailureKeepsCachedEventsAndExplains(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}
	})
	h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
	h.mustHave(ui.RoleAlert, "The calendar service is unavailable. Check your connection and sync again.")
	if h.cal.canCreate() {
		t.Fatal("a failed first sync leaves the week unready for writes")
	}
}

func TestRejectedSyncPositionOffersOneRebuildAndKeepsTheWeekVisible(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("old", "Synthetic saved", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("saved event", func() bool { return h.tt.HasText("Synthetic saved") })

	h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrDeltaCursorRejected}}
	h.clickButton("Sync")
	h.waitFor("rejection", func() bool { return h.cal.status == statusFailed })
	h.mustHave(ui.RoleAlert, "Showing saved events. The calendar server rejected this week's saved sync position. "+
		"Rebuild the week to download it again.")
	if h.tt.HasText("Check your connection") {
		t.Fatalf("a rejected sync position reads as a connection problem; texts=%q", h.tt.Texts())
	}
	h.mustHave(ui.RoleButton, "Rebuild this week")
	if !h.tt.HasText("Synthetic saved") {
		t.Fatal("the saved event disappeared after the rejection")
	}

	// A failed rebuild keeps the saved week and offers nothing automatic.
	h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}
	h.clickButton("Rebuild this week")
	h.waitFor("failed rebuild", func() bool {
		return h.cal.status == statusFailed && h.tt.HasText("The calendar service is unavailable")
	})
	if !h.tt.HasText("Synthetic saved") {
		t.Fatal("the saved event disappeared after a failed rebuild")
	}

	h.seedDelta(h.event("fresh", "Synthetic rebuilt", 11*time.Hour))
	h.clickButton("Sync")
	h.waitSynced()
	h.waitFor("rebuilt event", func() bool { return h.tt.HasText("Synthetic rebuilt") })
	if h.tt.HasText("Synthetic saved") {
		t.Fatal("the replaced event is still shown")
	}
}

func TestRebuildIsOnlyOfferedForARejectedSyncPosition(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}
	})
	h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Rebuild this week"); ok {
		t.Fatal("rebuild offered for a connection failure")
	}
}

func TestCloseCancelsWorkAndDropsResults(t *testing.T) {
	release := make(chan struct{})
	var loads atomic.Int32
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("c", "Synthetic close", 9*time.Hour))
		h.provider.LoadFn = func(event domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error) {
			loads.Add(1)
			<-release
			return applicationtest.Versioned(event), nil
		}
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic close") })
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic close")
	h.click("Edit…")
	h.waitFor("load started", func() bool { return loads.Load() == 1 })

	h.cal.Close()
	if h.cal.ctx.Err() == nil {
		t.Fatal("Close did not cancel the view's context")
	}
	close(release)
	done := make(chan struct{})
	go func() { h.cal.workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("workers still running after Close")
	}
	h.tt.Frame()
	if h.cal.composer.phase != phaseLoading {
		t.Fatalf("a result applied after Close: phase = %v", h.cal.composer.phase)
	}
	h.cal.Refresh()
	if h.cal.status.active() {
		t.Fatal("a closed view started a refresh")
	}
}

func TestPostUIOptionRunsUpdates(t *testing.T) {
	var mu sync.Mutex
	var queued []func()
	clock := components.ClockAt(time.UTC, now)
	id := applicationtest.AccountID("calendar")
	profile, _ := domainaccount.NewProfile(id, domainaccount.Identity{DisplayName: "Synthetic"},
		domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()))
	workflow := appcalendar.NewCalendarWorkflow(id, applicationtest.NewCalendarProvider(),
		applicationtest.NewCalendarCache(id), appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	v := NewView(Options{
		Account:  appaccount.ConnectedAccount{Profile: profile},
		Workflow: workflow,
		Clock:    &clock,
		PostUI: func(fn func()) {
			mu.Lock()
			queued = append(queued, fn)
			mu.Unlock()
		},
	})
	defer v.Close()
	// The first build reads the region and starts the load.
	newTester(t, func() {
		installTheme()
		v.BuildContent(expanded)
	}, 1400, 900)
	deadline := time.Now().Add(2 * time.Second)
	for v.status != statusUpToDate && time.Now().Before(deadline) {
		mu.Lock()
		run := queued
		queued = nil
		mu.Unlock()
		for _, fn := range run {
			fn()
		}
		time.Sleep(time.Millisecond)
	}
	if v.status != statusUpToDate {
		t.Fatalf("status = %v", v.status)
	}
	v.workers.Wait()
}

func TestGridAllDayAndTimedEventCardsRenderWithoutLabelCollision(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		wedDate := h.view.Range().StartDate()
		wedStart := wedDate.MidnightUTC().Add(48 * time.Hour)
		thuEnd := wedStart.Add(24 * time.Hour)
		var allDayTime domaincalendar.OccurrenceTimePatch
		allDayTime.SetStart(wedStart)
		allDayTime.SetEnd(thuEnd)
		allDayTime.SetIsAllDay(true)
		var allDayPatch domaincalendar.OccurrencePatch
		allDayPatch.SetSubject(domainshared.Some("Release Prep"))
		allDayPatch.SetTime(allDayTime)
		allDayEvent := applicationtest.Must(allDayPatch.NewOccurrence(h.view, applicationtest.Must(domainshared.NewEventID("all-day-1"))))

		timedEvent := h.event("timed-1", "Team Standup", 9*time.Hour)
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			return appcalendar.SnapshotResponse{
				Occurrences: []domaincalendar.Occurrence{allDayEvent, timedEvent},
			}, nil
		}
	})
	h.waitSynced()

	// The all-day chip should not repeat "All day" next to "Release Prep", while
	// keeping "All day" on the left axis and in the button's accessible label.
	if !h.tt.HasText("Release Prep") || !h.tt.HasText("Team Standup") {
		t.Fatalf("missing expected grid event titles; texts=%q", h.tt.Texts())
	}
	h.mustHave(ui.RoleButton, "Wednesday, January 9, All day, Release Prep")
	var allDayTexts int
	for _, text := range h.tt.Texts() {
		if text == "All day" {
			allDayTexts++
		}
	}
	if allDayTexts != 1 {
		t.Fatalf("expected \"All day\" text only once (axis label) in Grid layout, got %d; texts=%q", allDayTexts, h.tt.Texts())
	}
}

func TestUnknownCreationCopyIsProviderNeutral(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind appaccount.ProviderKind
	}{
		{"graph", appaccount.ProviderMicrosoftGraph},
		{"ews", appaccount.ProviderExchangeEws},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.account.ProviderKind = tc.kind
				h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
					return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
				}
			})
			h.waitSynced()
			h.click("New event")
			h.cal.composer.subject = "Synthetic neutral"
			h.click("Create event")
			h.waitFor("neutral unresolved copy", func() bool {
				return h.tt.HasText("It's still unclear whether this event exists. Check again later.")
			})
			if h.tt.HasText("Microsoft") {
				t.Fatal("copy names Microsoft for a " + tc.name + " account")
			}
		})
	}
}

func TestAShortEventPutsItsTimeBesideItsTitleAndALongerOneBelow(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, scale := range []float32{1, 1.5} {
		h := newHarnessSized(t, regionDE, account, 1600, 900,
			ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}}, func(h *harness) {
				start := h.view.Range().Start().Add(9*time.Hour + 30*time.Minute)
				h.seedDelta(
					applicationtest.Occurrence(h.view, "short", "Call", start, start.Add(15*time.Minute)),
					applicationtest.Occurrence(h.view, "long", "Plan", start.Add(time.Hour), start.Add(2*time.Hour)),
				)
			})
		h.waitSynced()
		h.waitFor("event cards", func() bool { return h.tt.HasText("Call") })
		find := func(text string) ui.Rect {
			r, ok := h.tt.Find(text)
			if !ok {
				t.Fatalf("%vx: nothing shows %q; texts=%q", scale, text, h.tt.Texts())
			}
			return r
		}

		card := find("Monday, January 7, 09:30 UTC–09:45 UTC, Call")
		title, when := find("Call"), find("09:30")
		if when.Y != title.Y || when.X < title.X+title.W {
			t.Errorf("%vx: the short event's time %+v is not beside its title %+v", scale, when, title)
		}
		for name, r := range map[string]ui.Rect{"title": title, "time": when} {
			if above, below := r.Y-card.Y, card.Y+card.H-(r.Y+r.H); above < theme.SpaceXXS || below < theme.SpaceXXS {
				t.Errorf("%vx: the short event's %s has %v above and %v below in its block", scale, name, above, below)
			}
		}

		card = find("Monday, January 7, 10:30 UTC–11:30 UTC, Plan")
		title, when = find("Plan"), find("10:30 – 11:30")
		if when.Y < title.Y+title.H || when.X != title.X {
			t.Errorf("%vx: the hour-long event's time %+v is not below its title %+v", scale, when, title)
		}
		if above := title.Y - card.Y; above < theme.SpaceXXS {
			t.Errorf("%vx: the hour-long event's title has only %v above it in its block", scale, above)
		}
		if when.Y+when.H > card.Y+card.H {
			t.Errorf("%vx: the hour-long event's time %+v runs out of its block %+v", scale, when, card)
		}
	}
}
