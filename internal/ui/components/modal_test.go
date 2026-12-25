package components

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestModalFrameStoresOnlyPlacementsInsideTheWindowAtLeastTheMinimumSize(t *testing.T) {
	from := modalRect{200, 100, 600, 400}
	var moved ModalFrame
	moved.move(from, 5000, 5000, 1280, 800)
	if got := (modalRect{moved.x, moved.y, moved.w, moved.h}); got != (modalRect{680, 400, 600, 400}) {
		t.Errorf("move past the corner stored %+v, want the panel flush with the window's bottom right", got)
	}
	var shrunk ModalFrame
	shrunk.resize(from, modalEdges{right: true}, -5000, 0, 1280, 800, 1)
	if shrunk.w != ModalMinWidth || shrunk.x != from.x {
		t.Errorf("right edge pulled in stored x=%v w=%v, want x=%v w=%v", shrunk.x, shrunk.w, from.x, ModalMinWidth)
	}
	var left ModalFrame
	left.resize(from, modalEdges{left: true}, 5000, 0, 1280, 800, 1)
	if left.x+left.w != from.right() || left.w != ModalMinWidth {
		t.Errorf("left edge pushed in stored x=%v w=%v, want the right edge still at %v", left.x, left.w, from.right())
	}
	bottom := from.y + from.h
	var raised ModalFrame
	raised.resize(from, modalEdges{top: true}, 0, -5000, 1280, 800, 1)
	if raised.y != 0 || raised.y+raised.h != bottom {
		t.Errorf("top edge pulled past the window stored y=%v h=%v, want y=0 and the bottom still at %v", raised.y, raised.h, bottom)
	}
	var lowered ModalFrame
	lowered.resize(from, modalEdges{top: true}, 0, 5000, 1280, 800, 1)
	if lowered.y+lowered.h != bottom || lowered.h != ModalMinHeight {
		t.Errorf("top edge pushed down stored y=%v h=%v, want the bottom still at %v", lowered.y, lowered.h, bottom)
	}
}

func TestModalFrameFitClampsEveryWayItCanBePlaced(t *testing.T) {
	natural := ui.Size{Width: 840, Height: 640}
	var f ModalFrame
	if r := f.fit(natural, 300, 200, 0, 1); r.w != 300 || r.h != 200 || r.x != 0 || r.y != 0 {
		t.Fatalf("a window below the least size holds the panel at its own size: %+v", r)
	}
	if r := f.fit(natural, 1280, 800, 0, 1); r != (modalRect{220, 80, 840, 640}) {
		t.Fatalf("an unplaced panel is centered at its natural size: %+v", r)
	}
	// Below a 44 px title bar the panel is centered on the whole window, as
	// long as that leaves the title bar free.
	if r := f.fit(natural, 1440, 856, 44, 1); r.y+44 != 130 || r.x != 300 {
		t.Fatalf("an unplaced panel is centered on the whole window: %+v", r)
	}
	if r := f.fit(natural, 1000, 400, 44, 1); r.y != 0 {
		t.Fatalf("a panel too tall to clear the title bar sits at the room's top: %+v", r)
	}
	f.set(modalRect{x: -50, y: -50, w: 5000, h: 5000})
	if r := f.fit(natural, 1000, 700, 0, 1); r != (modalRect{0, 0, 1000, 700}) {
		t.Fatalf("an oversized frame fits the window: %+v", r)
	}
	f.set(modalRect{x: 900, y: 600, w: 600, h: 400})
	if r := f.fit(natural, 1000, 700, 0, 1); r.x != 400 || r.y != 300 {
		t.Fatalf("an off screen frame is pulled in: %+v", r)
	}
}
