package calendar

import (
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

// expanded is the navigation mode of a window wide enough for the sidebar.
var expanded = components.Fixed(components.NavExpanded)

// change edits the view's state as a handler does, and draws the result.
func (h *harness) change(edit func()) {
	h.cal.commit(edit)
	h.tt.Frame()
}

// mustHaveSelectable fails unless a list of selectable items, or one of its
// items, named name is shown, as a listbox and its options are read.
func (h *harness) mustHaveSelectable(role ui.AccessRole, name string) ui.AccessInfo {
	h.t.Helper()
	info := h.mustHave(role, name)
	if !info.Selectable {
		h.t.Fatalf("%q is not selectable", name)
	}
	return info
}
