package calendar

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// These tests drive the editor's own controls, so a control that stops writing
// to the form shows up as a change in what is sent.

// openPicker presses the control that opens a calendar or a list.
func (h *harness) openPicker(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RolePopUpButton, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func (h *harness) pickDay(button, day string) {
	h.t.Helper()
	h.openPicker(button)
	b := h.mustHave(ui.RoleButton, day).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func (h *harness) stepTime(group string, steps int) {
	h.t.Helper()
	b := h.mustHave(ui.RoleStepper, group+" hours").Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	for range steps {
		h.tt.Key(0, ui.KeyUp)
	}
	h.tt.Frame()
}

func (h *harness) chooseOption(picker, option string) {
	h.t.Helper()
	h.openPicker(picker)
	for _, info := range h.tt.AccessAll() {
		if info.Name == option && info.Role != ui.RoleText {
			b := info.Bounds
			h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			h.tt.Frame()
			return
		}
	}
	h.t.Fatalf("no option %q; texts=%q", option, h.tt.Texts())
}

func TestANewEventSendsWhatItsControlsShow(t *testing.T) {
	var sent []domaincalendar.EventCreation
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			sent = append(sent, creation)
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)

	h.tt.Type("Synthetic planning")
	h.pickDay("Starts date", "8 January 2030")
	h.pickDay("Ends date", "8 January 2030")
	h.stepTime("Starts time", 1)
	h.stepTime("Ends time", 2)
	h.chooseOption("Reminder", reminderLeadLabel(15))
	h.clickSwitch("Online meeting")
	b := h.mustHave(ui.RoleTextField, "Attendee email address").Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Type("ada@example.test")
	optional := h.mustHave(ui.RoleRadio, "Optional").Bounds
	h.tt.ClickAt(ui.Point{X: optional.X + optional.W/2, Y: optional.Y + optional.H/2})
	h.tt.Frame()
	h.clickButton("Add attendee")

	h.click("Create event")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Send invitations?") })
	h.click("Send invitations")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if len(sent) != 1 {
		t.Fatalf("CreateEvent calls = %d, want 1", len(sent))
	}

	draft := sent[0].Draft()
	zone := h.cal.period.Zone()
	start, end, _ := draft.Time().Timed()
	wantStart := time.Date(2030, time.January, 8, 10, 0, 0, 0, zone)
	wantEnd := time.Date(2030, time.January, 8, 11, 30, 0, 0, zone)
	if draft.Subject() != "Synthetic planning" || !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Errorf("sent %q from %v to %v, want from %v to %v", draft.Subject(), start, end, wantStart, wantEnd)
	}
	if draft.Reminder() != domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(15))) {
		t.Errorf("reminder = %v", draft.Reminder())
	}
	if draft.OnlineMeeting().Kind() != domaincalendar.OnlineMeetingOn {
		t.Errorf("online meeting = %v", draft.OnlineMeeting().Kind())
	}
	attendees := draft.Attendees()
	if len(attendees) != 1 || attendees[0].Address().Value() != "ada@example.test" || attendees[0].Type() != domaincalendar.AttendeeOptional {
		t.Errorf("attendees = %v", attendees)
	}
}

func (h *harness) typeInto(role ui.AccessRole, name, text string) {
	h.t.Helper()
	b := h.mustHave(role, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type(text)
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
}

func (h *harness) toggle(role ui.AccessRole, name string) {
	h.t.Helper()
	b := h.mustHave(role, name).Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func TestAnEditSendsWhatItsControlsShow(t *testing.T) {
	var sent []domaincalendar.EventUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDeltaWithDetails("e", "Synthetic review", 15, domaincalendar.OnlineMeetingProviderTeamsForBusiness)
		h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			sent = append(sent, update)
			return applicationtest.UpdatedOccurrence(update), nil
		}
	})
	h.openEditor("Synthetic review")

	h.typeInto(ui.RoleTextField, "Title", "Synthetic review moved")
	h.stepTime("Starts time", 1)
	h.stepTime("Ends time", 1)
	h.chooseOption("Reminder", reminderLeadLabel(60))
	h.click("Save changes")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(sent) != 1 {
		t.Fatalf("UpdateEvent calls = %d, want 1", len(sent))
	}

	draft := sent[0].Draft()
	zone := h.cal.period.Zone()
	start, end, _ := draft.Time().Timed()
	wantStart := time.Date(2030, time.January, 7, 10, 0, 0, 0, zone)
	wantEnd := time.Date(2030, time.January, 7, 11, 0, 0, 0, zone)
	if draft.Subject() != "Synthetic review moved" || !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Errorf("sent %q from %v to %v, want from %v to %v", draft.Subject(), start, end, wantStart, wantEnd)
	}
	if draft.Reminder() != domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(60))) {
		t.Errorf("reminder = %v", draft.Reminder())
	}
	if kind := draft.OnlineMeeting().Kind(); kind != 0 {
		t.Errorf("an untouched online meeting was sent as %v", kind)
	}
}

