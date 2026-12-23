package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestCategoryChipShowsItsLabel(t *testing.T) {
	tt := ui.NewTester(func() {
		theme.Install(false)
		ui.Row().Style(s.Padding(theme.SpaceL)).Children(func() {
			CategoryChip(CategoryChipSpec{Label: "Urgent", Colors: theme.Light().CategoryColors(0)})
			CategoryChip(CategoryChipSpec{Label: "Plain", Colors: theme.Light().CategoryColors(-1)})
		})
	}, 400, 120)
	for _, label := range []string{"Urgent", "Plain"} {
		if !tt.HasText(label) {
			t.Errorf("chip %q missing; texts=%q", label, tt.Texts())
		}
	}
}
