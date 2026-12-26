package workspace

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	uicalendar "einfach-mail/internal/ui/calendar"
	"einfach-mail/internal/ui/components"
	uicontacts "einfach-mail/internal/ui/contacts"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

// newPreviewCalendarWorkspace opens the offline preview on Calendar with the
// real Calendar, Mail and Address Book views, so the event editor and the
// destinations around it are the ones the app shows.
func newPreviewCalendarWorkspace(t *testing.T) (*Workspace, *ui.Tester) {
	t.Helper()
	w := NewPreviewWorkspace(PreviewOptions{
		Scenario:           PreviewFullAccess,
		InitialDestination: DestinationCalendar,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uimail.NewView(uimail.Options{
				Account:            args.Account,
				Workflow:           args.Session.Mail(),
				RequestPermission:  args.RequestPermission,
				PostUI:             args.PostUI,
				SetUnread:          args.SetUnread,
				PopoutHost:         args.PopoutHost,
				Covered:            args.Covered,
				InitialComposeTo:   args.InitialComposeTo,
				BuildSidebarToggle: args.BuildSidebarToggle,
				CloseDrawer:        args.CloseDrawer,
			})
		},
		ContactsViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uicontacts.NewView(uicontacts.Options{
				Account:            args.Account,
				Workflow:           args.Session.Mail(),
				PostUI:             args.PostUI,
				BuildSidebarToggle: args.BuildSidebarToggle,
				CloseDrawer:        args.CloseDrawer,
				OnComposeTo:        args.ComposeTo,
			})
		},
		CalendarViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uicalendar.NewView(uicalendar.Options{
				Account:            args.Account,
				Workflow:           args.Session.Calendar(),
				RequestPermission:  args.RequestPermission,
				PostUI:             args.PostUI,
				BuildSidebarToggle: args.BuildSidebarToggle,
				CloseDrawer:        args.CloseDrawer,
			})
		},
	})
	tt := newTester(t, w.Build, 1280, 800)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationCalendar && tt.HasText("New event") }, "Calendar open")
	return w, tt
}

// TestAnEventEditorLeavesTheRailsDestinationsClickable pins the normal way out
// of an open editor: a click on a rail destination, while the event stays open.
func TestAnEventEditorLeavesTheRailsDestinationsClickable(t *testing.T) {
	w, tt := newPreviewCalendarWorkspace(t)
	if err := tt.Click("New event"); err != nil {
		t.Fatalf("click New event: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Starts date") }, "the event editor")

	if err := tt.Click("Mail"); err != nil {
		t.Fatalf("the open event editor blocks the rail's Mail destination: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Mail")
	if w.kept[DestinationCalendar] == nil {
		t.Error("the event editor was not kept hidden when Mail showed")
	}
}

const typedEvent = "Synthetic planning"

// openTypedEvent opens the editor of a new event and types a title into it.
func openTypedEvent(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("New event"); err != nil {
		t.Fatalf("click New event: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.Focused("Title") }, "the focus in the event editor")
	tt.Type(typedEvent)
	requireFieldValue(t, tt, "Title", typedEvent)
}

// requireTypedEventKept requires the editor to show what was typed.
func requireTypedEventKept(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Starts date") }, "the event editor")
	requireFieldValue(t, tt, "Title", typedEvent)
}

func TestLeavingAnOpenEventEditorByTheRailKeepsWhatWasTyped(t *testing.T) {
	for _, away := range []struct {
		rail string
		dest Destination
	}{{"Mail", DestinationMail}, {"Address Book", DestinationAddressBook}} {
		t.Run(away.rail, func(t *testing.T) {
			w, tt := newPreviewCalendarWorkspace(t)
			openTypedEvent(t, tt)

			if err := tt.Click(away.rail); err != nil {
				t.Fatalf("the open event editor blocks the rail's %s: %v", away.rail, err)
			}
			waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == away.dest }, away.rail)
			if tt.HasText("Starts date") {
				t.Fatal("the event editor shows over " + away.rail)
			}

			if err := tt.Click("Calendar"); err != nil {
				t.Fatalf("click Calendar: %v", err)
			}
			waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationCalendar }, "Calendar")
			requireTypedEventKept(t, tt)
		})
	}
}

func TestTheDestinationShortcutsLeaveAnOpenEventEditorAndComeBack(t *testing.T) {
	w, tt := newPreviewCalendarWorkspace(t)
	openTypedEvent(t, tt)

	for _, step := range []struct {
		key  ui.Key
		dest Destination
	}{
		{ui.Key1, DestinationMail},
		{ui.Key2, DestinationCalendar},
		{ui.Key3, DestinationAddressBook},
		{ui.Key2, DestinationCalendar},
	} {
		tt.Key(ui.Cmd, step.key)
		waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == step.dest }, step.dest.String())
	}
	requireTypedEventKept(t, tt)
}

