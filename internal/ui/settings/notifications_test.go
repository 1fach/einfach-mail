package settings

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

const notificationsUnavailable = "Desktop notifications are unavailable in this session."

func openNotifications(t *testing.T, h *settingsHarness, width, height float32) *ui.Tester {
	t.Helper()
	tt := newTester(t, h.build, width, height)
	if err := tt.Click("Notifications"); err != nil {
		t.Fatalf("open Notifications section: %v", err)
	}
	return tt
}

func TestNotificationPreferenceZeroValueIsPrivate(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	state := NewState(NewMemoryStore(AppearanceSettings{}))
	if got := state.NotificationPreference(); got != NotificationPrivate {
		t.Fatalf("default NotificationPreference = %v, want Private", got)
	}
	if !state.NotificationsSupported() {
		t.Fatal("notifications must default to supported so sessions without a desktop stay quiet")
	}
	for pref, label := range map[NotificationPreference]string{
		NotificationPrivate:          "Private",
		NotificationSenderAndSubject: "Sender and subject",
		NotificationOff:              "Off",
	} {
		if pref.String() != label || !pref.Valid() {
			t.Fatalf("preference %d = %q valid %t, want %q valid", int(pref), pref.String(), pref.Valid(), label)
		}
	}
	if NotificationPreference(7).Valid() {
		t.Fatal("undefined preference reported valid")
	}
}

func TestChangeNotificationsPersistsAndKeepsSessionOnSaveFailure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	store := NewMemoryStore(AppearanceSettings{Theme: ThemeDark})
	state := NewState(store)
	if state.ChangeNotifications(NotificationPreference(7)) {
		t.Fatal("invalid preference accepted")
	}
	if state.ChangeNotifications(NotificationPrivate) {
		t.Fatal("unchanged preference reported a change")
	}
	if !state.ChangeNotifications(NotificationOff) || state.NotificationPreference() != NotificationOff {
		t.Fatal("Off not applied")
	}
	saved, _ := store.Load()
	if saved != (AppearanceSettings{Theme: ThemeDark, Notifications: NotificationOff}) {
		t.Fatalf("saved = %+v, want Dark + Off", saved)
	}

	store.SetSaveError(errors.New("disk full"))
	if !state.ChangeNotifications(NotificationSenderAndSubject) {
		t.Fatal("change under a failing store must still apply")
	}
	if state.NotificationPreference() != NotificationSenderAndSubject || state.Notice() != NoticeSaveFailed {
		t.Fatalf("preference %v notice %v, want SenderAndSubject kept with NoticeSaveFailed", state.NotificationPreference(), state.Notice())
	}
}

func TestNewStateRejectsUndefinedNotificationPreference(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	state := NewState(NewMemoryStore(AppearanceSettings{Notifications: NotificationPreference(9)}))
	if state.Notice() != NoticeLoadFailed || state.NotificationPreference() != NotificationPrivate {
		t.Fatalf("notice %v preference %v, want load failure and Private", state.Notice(), state.NotificationPreference())
	}
}

func TestNotificationPreferenceReadIsSafeFromOtherGoroutines(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	state := NewState(NewMemoryStore(AppearanceSettings{}))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			state.ChangeNotifications(NotificationPreference(i % 3))
			state.SetNotificationsSupported(i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = state.NotificationPreference()
			_ = state.NotificationsSupported()
		}
	}()
	wg.Wait()
}

func TestNotificationsSectionSitsBetweenAppearanceAndExperimental(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(NewState(NewMemoryStore(AppearanceSettings{})))
	got := view.sections()
	want := []Section{SectionAppearance, SectionNotifications, SectionExperimental}
	if len(got) != len(want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("sections = %v, want %v", got, want)
		}
	}
	if SectionNotifications.Title() != "Notifications" {
		t.Fatalf("title = %q", SectionNotifications.Title())
	}
}

