package calendar

import "slices"

const (
	minutesPerDay = 24 * 60
	// minDrawnMinutes lets a five-minute event still hold a line of text.
	minDrawnMinutes    = 30
	workdayStartMinute = 8 * 60
	// openingMarginMinutes keeps the first hour line off the very edge.
	openingMarginMinutes = 30
	// maxAllDayRows keeps a crowded day from pushing the hours off screen.
	maxAllDayRows = 3
)

// eventSpan's minutes are counted from local midnight and clamped to the day.
type eventSpan struct {
	allDay                 bool
	startMinute, endMinute int
}

// placement of a hidden all-day event draws no chip: the day's "+N more"
// control lists it.
type placement struct {
	allDay      bool
	hidden      bool
	allDayRow   int
	top, height int
	lane, lanes int
}

// timeLayout's placements are indexed like the period's flat order. allDayRows
// is the height of the all-day strip in rows.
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
		layout.allDayRows = max(layout.allDayRows, min(allDay, maxAllDayRows))
		layout.placements = append(layout.placements, dayPlacements...)
	}
	return layout
}

func (l timeLayout) openingMinute() int {
	earliest := workdayStartMinute
	for _, p := range l.placements {
		if !p.allDay {
			earliest = min(earliest, p.top)
		}
	}
	return max(earliest-openingMarginMinutes, 0)
}

type laneSlot struct{ lane, lanes int }

type drawnExtent struct{ index, top, height int }

func (e drawnExtent) bottom() int { return e.top + e.height }

func drawnExtentOf(index int, span eventSpan) drawnExtent {
	height := min(max(span.endMinute-span.startMinute, minDrawnMinutes), minutesPerDay)
	return drawnExtent{index: index, top: min(span.startMinute, minutesPerDay-height), height: height}
}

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

// assignLanes needs events sorted by their top. A cluster is a run of events
// that each start before the latest bottom so far, and all of them get the
// cluster's lane count.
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