func TestAPressOnTheDimmedCalendarKeepsTheEventWhileTheRailStaysUsable(t *testing.T) {
	w, tt := newPreviewCalendarWorkspace(t)
	openTypedEvent(t, tt)
	panel, ok := tt.AccessByRole(ui.RoleDialog, "New event")
	if !ok {
		t.Fatalf("no event editor; texts=%q", tt.Texts())
	}

	if err := tt.Click("Sync"); err == nil {
		t.Error("the Calendar's own Sync still takes a click under the scrim")
	}
	tt.ClickAt(ui.Point{X: panel.Bounds.X - 12, Y: panel.Bounds.Y + 40})
	tt.Frame()
	requireTypedEventKept(t, tt)

	if err := tt.Click("Address Book"); err != nil {
		t.Fatalf("the rail stopped working after a press on the scrim: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationAddressBook }, "Address Book")
}

func TestEscapeLeavesAnEventEditorOpenWhileTheFocusIsInTheRail(t *testing.T) {
	_, tt := newPreviewCalendarWorkspace(t)
	openTypedEvent(t, tt)

	if err := tt.Focus("Mail"); err != nil {
		t.Fatalf("focus the rail's Mail: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	requireTypedEventKept(t, tt)

	if err := tt.Focus("Title"); err != nil {
		t.Fatalf("focus the title: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	waitWorkspaceUntil(t, tt, func() bool { return !tt.HasText("Starts date") }, "the editor to close")
}

func TestTheWindowCloseQuestionNamesAnEventFromMailAndFromCalendar(t *testing.T) {
	w, tt := newPreviewCalendarWorkspace(t)
	closes := 0
	w.controls.Close = func() { closes++ }
	openTypedEvent(t, tt)

	for _, where := range []struct {
		name string
		show func()
	}{
		{"on Calendar", func() {}},
		{"hidden by Mail", func() {
			if err := tt.Click("Mail"); err != nil {
				t.Fatalf("click Mail: %v", err)
			}
			waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Mail")
		}},
	} {
		where.show()
		if !w.ShouldConfirmWindowClose() {
			t.Fatalf("%s: the event editor holds input but closing would not ask", where.name)
		}
		w.AskWindowClose()
		tt.Frame()
		dialog, ok := tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
		if !ok || dialog.Description != components.UnsavedEventNotice {
			t.Fatalf("%s: close question = %+v (shown %t), want it to name the event", where.name, dialog, ok)
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatalf("%s: click Cancel: %v", where.name, err)
		}
		settleCloseDialog(tt)
		if tt.HasText(windowCloseHeadingText) || closes != 0 {
			t.Fatalf("%s: Cancel left the question open or closed the window %d times", where.name, closes)
		}
	}

	if err := tt.Click("Calendar"); err != nil {
		t.Fatalf("click Calendar: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationCalendar }, "Calendar")
	requireTypedEventKept(t, tt)
}

func TestTheEventEditorFitsBesideTheRailInANarrowWindowAndWithTheSidebarHidden(t *testing.T) {
	t.Run("narrow window with the drawer", func(t *testing.T) {
		w, tt, _ := newPaneWorkspace(t, DestinationCalendar, 640, 720)
		openDrawerAt(t, tt, "New event")
		requireDrawerClosed(t, tt)
		requireEditorBesideRail(t, tt, 640)

		if err := tt.Click("Mail"); err != nil {
			t.Fatalf("the rail is covered by the editor: %v", err)
		}
		waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Mail")
	})

	t.Run("sidebar hidden", func(t *testing.T) {
		w, tt := newPreviewCalendarWorkspace(t)
		openTypedEvent(t, tt)
		w.ToggleSidebar()
		tt.Advance(time.Second)
		if _, shown := tt.AccessByRole(ui.RoleRegion, "Calendar navigation"); shown {
			t.Fatal("the sidebar did not hide")
		}
		requireEditorBesideRail(t, tt, 1280)
		requireTypedEventKept(t, tt)
	})
}

// requireEditorBesideRail requires the editor to lie in the window, right of
// the navigation rail, and its Create event button to be whole.
func requireEditorBesideRail(t *testing.T, tt *ui.Tester, width float32) {
	t.Helper()
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Create event") }, "the event editor")
	panel, ok := tt.AccessByRole(ui.RoleDialog, "New event")
	if !ok {
		t.Fatalf("no event editor; texts=%q", tt.Texts())
	}
	rail, ok := tt.AccessByRole(ui.RoleNavigation, "Destinations")
	if !ok {
		t.Fatalf("no rail; texts=%q", tt.Texts())
	}
	b := panel.Bounds
	if b.X < rail.Bounds.X+rail.Bounds.W || b.X+b.W > width {
		t.Errorf("the editor %v is not between the rail %v and the window's edge %v", b, rail.Bounds, width)
	}
	create, _ := tt.AccessByRole(ui.RoleButton, "Create event")
	if c := create.Bounds; c.X < b.X || c.X+c.W > b.X+b.W || c.Y+c.H > b.Y+b.H {
		t.Errorf("Create event %v is clipped by the editor %v", c, b)
	}
}
