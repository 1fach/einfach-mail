package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// The search shortcut sits in a 20 px pill of its own at the end of the search
// field, as long as the field is empty and unfocused.
func TestSearchShortcutIsA20PxPillAtTheEndOfTheField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	hint, ok := tt.Find(searchShortcut.Text())
	if !ok {
		t.Fatalf("no shortcut hint; texts %q", tt.Texts())
	}
	img := tt.Image()
	active := theme.Light().Active.Over(theme.Light().Input)
	x := int(hint.X) - 1
	within := func(a, b uint8) bool { return a == b || a+6 >= b && b+6 >= a }
	rows := 0
	for y := int(hint.Y) - 20; y < int(hint.Y+hint.H)+20; y++ {
		got := img.RGBAAt(x, y)
		if within(got.R, active.R) && within(got.G, active.G) && within(got.B, active.B) {
			rows++
		}
	}
	if rows < 18 || rows > 21 {
		t.Errorf("the pill is %d px tall beside the hint, want %v", rows, shortcutHintHeight)
	}
	field, _ := tt.AccessByRole(ui.RoleSearch, searchLandmark)
	if end := field.Bounds.X + field.Bounds.W - (hint.X + hint.W); end < searchPillEndPad || end > searchPillEndPad+theme.SpaceS+3 {
		t.Errorf("the hint ends %v before the pill's edge, want its padding and the %v px after it", end, searchPillEndPad)
	}
}
