package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestCategoryChipShowsItsLabel(t *testing.T) {
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Install(c, false)
		ui.Row(c).Padding(theme.SpaceL).Children(func() {
			CategoryChip(c, CategoryChipSpec{Label: "Urgent", Colors: theme.Light().CategoryColors(0)})
			CategoryChip(c, CategoryChipSpec{Label: "Plain", Colors: theme.Light().CategoryColors(-1)})
		})
	}, 400, 120)
	for _, label := range []string{"Urgent", "Plain"} {
		if !tt.HasText(label) {
			t.Errorf("chip %q missing; texts=%q", label, tt.Texts())
		}
	}
}
