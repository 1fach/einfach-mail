package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// batchCeiling is the most names a frame may build, whatever recipientsPerFrame
// says, so that raising the batch to the whole list cannot pass.
const batchCeiling = 50

// listed counts the people built, also those the header's scroll hides.
func listed(tt *ui.Tester) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "Person ") {
			n++
		}
	}
	return n
}

// stepped runs act and says how many names it added and how many frames it ran.
// A name count is the cause of a slow frame, so the tests bound it and never
// read the clock.
func stepped(tt *ui.Tester, act func()) (added, frames int) {
	before, framesBefore := listed(tt), tt.Stats().Frames
	act()
	return listed(tt) - before, tt.Stats().Frames - framesBefore
}

// fillUp runs frames until the list holds want names. No frame may build more
// than recipientsPerFrame, and it returns how many frames it took.
func fillUp(t *testing.T, tt *ui.Tester, want int) int {
	t.Helper()
	frames := 0
	for listed(tt) < want {
		added, _ := stepped(tt, tt.Frame)
		frames++
		if added > recipientsPerFrame || added > batchCeiling {
			t.Fatalf("frame %d built %d names, more than %d", frames, added, recipientsPerFrame)
		}
		if frames > want {
			t.Fatalf("the list holds %d of %d names after %d frames", listed(tt), want, frames)
		}
	}
	return frames
}

func TestAThousandRecipientsBuildABatchAFrame(t *testing.T) {
	const total = 1000
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(total), nil, nil), 1440, 900)
	if got := listed(e.tt); got != collapsedRecipients {
		t.Fatalf("a closed line builds %d names, want %d", got, collapsedRecipients)
	}
	// Opening runs frames of its own, and each may build one batch.
	added, ran := stepped(e.tt, func() {
		if err := e.tt.Click("and 997 more"); err != nil {
			t.Fatal(err)
		}
	})
	if limit := min(recipientsPerFrame, batchCeiling) * ran; added > limit {
		t.Fatalf("opening built %d names in %d frames, over %d", added, ran, limit)
	}
	have := listed(e.tt)
	frames := fillUp(t, e.tt, total)
	// A batch a frame, then one more frame for the batch the last frame set up.
	if need := (total - have + recipientsPerFrame - 1) / recipientsPerFrame; frames < need || frames > need+1 {
		t.Errorf("the list took %d frames after %d names, want %d", frames, have, need)
	}
	if got := listed(e.tt); got != total {
		t.Fatalf("the list holds %d names, want %d", got, total)
	}
	// With every name built, no frame is asked for and no frame builds more.
	e.tt.Frame()
	if e.tt.FrameRequested() {
		t.Error("a frame is still asked for with every name built")
	}
	added, _ = stepped(e.tt, func() {
		e.tt.Advance(time.Second)
		group, _ := e.line("To")
		e.tt.Scroll(ui.Point{X: group.Bounds.X + group.Bounds.W/2, Y: group.Bounds.Y + group.Bounds.H/2}, 0, 40)
	})
	if added != 0 {
		t.Errorf("a full list built %d names more while idle and scrolling", added)
	}
}

func TestAClosedAndOpenedAgainListStartsSmall(t *testing.T) {
	const total = 1000
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(total), nil, nil), 1440, 900)
	if err := e.tt.Click("and 997 more"); err != nil {
		t.Fatal(err)
	}
	fillUp(t, e.tt, total)
	// The button is at the end of the list, out of the header's view.
	if err := e.tt.Focus("Show less"); err != nil {
		t.Fatal(err)
	}
	e.tt.Key(0, ui.KeyEnter)
	e.tt.Advance(time.Second)
	if got := listed(e.tt); got != collapsedRecipients {
		t.Fatalf("a closed line builds %d names, want %d", got, collapsedRecipients)
	}
	added, ran := stepped(e.tt, func() {
		if err := e.tt.Click("and 997 more"); err != nil {
			t.Fatal(err)
		}
	})
	if limit := min(recipientsPerFrame, batchCeiling) * ran; added > limit || listed(e.tt) >= total {
		t.Errorf("opening again built %d names in %d frames, want a batch a frame, not the whole list", added, ran)
	}
	fillUp(t, e.tt, total)
}