func TestASeriesEditSendsTheRepeatItsControlsShow(t *testing.T) {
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

	h.typeInto(ui.RoleTextField, "Every", "2")
	h.toggle(ui.RoleCheckBox, "Fri")
	h.chooseOption("Until", endsAfter)
	h.typeInto(ui.RoleTextField, "Number of times", "6")
	h.click("Save changes")
	h.waitFor("saved", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 {
		t.Fatalf("UpdateSeries calls = %d, want 1", len(updates))
	}

	recurrence := updates[0].Draft().Recurrence()
	pattern, span := recurrence.Pattern(), recurrence.Range()
	occurrences, _ := span.Occurrences()
	if pattern.Type() != domaincalendar.RecurrenceWeekly || pattern.Interval() != 2 ||
		span.Type() != domaincalendar.RecurrenceRangeNumbered || occurrences != 6 {
		t.Fatalf("recurrence = %+v %+v", pattern, span)
	}
	if days := pattern.DaysOfWeek(); !slices.Contains(days, time.Friday) {
		t.Errorf("days = %v, want Friday among them", days)
	}
}

func TestDatePickerOpensOnEnterOrDownAndTheArrowKeysPick(t *testing.T) {
	for name, open := range map[string]ui.Key{"Enter": ui.KeyEnter, "Down": ui.KeyDown} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.waitSynced()
			h.click("New event")
			before := h.cal.composer.start
			if err := h.tt.Focus("Starts date"); err != nil {
				t.Fatal(err)
			}
			h.tt.Key(0, open)
			h.tt.Key(0, ui.KeyRight)
			h.tt.Key(0, ui.KeyEnter)
			h.tt.Frame()
			if got := h.cal.composer.start; !got.Equal(before.AddDate(0, 0, 1)) {
				t.Fatalf("start = %v, want the day after %v", got, before)
			}
		})
	}
}

func TestFailedSubmitFocusesTheRowThatSaysWhyAndShowsIt(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()).WithWritePermissionReview()
	h := newHarnessSized(t, regionDE, account, 1400, 480, ui.TesterOptions{}, nil)
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	// The last control of the form scrolls it to the bottom, away from the title.
	if err := h.tt.Focus("Attendee email address"); err != nil {
		t.Fatal(err)
	}
	if h.tt.Focused("Title") {
		t.Fatal("the title still has the focus")
	}

	h.click("Create event")
	h.waitFor("message", func() bool { return h.tt.HasText("Enter an event title.") })
	if !h.tt.Focused("Title") {
		t.Fatal("a refused submit did not focus the title")
	}
	if title := h.mustHave(ui.RoleTextField, "Title").Bounds; title.Y < 0 {
		t.Fatalf("the title is scrolled out of view at y = %.0f", title.Y)
	}
}

func TestRepeatNumberTakesOnlyWhatTheDomainAccepts(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
	})
	h.openSeriesDialog()
	h.chooseScopeButton("Entire series")

	for _, tc := range []struct {
		typed string
		want  float64
	}{
		{"1000", 1},
		{"999", 999},
		{"0", 999},
		{"2", 2},
		{"abc", 2},
	} {
		h.typeInto(ui.RoleTextField, "Every", tc.typed)
		if got := h.cal.composer.repeat.interval; got != tc.want {
			t.Fatalf("after typing %q the interval is %v, want %v", tc.typed, got, tc.want)
		}
	}
}

func TestWeekdayPillsStartWhereTheWeekStarts(t *testing.T) {
	for name, tc := range map[string]struct {
		region i18n.Region
		want   []string
	}{
		"monday": {regionDE, []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}},
		"sunday": {regionUS, []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}},
	} {
		t.Run(name, func(t *testing.T) {
			account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()).WithWritePermissionReview()
			h := newHarnessInRegion(t, tc.region, account, nil)
			h.waitSynced()
			h.click("New event")
			h.chooseOption("Repeat", repeatWeekly)
			previous := float32(-1)
			for _, day := range tc.want {
				x := h.mustHave(ui.RoleCheckBox, day).Bounds.X
				if x <= previous {
					t.Fatalf("%s is not after the pill before it; want the order %v", day, tc.want)
				}
				previous = x
			}
		})
	}
}

func TestAnAttendeeChipShowsItsAddressInATooltip(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.change(func() {
		h.cal.composer.attendees.input = "ada@example.test"
		h.cal.composer.attendees.add(h.cal.ownAddresses())
	})
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleGroup && strings.Contains(info.Name, "ada@example.test") {
			if info.Description != "ada@example.test" {
				t.Fatalf("tooltip = %q, want the address", info.Description)
			}
			return
		}
	}
	t.Fatalf("no chip for the attendee; texts=%q", h.tt.Texts())
}

// The editor's and the response's switches are the Settings switch: a 40 by 24
// track, not the stock 36 by 20 one.
func TestEveryCalendarSwitchIsTheSharedFortyByTwentyFourTrack(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	for _, name := range []string{"All day", "Online meeting"} {
		if b := h.mustHave(ui.RoleSwitch, name).Bounds; b.W != 40 || b.H != 24 {
			t.Errorf("%s is %vx%v, want 40x24", name, b.W, b.H)
		}
	}
	h.click("Cancel")
	h.openResponse(t, "Accept")
	if b := h.mustHave(ui.RoleSwitch, "Tell organizer").Bounds; b.W != 40 || b.H != 24 {
		t.Errorf("Tell organizer is %vx%v, want 40x24", b.W, b.H)
	}
}

// inkWidth is how far apart the first and last marks inside r are, against
// the color at its top left corner.
func (h *harness) inkWidth(r ui.Rect) float32 {
	img := h.tt.Image()
	bg := pixelOf(img, r.X+1, r.Y+1)
	first, last := float32(-1), float32(-1)
	for x := r.X + 1; x < r.X+r.W-1; x++ {
		for y := r.Y + 1; y < r.Y+r.H-1; y++ {
			if pixelOf(img, x, y) != bg {
				if first < 0 {
					first = x
				}
				last = x
				break
			}
		}
	}
	return last - first
}

// The design's attendee entry is set in 14 px, as are the other rows' texts. At
// 13 px the same placeholder is about 7 percent narrower, 126 against 136.
func TestTheAttendeePlaceholderIsSetIn14Pixels(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	field := h.mustHave(ui.RoleTextField, "Attendee email address").Bounds
	got := h.inkWidth(field)
	if got < 131 {
		t.Errorf("the placeholder is %.0f px wide, which is a 13 px text", got)
	}
}