func TestNotificationsSectionSelectsPrivateByDefaultAndSwitchesModes(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	h := newSettingsHarness(store)
	tt := openNotifications(t, h, 1280, 800)

	if _, ok := tt.AccessByRole(ui.RoleGroup, "New mail notifications"); !ok {
		t.Fatalf("missing notifications group; texts %q", tt.Texts())
	}
	if !tt.HasText("New mail notifications") {
		t.Fatalf("missing the heading over the choices; texts %q", tt.Texts())
	}
	if tt.HasText(notificationsUnavailable) {
		t.Fatal("unavailable note shown while notifications are supported")
	}
	private, ok := tt.AccessByRole(ui.RoleRadio, "Private")
	if !ok || !private.Checked {
		t.Fatalf("Private radio missing or unchecked (ok=%t); texts %q", ok, tt.Texts())
	}

	var order []string
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleRadio {
			order = append(order, node.Name)
		}
	}
	if want := []string{"Private", "Sender and subject", "Off"}; !slices.Equal(order, want) {
		t.Fatalf("notification choices %q, want %q", order, want)
	}

	for _, step := range []struct {
		label string
		want  NotificationPreference
	}{
		{"Sender and subject", NotificationSenderAndSubject},
		{"Off", NotificationOff},
		{"Private", NotificationPrivate},
	} {
		if err := tt.Click(step.label); err != nil {
			t.Fatalf("click %s: %v", step.label, err)
		}
		if got := h.view.State().NotificationPreference(); got != step.want {
			t.Fatalf("after %s preference = %v, want %v", step.label, got, step.want)
		}
		saved, _ := store.Load()
		if saved.Notifications != step.want {
			t.Fatalf("after %s saved = %v, want %v", step.label, saved.Notifications, step.want)
		}
	}
}

func TestNotificationsSectionShowsSaveFailureNotice(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	store.SetSaveError(errors.New("disk full"))
	h := newSettingsHarness(store)
	tt := openNotifications(t, h, 1280, 800)
	if err := tt.Click("Off"); err != nil {
		t.Fatal(err)
	}
	if h.view.State().NotificationPreference() != NotificationOff {
		t.Fatal("preference not kept for the session")
	}
	if !tt.HasText(NoticeSaveFailed.Message()) {
		t.Fatalf("save failure notice missing; texts %q", tt.Texts())
	}
}

func TestNotificationsSectionExplainsUnavailableSessionButStillSaves(t *testing.T) {
	store := NewMemoryStore(AppearanceSettings{})
	h := newSettingsHarness(store)
	h.view.State().SetNotificationsSupported(false)
	tt := openNotifications(t, h, 1280, 800)
	if !tt.HasText(notificationsUnavailable) {
		t.Fatalf("unavailable note missing; texts %q", tt.Texts())
	}
	if err := tt.Click("Sender and subject"); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.Load()
	if saved.Notifications != NotificationSenderAndSubject {
		t.Fatalf("preference not saved while unavailable: %v", saved.Notifications)
	}
	h.view.State().SetNotificationsSupported(true)
	tt.Frame()
	if tt.HasText(notificationsUnavailable) {
		t.Fatal("unavailable note stayed after notifications became available")
	}
}

func TestNotificationsSectionFitsCompactRail(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	tt := newTester(t, h.build, 640, 720)
	if err := tt.Click("Notifications"); err != nil {
		t.Fatalf("click compact Notifications tab: %v", err)
	}
	if h.view.State().Section() != SectionNotifications || !tt.HasText("Off") {
		t.Fatalf("compact switch failed; texts %q", tt.Texts())
	}
	for _, label := range []string{"Private", "Sender and subject", "Off"} {
		radio, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok || radio.Bounds.X+radio.Bounds.W > 640 {
			t.Fatalf("radio %q missing or overflowing 640px (ok=%t, %+v)", label, ok, radio.Bounds)
		}
	}
}

// The design's choice rows are 44 tall, and the heading is 8 px over the group.
func TestNotificationChoiceRowsAre44TallUnderAHeading8PixelsAbove(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	tt := openNotifications(t, h, 1440, 900)
	var rows []ui.Rect
	for _, name := range []string{"Private", "Sender and subject", "Off"} {
		row, ok := tt.AccessByRole(ui.RoleRadio, name)
		if !ok {
			t.Fatalf("no %q choice; texts %q", name, tt.Texts())
		}
		if row.Bounds.H < 43.5 || row.Bounds.H > 44.5 {
			t.Errorf("%q is %.1f tall, want 44", name, row.Bounds.H)
		}
		rows = append(rows, row.Bounds)
	}
	heading, ok := tt.AccessByRole(ui.RoleText, "New mail notifications")
	group, groupOK := tt.AccessByRole(ui.RoleGroup, "New mail notifications")
	if !ok || !groupOK {
		t.Fatalf("heading or group missing; texts %q", tt.Texts())
	}
	if gap := group.Bounds.Y - (heading.Bounds.Y + heading.Bounds.H); gap < 7.5 || gap > 8.5 {
		t.Errorf("the heading is %.1f px over the group, want 8", gap)
	}
}
