package mail

import "testing"

// A message row takes its hover fill at once. Rows are reused as the list
// scrolls and syncs, so none fades between the looks of two messages.
func TestMessageRowsTakeTheirHoverFillAtOnce(t *testing.T) {
	_, other, tt := twoRowHarness(t)
	tt.MoveTo(other.Center())
	tt.Frame()
	if tt.FrameRequested() {
		t.Error("a hover over a message row left a fade running")
	}
}
