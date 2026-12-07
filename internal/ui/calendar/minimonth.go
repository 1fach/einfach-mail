package calendar

import (
	"time"

	"einfach-mail/internal/ui/components"
)

// monthWeeksShown keeps the mini month the same height every month.
const monthWeeksShown = 6

// monthGrid is the weeks that cover one month, starting on the region's first
// weekday and padded with days of the months around it.
type monthGrid struct {
	monthStart components.Date
	weeks      [][7]components.Date
}

// monthGridOf returns the grid of the month that starts on monthStart, with
// weeks that start on first, always monthWeeksShown of them.
func monthGridOf(monthStart components.Date, first time.Weekday) monthGrid {
	return monthGridOfWeeks(monthStart, first, monthWeeksShown)
}

// fittedMonthGrid is monthGridOf with only the weeks the month needs, between
// four and six.
func fittedMonthGrid(monthStart components.Date, first time.Weekday) monthGrid {
	lead := (int(weekday(firstOfMonth(monthStart))) - int(first) + 7) % 7
	return monthGridOfWeeks(monthStart, first, (lead+daysInMonth(monthStart)+6)/7)
}

func monthGridOfWeeks(monthStart components.Date, first time.Weekday, weeks int) monthGrid {
	grid := monthGrid{monthStart: firstOfMonth(monthStart), weeks: make([][7]components.Date, weeks)}
	gridStart := weekStart(grid.monthStart, first)
	for w := range grid.weeks {
		for d := range grid.weeks[w] {
			grid.weeks[w][d] = gridStart.AddDays(w*7 + d)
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
