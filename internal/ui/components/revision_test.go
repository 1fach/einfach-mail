package components

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDeriveRunsItsReadersOnlyWhenTheValueChanges(t *testing.T) {
	var (
		state    Revision
		title    = "Inbox"
		other    int
		derived  int
		followed int
	)
	tt := ui.NewTester(func() {
		name := Derive(&state, func() string { return title })
		ui.Text(func() string {
			derived++
			return name.Get()
		})
		ui.Text(func() string {
			state.Follow()
			followed++
			return "follower"
		})
	}, 200, 100)

	derived, followed = 0, 0
	other++
	state.Bump()
	tt.Frame()
	if derived != 0 || followed != 1 {
		t.Errorf("unrelated change: derived ran %d times and follower %d, want 0 and 1", derived, followed)
	}
	title = "Archive"
	state.Bump()
	tt.Frame()
	if derived != 1 || !tt.HasText("Archive") {
		t.Errorf("title change: derived ran %d times, texts %q", derived, tt.Texts())
	}
	if u, e, w := tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites(); len(u)+len(e)+len(w) > 0 {
		t.Errorf("untracked %v, static %v, writes %v", u, e, w)
	}
}
