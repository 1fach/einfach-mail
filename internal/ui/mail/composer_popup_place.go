package mail

// popupSide is the side of the caret line a floating panel sits on.
type popupSide int

const (
	popupAbove popupSide = iota
	popupBelow
)

// Gaps of a floating panel, in DIPs. popupGap is the room between the panel
// and the caret line, popupInset the room kept to the edges of the editor.
const (
	popupGap   float32 = 8
	popupInset float32 = 4
)

// popupSpot is where a panel goes inside the editor, in DIPs from its top
// left.
type popupSpot struct {
	x, y float32
	side popupSide
}

// popupArea is the editor a panel floats in and the caret line it floats
// against: the line at (caretX, caretY) of height caretH, in an area of
// width by height.
type popupArea struct {
	caretX, caretY, caretH float32
	width, height          float32
}

// placePopup puts a w×h panel against the caret line. It centers on the
// caret, stays inset from the edges, sits popupGap from the line on the
// preferred side, and flips to the other side where the preferred one has no
// room. Where neither side has room, as in a window short of three lines, it
// stays inside the area at the side with more room.
func placePopup(a popupArea, w, h float32, prefer popupSide) popupSpot {
	x := a.caretX - w/2
	if hi := a.width - popupInset - w; x > hi {
		x = hi
	}
	x = max(x, popupInset)
	above := a.caretY - popupGap - h
	below := a.caretY + a.caretH + popupGap
	fitsAbove := above >= popupInset
	fitsBelow := below+h <= a.height-popupInset
	switch {
	case prefer == popupAbove && fitsAbove, prefer == popupBelow && !fitsBelow && fitsAbove:
		return popupSpot{x: x, y: above, side: popupAbove}
	case fitsBelow:
		return popupSpot{x: x, y: below, side: popupBelow}
	case fitsAbove:
		return popupSpot{x: x, y: above, side: popupAbove}
	}
	y := max(popupInset, min(below, a.height-popupInset-h))
	if a.caretY > a.height-a.caretY-a.caretH {
		y = max(popupInset, above)
	}
	return popupSpot{x: x, y: y, side: prefer}
}

// outsideSide is the side that keeps a panel off the selected text: below the
// end of a forward selection and above the start of a backward one.
func outsideSide(anchor, caret int) popupSide {
	if caret > anchor {
		return popupBelow
	}
	return popupAbove
}
