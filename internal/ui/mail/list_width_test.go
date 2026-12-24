package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The message list opens 392 px wide, beside the reading pane.
func TestMessageListOpensAt392Px(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	list, ok := tt.AccessByRole(ui.RoleGroup, "Message list")
	if !ok {
		t.Fatalf("no message list; texts %q", tt.Texts())
	}
	if list.Bounds.W < 391 || list.Bounds.W > 393 {
		t.Errorf("the message list is %v px wide, want 392", list.Bounds.W)
	}
}
