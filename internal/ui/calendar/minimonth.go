package calendar

import "einfach-mail/internal/ui/components"

// monthWeeksShown keeps the mini month the same height every month.
const monthWeeksShown = 6

// monthGrid is the Monday-first weeks that cover one month, padded with days
// of the months around it.
type monthGrid struct {
	monthStart components.Date
	weeks      [monthWeeksShown][7]components.Date
}

// monthGridOf returns the grid of the month that starts on monthStart.
func monthGridOf(monthStart components.Date) monthGrid {
	grid := monthGrid{monthStart: firstOfMonth(monthStart)}
	first := mondayStart(grid.monthStart)
	for w := range grid.weeks {
		for d := range grid.weeks[w] {
			grid.weeks[w][d] = first.AddDays(w*7 + d)
		}
	}
	return grid
}

// inMonth reports whether date belongs to the month rather than to the
// neighbors the grid pads with.
func (g monthGrid) inMonth(date components.Date) bool {
	return date.Year == g.monthStart.Year && date.Month == g.monthStart.Month
}

// monthOfWeek returns the first day of the month the week starting on
// weekStart mostly belongs to.
func monthOfWeek(weekStart components.Date) components.Date {
	return firstOfMonth(weekStart.AddDays(3))
}
