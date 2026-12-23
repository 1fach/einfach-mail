package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/workspace"
)

// calendarPreview opens the real Calendar pane of the preview workspace in a
// window of width by height and waits for its seeded week.
func calendarPreview(t *testing.T, width, height int) *ui.Tester {
	t.Helper()
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           workspace.PreviewFullAccess,
		InitialDestination: workspace.DestinationCalendar,
		Now:                testNow,
	}, nil, &previewHTMLRenderer{}, workspace.WindowControls{}, nil)
	tt := ui.NewTesterWith(ws.Build, width, height, ui.TesterOptions{Now: testNow})
	waitUntil(t, tt, func() bool { return tt.HasText("Weekly Team Standup") }, "calendar week rendered")
	return tt
}

func countRole(tt *ui.Tester, role ui.AccessRole, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == role && info.Name == name {
			n++
		}
	}
	return n
}

func TestCalendarPaneOwnsOneSidebarToggleInItsHeaderStrip(t *testing.T) {
	tt := calendarPreview(t, 1280, 800)

	if got := countRole(tt, ui.RoleButton, "Hide sidebar"); got != 1 {
		t.Fatalf("%d Hide sidebar toggles, want exactly the Calendar header's", got)
	}
	toggle, _ := tt.AccessByRole(ui.RoleButton, "Hide sidebar")
	today, ok := tt.AccessByRole(ui.RoleButton, "Go to today")
	if !ok {
		t.Fatalf("no Go to today button; texts=%q", tt.Texts())
	}
	// One strip: the toggle and Today share a line, so the toggle is not the
	// window title bar's.
	if a, b := toggle.Bounds.Y+toggle.Bounds.H/2, today.Bounds.Y+today.Bounds.H/2; a < b-1 || a > b+1 {
		t.Errorf("the toggle is centered at y=%v and Today at y=%v, want one strip", a, b)
	}

	if err := tt.Click("Hide sidebar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := countRole(tt, ui.RoleButton, "Show sidebar"); got != 1 {
		t.Errorf("%d Show sidebar toggles after hiding, want 1", got)
	}
	if got := countRole(tt, ui.RoleButton, "Hide sidebar"); got != 0 {
		t.Errorf("%d Hide sidebar toggles after hiding, want 0", got)
	}
	if tt.HasText("Calendar navigation") {
		t.Error("the sidebar stays after it was hidden")
	}
}

func TestCalendarHeaderOpensTheNavigationInACompactWindow(t *testing.T) {
	tt := calendarPreview(t, 640, 720)

	if got := countRole(tt, ui.RoleButton, "Open navigation"); got != 1 {
		t.Fatalf("%d Open navigation buttons in a compact window, want 1; texts=%q", got, tt.Texts())
	}
	if got := countRole(tt, ui.RoleButton, "Hide sidebar"); got != 0 {
		t.Errorf("%d Hide sidebar toggles in a compact window, want 0", got)
	}
	clickWhenReady(t, tt, "Open navigation")
	waitUntil(t, tt, func() bool { return tt.HasText("Calendar navigation") }, "navigation drawer")
}
