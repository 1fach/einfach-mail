package contacts

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A contact row takes its hover fill at once. Rows are reused as the list
// scrolls, so none fades between the looks of two contacts.
func TestContactRowsTakeTheirHoverFillAtOnce(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), width: 1440, height: 900})
	f.loaded(t)
	var row ui.AccessInfo
	for _, info := range f.tt.AccessAll() {
		if info.Role == ui.RoleListItem {
			row = info
			break
		}
	}
	if row.Name == "" {
		t.Fatalf("no contact row; texts %q", f.tt.Texts())
	}
	f.tt.MoveTo(row.Bounds.Center())
	f.tt.Frame()
	if f.tt.FrameRequested() {
		t.Error("a hover over a contact row left a fade running")
	}
}
