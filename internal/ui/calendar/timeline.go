package calendar

import "slices"

const (
	minutesPerDay = 24 * 60
	// minDrawnMinutes is the shortest an event is drawn, so that a
	// five-minute event still holds a line of text.
	minDrawnMinutes = 30
	// workdayStartMinute is where the hours open unless an event starts earlier.
	workdayStartMinute = 8 * 60
	// openingMarginMinutes keeps the first hour line off the very edge.
	openingMarginMinutes = 30
	// maxAllDayRows caps the all-day strip so a crowded day cannot push the
	// hours off screen. A day with more all-day events than rows draws one
	// fewer chips and a "+N more" control in the last row.
	maxAllDayRows = 3
)

// eventSpan is what an event occupies on one day. Timed minutes are after
// local midnight, clamped to the day.
type eventSpan struct {
	allDay                 bool
	startMinute, endMinute int
}

// placement is where the grid draws one event: a chip in the all-day row, or
// a block in a day column that shares the width with the events it overlaps.
// A hidden all-day event is not drawn as a chip; the day's "+N more" control
// lists it.
type placement struct {
	allDay      bool
	hidden      bool
	allDayRow   int
	top, height int
	lane, lanes int
}

// timeLayout is the placement of every event of the period, indexed like the
// period's flat order. allDayRows is the height of the all-day strip in rows,
// at most maxAllDayRows.
type timeLayout struct {
	placements []placement
	allDayRows int
}

func newTimeLayout(spans []eventSpan, days []dayColumn) timeLayout {
	layout := timeLayout{placements: make([]placement, 0, len(spans))}
	for _, day := range days {
		dayPlacements := placeDay(spans[day.start:day.end])
		allDay := 0
		for _, p := range dayPlacements {
			if p.allDay {
				allDay++
			}
		}
		layout.allDayRows = max(layout.allDayRows, allDay)
		layout.placements = append(layout.placements, dayPlacements...)
	}
	return layout
}

// openingMinute is where the hours open: half an hour above the working day
// or the earliest event, whichever is earlier.
func (l timeLayout) openingMinute() int {
	earliest := workdayStartMinute
	for _, p := range l.placements {
		if !p.allDay {
			earliest = min(earliest, p.top)
		}
	}
	return max(earliest-openingMarginMinutes, 0)
}

// laneSlot is an event's side-by-side slot and the number of slots its
// cluster of overlapping events shares.
type laneSlot struct{ lane, lanes int }

type drawnExtent struct{ index, top, height int }

func (e drawnExtent) bottom() int { return e.top + e.height }

// drawnExtentOf is at least minDrawnMinutes tall and moved up when that would
// reach past the end of the day.
func drawnExtentOf(index int, span eventSpan) drawnExtent {
	height := min(max(span.endMinute-span.startMinute, minDrawnMinutes), minutesPerDay)
	return drawnExtent{index: index, top: min(span.startMinute, minutesPerDay-height), height: height}
}

// placeDay places one day's events. Each all-day event takes the next row of
// the all-day strip, and those past the cap are hidden to leave the last row
// to the "+N more" control; timed events are assigned lanes by assignLanes.
func placeDay(spans []eventSpan) []placement {
	placements := make([]placement, len(spans))
	var timed []drawnExtent
	chips := 0
	for _, span := range spans {
		if span.allDay {
			chips++
		}
	}
	if chips > maxAllDayRows {
		chips = maxAllDayRows - 1
	}
	allDayRow := 0
	for i, span := range spans {
		if span.allDay {
			placements[i] = placement{allDay: true, hidden: allDayRow >= chips, allDayRow: allDayRow}
			allDayRow++
			continue
		}
		timed = append(timed, drawnExtentOf(i, span))
	}
	slices.SortStableFunc(timed, func(a, b drawnExtent) int { return a.top - b.top })
	for i, slot := range assignLanes(timed) {
		extent := timed[i]
		placements[extent.index] = placement{top: extent.top, height: extent.height, lane: slot.lane, lanes: slot.lanes}
	}
	return placements
}

// assignLanes sweeps events in order of their top. A cluster is a run of
// events that each start before the latest bottom so far. Each event takes
// the first lane of its cluster free at its top, and every event of a
// cluster gets the cluster's lane count.
func assignLanes(events []drawnExtent) []laneSlot {
	slots := make([]laneSlot, len(events))
	clusterStart, clusterBottom := 0, 0
	var laneBottoms []int
	finish := func(end int) {
		for i := clusterStart; i < end; i++ {
			slots[i].lanes = max(len(laneBottoms), 1)
		}
	}
	for i, extent := range events {
		if i > clusterStart && extent.top >= clusterBottom {
			finish(i)
			clusterStart, laneBottoms = i, laneBottoms[:0]
		}
		lane := slices.IndexFunc(laneBottoms, func(bottom int) bool { return bottom <= extent.top })
		if lane < 0 {
			laneBottoms = append(laneBottoms, 0)
			lane = len(laneBottoms) - 1
		}
		laneBottoms[lane] = extent.bottom()
		if i == clusterStart {
			clusterBottom = extent.bottom()
		} else {
			clusterBottom = max(clusterBottom, extent.bottom())
		}
		slots[i].lane = lane
	}
	finish(len(events))
	return slots
}
