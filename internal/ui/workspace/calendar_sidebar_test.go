package workspace

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCalendarSidebarPutsNewEventAboveTheMonth(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := newPaneWorkspace(t, DestinationCalendar, 1280, 800)
	tt.Frame()

	action := mustButton(t, tt, "New event").Bounds
	month, ok := tt.AccessByRole(ui.RoleGroup, "Mini calendar")
	if !ok {
		t.Fatalf("no mini calendar; texts %q", tt.Texts())
	}
	if action.Y+action.H > month.Bounds.Y {
		t.Errorf("New event %v is not above the month %v", action, month.Bounds)
	}
	if account := accountGroup(t, tt).Bounds; action.Y+action.H > account.Y || account.Y+account.H > month.Bounds.Y {
		t.Errorf("the sidebar is not New event %v, the account %v, the month %v from the top", action, account, month.Bounds)
	}
}
