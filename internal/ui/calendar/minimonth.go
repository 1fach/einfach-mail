package calendar

import (
	"time"

	"einfach-mail/internal/ui/components"
)

// monthWeeksShown keeps the mini month the same height every month.
const monthWeeksShown = 6

type monthGrid struct {
	monthStart components.Date
	weeks      [][7]components.Date
}

func monthGridOf(monthStart components.Date, first time.Weekday) monthGrid {
	return monthGridOfWeeks(monthStart, first, monthWeeksShown)
}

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

func (g monthGrid) inMonth(date components.Date) bool {
	return date.Year == g.monthStart.Year && date.Month == g.monthStart.Month
}

// monthOfWeek returns the month that most of the week starting on weekStart is
// in.
func monthOfWeek(weekStart components.Date) components.Date {
	return firstOfMonth(weekStart.AddDays(3))
}
