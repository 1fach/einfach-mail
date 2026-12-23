package mail

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// newTester shows view in a window. When the test ends it checks that nothing
// the window ran read a signal untracked, made an effect that follows nothing or
// wrote a signal in a binding.
func newTester(t *testing.T, view func(), width, height float32, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	var chosen ui.TesterOptions
	if len(options) > 0 {
		chosen = options[0]
	}
	tt := ui.NewTesterWith(view, width, height, chosen)
	t.Cleanup(func() {
		for what, found := range map[string][]string{
			"untracked reads":        tt.Untracked(),
			"effects without inputs": tt.StaticEffects(),
			"writes in bindings":     tt.OwnedWrites(),
		} {
			if len(found) > 0 {
				t.Errorf("%s: %q", what, found)
			}
		}
	})
	return tt
}

func installTheme() {
	theme.Install(components.Fixed(theme.AppearanceSystem), components.Fixed(false))
}

// menuEntries returns the items and the separators of the menu shown. The
// window draws its menus.
func menuEntries(tt *ui.Tester) []ui.AccessInfo {
	var panel ui.Rect
	var entries []ui.AccessInfo
	open := false
	for _, info := range tt.AccessAll() {
		switch {
		case info.Role == ui.RoleMenu:
			panel, open = info.Bounds, true
		case !open:
		case info.Role == ui.RoleMenuItem:
			entries = append(entries, info)
		case info.Role == ui.RoleSeparator && info.Bounds.X >= panel.X && info.Bounds.X+info.Bounds.W <= panel.X+panel.W:
			entries = append(entries, info)
		}
	}
	return entries
}

// shownMenu returns the labels of the items of the menu shown, "-" for a
// separator, or nil while none shows.
func shownMenu(tt *ui.Tester) []string {
	var labels []string
	for _, item := range menuEntries(tt) {
		if item.Role == ui.RoleSeparator {
			labels = append(labels, "-")
		} else {
			labels = append(labels, item.Name)
		}
	}
	return labels
}

// chooseMenuItem clicks the item labeled label of the menu shown. It returns an
// error when there is no such item, or it is disabled.
func chooseMenuItem(tt *ui.Tester, label string) error {
	tt.Frame()
	for _, item := range menuEntries(tt) {
		if item.Role != ui.RoleMenuItem || item.Name != label {
			continue
		}
		if item.Disabled {
			return fmt.Errorf("menu item %q is disabled", label)
		}
		tt.ClickAt(ui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
		tt.Frame()
		return nil
	}
	return fmt.Errorf("menu %q has no item %q", shownMenu(tt), label)
}

func menuItemEnabled(tt *ui.Tester, label string) bool {
	return slices.ContainsFunc(menuEntries(tt), func(item ui.AccessInfo) bool {
		return item.Role == ui.RoleMenuItem && item.Name == label && !item.Disabled
	})
}

func closeMenu(tt *ui.Tester) {
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}
