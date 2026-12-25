package mail

import "testing"

func TestPlacePopup(t *testing.T) {
	t.Parallel()
	area := popupArea{caretX: 300, caretY: 200, caretH: 24, width: 600, height: 400}
	tests := []struct {
		name     string
		area     popupArea
		prefer   popupSide
		wantSide popupSide
		wantX    float32
		wantY    float32
	}{
		{"above where it fits", area, popupAbove, popupAbove, 195, 200 - popupGap - 34},
		{"below where it fits", area, popupBelow, popupBelow, 195, 200 + 24 + popupGap},
		{"flips below at the top edge", popupArea{caretX: 300, caretY: 20, caretH: 24, width: 600, height: 400}, popupAbove, popupBelow, 195, 20 + 24 + popupGap},
		{"flips above at the bottom edge", popupArea{caretX: 300, caretY: 370, caretH: 24, width: 600, height: 400}, popupBelow, popupAbove, 195, 370 - popupGap - 34},
		{"pushed in at the left edge", popupArea{caretX: 10, caretY: 200, caretH: 24, width: 600, height: 400}, popupAbove, popupAbove, popupInset, 200 - popupGap - 34},
		{"pushed in at the right edge", popupArea{caretX: 595, caretY: 200, caretH: 24, width: 600, height: 400}, popupAbove, popupAbove, 600 - popupInset - 210, 200 - popupGap - 34},
		{"no room either side stays inside", popupArea{caretX: 300, caretY: 20, caretH: 24, width: 600, height: 70}, popupBelow, popupBelow, 195, 70 - popupInset - 34},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := placePopup(tt.area, 210, 34, tt.prefer)
			if got.side != tt.wantSide || got.x != tt.wantX || got.y != tt.wantY {
				t.Fatalf("placePopup = %+v, want side %v at (%v, %v)", got, tt.wantSide, tt.wantX, tt.wantY)
			}
		})
	}
}

func TestOutsideSide(t *testing.T) {
	t.Parallel()
	if got := outsideSide(3, 9); got != popupBelow {
		t.Fatalf("forward selection: side %v, want below", got)
	}
	if got := outsideSide(9, 3); got != popupAbove {
		t.Fatalf("backward selection: side %v, want above", got)
	}
}
