package workspace

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

func TestMailPaneReadsTheLiveNotificationSetting(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	var got FeatureViewArgs
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		got = args
		return &testFeaturePane{name: "mail", args: args}
	}
	tt := newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return got.NotificationMode != nil }, "Mail pane open")

	for _, step := range []struct {
		pref uisettings.NotificationPreference
		want appmail.NotificationDetail
	}{
		{uisettings.NotificationPrivate, appmail.NotificationPrivate},
		{uisettings.NotificationSenderAndSubject, appmail.NotificationSenderAndSubject},
		{uisettings.NotificationOff, appmail.NotificationOff},
		{uisettings.NotificationPrivate, appmail.NotificationPrivate},
	} {
		w.Settings().State().ChangeNotifications(step.pref)
		if mode := got.NotificationMode(); mode != step.want {
			t.Fatalf("after choosing %v the pane reads %v, want %v", step.pref, mode, step.want)
		}
	}
}

func TestSignOutRestoreAndCloseClearNotifications(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	var cleared atomic.Int32
	w.clearNotifications = func() { cleared.Add(1) }
	tt := newTester(t, w.Build, 1280, 800)

	waitLaunchSession(t, tt)
	confirmSignOut(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return cleared.Load() > 0 }, "the sign-out to clear notifications")
	if got := cleared.Load(); got != 1 {
		t.Fatalf("sign-out cleared notifications %d times, want 1", got)
	}
	w.onRestoreStarted()
	if got := cleared.Load(); got != 2 {
		t.Fatalf("restore cleared notifications %d times in total, want 2", got)
	}
	w.Close()
	if got := cleared.Load(); got != 3 {
		t.Fatalf("close cleared notifications %d times in total, want 3", got)
	}
}

func TestWorkspaceWithoutNotificationHooksIsSafe(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	w.clearNotifications = nil
	w.onRestoreStarted()
	w.Close()
}

// The mail pane's modals hold the keyboard, so the workspace hands them its
// shortcuts.
func TestMailPaneGetsTheWindowShortcuts(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	var got FeatureViewArgs
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		got = args
		return &testFeaturePane{name: "mail", args: args}
	}
	tt := newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return got.ModalShortcuts != nil }, "Mail pane open")

	for _, sc := range got.ModalShortcuts {
		if sc.Mods == ui.Cmd && sc.Key == ui.Key2 {
			sc.Run()
			tt.Frame()
			if dest := w.Destination(); dest != DestinationCalendar {
				t.Fatalf("Cmd+2 from the mail pane's modal went to %v, want Calendar", dest)
			}
			return
		}
	}
	t.Fatalf("the mail pane's modal shortcuts lack Cmd+2: %d given", len(got.ModalShortcuts))
}
