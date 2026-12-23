package calendar

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// monthChipsShown is how many events a day cell draws as chips. A day
	// with more draws one fewer and a "+N more" control in its place.
	monthChipsShown = 3
	// monthRowMinHeight is the height of a week row of the month grid at the
	// usual text size: the day number and the most the cell can hold.
	monthRowMinHeight float32 = 24 + monthChipsShown*allDayChipHeight + 12
)

// monthDayEvents is the chips a day cell draws and the events its "+N more"
// control opens.
func monthDayEvents(events []displayEvent) (chips []displayEvent, hidden int) {
	if len(events) <= monthChipsShown {
		return events, 0
	}
	return events[:monthChipsShown-1], len(events) - (monthChipsShown - 1)
}

// buildMonthGrid builds the month as a grid of week rows. A day cell holds its
// day number, which opens the day, and the day's events as chips. Moving
// among the days takes one tab stop, the anchor's day, and the arrow keys; the
// events of other days are reached through the agenda.
func (v *View) buildMonthGrid(c *ui.Context, agenda periodAgenda) {
	p := theme.Of(c)
	grid := fittedMonthGrid(v.period.Start(), v.period.FirstWeekday())
	columns := make(map[components.Date]dayColumn, len(agenda.days))
	for _, day := range agenda.days {
		columns[day.date] = day
	}
	ui.Column(c.Key("calendar-grid")).Grow(1).Basis(0).MinHeight(0).Background(p.Card).
		Role(ui.RoleGrid).Label("Month grid").RowCount(len(grid.weeks) + 1).ColumnCount(len(grid.weeks[0])).
		Children(func() {
			ui.Row(c.Key("month-grid-weekdays")).Role(ui.RoleRow).RowIndex(1).Shrink(0).Height(theme.Scaled(c, dayHeaderHeight)).
				AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Divider).Children(func() {
				for _, day := range grid.weeks[0] {
					name := weekdayAbbreviation(day)
					ui.Text(c.Key("column-"+name), name).Role(ui.RoleColumnHeader).Label(name).
						FontSize(theme.Caption(c)).TextColor(p.TextMuted).TextAlign(ui.Center).Grow(1).Basis(0)
				}
			})
			v.buildLoadingSpinner(c, theme.Scaled(c, dayHeaderHeight)+theme.SpaceXL)
			ui.Scroll(c.Key("month-grid-weeks")).Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).Children(func() {
					for w, week := range grid.weeks {
						ui.Row(c.Key("month-grid-week-" + strconv.Itoa(w))).Role(ui.RoleRow).RowIndex(w + 2).
							MinHeight(theme.Scaled(c, monthRowMinHeight)).AlignItems(ui.Stretch).Children(func() {
							for _, day := range week {
								column, inMonth := columns[day]
								v.buildMonthDay(c, day, agenda.dayEvents(column), inMonth, column.isToday, p)
							}
						})
					}
				})
			})
		})
}

// buildMonthDay builds one day cell. A day the grid pads in from a
// neighboring month shows no events and is muted.
func (v *View) buildMonthDay(
	c *ui.Context,
	day components.Date,
	events []displayEvent,
	inMonth, isToday bool,
	p theme.Palette,
) {
	cell := ui.Column(c.Key("month-cell-"+dateKey(day))).Role(ui.RoleCell).Grow(1).Basis(0).MinWidth(0).
		Padding(theme.SpaceXXS).Gap(theme.SpaceXXS).BorderWidth(0, 1, 1, 0).BorderColor(p.Divider)
	if !inMonth {
		cell.Background(p.Muted)
	} else {
		// A day the grid pads in from a neighboring month is outside the shown
		// period, where an event cannot be created, so it has no menu.
		v.slotMenu(c, cell, day, noSlotMinute)
	}
	cell.Children(func() {
		v.buildMonthDayHeader(c, day, len(events), inMonth, isToday, p)
		chips, hidden := monthDayEvents(events)
		for _, event := range chips {
			card, selected := v.eventButton(c, event, p)
			card.TabStop(day == v.anchor).Height(theme.Scaled(c, allDayChipHeight) - theme.SpaceXXS).
				Children(func() {
					v.buildEventStripe(c, event, selected, p)
					v.buildChipTitle(c, event, selected, p)
				})
		}
		if hidden > 0 {
			selected := v.selectsAmong(events[len(chips):])
			v.buildMoreControl(c, moreControl{
				date: day, hidden: hidden, events: events, selected: selected, tabStop: day == v.anchor,
				label:     moreLabel(hidden, "events", day, selected),
				listLabel: "Events on " + dateLabel(day),
			}, p)
		} else {
			v.closeMore(day)
		}
	})
}

// buildMonthDayHeader builds a day's number. Choosing it opens the day. Only
// the anchor's is a tab stop, and it takes the arrow, Home, End, Page Up and
// Page Down keys that move the anchor.
func (v *View) buildMonthDayHeader(c *ui.Context, day components.Date, count int, inMonth, isToday bool, p theme.Palette) {
	header := ui.ButtonBase(c.Key("month-day-"+dateKey(day))).
		Label(monthDayLabel(day, isToday, count, inMonth)).
		Bind(v.dayFocus.Handle(day)).
		TabStop(day == v.anchor).
		Radius(theme.RadiusControl).
		Padding(theme.SpaceXXS, theme.SpaceXS).
		AlignSelf(ui.Start).
		OnClick(func() { v.showDay(day) })
	switch {
	case isToday:
		header.Background(p.Primary)
	case header.Hovered():
		header.Background(p.ListHover)
	}
	if day == v.anchor {
		v.onMonthKeys(c, v.dayFocus.Handle(day))
	}
	header.Children(func() {
		number := ui.Text(c, strconv.Itoa(day.Day)).FontSize(theme.Caption(c))
		switch {
		case isToday:
			number.Bold().TextColor(p.OnPrimary)
		case !inMonth:
			number.TextColor(p.TextMuted)
		}
	})
}

// monthKeys maps the keys that move the anchor of the month grid to the day
// they move it to, from the anchor and the region's first weekday.
var monthKeys = []struct {
	key  ui.Key
	move func(anchor components.Date, first time.Weekday) components.Date
}{
	{ui.KeyLeft, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(-1) }},
	{ui.KeyRight, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(1) }},
	{ui.KeyUp, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(-7) }},
	{ui.KeyDown, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(7) }},
	{ui.KeyHome, weekStart},
	{ui.KeyEnd, func(a components.Date, first time.Weekday) components.Date { return weekStart(a, first).AddDays(6) }},
	{ui.KeyPageUp, func(a components.Date, _ time.Weekday) components.Date { return PeriodMonth.shift(a, -1) }},
	{ui.KeyPageDown, func(a components.Date, _ time.Weekday) components.Date { return PeriodMonth.shift(a, 1) }},
}

// onMonthKeys registers the keys that move among the days while the anchor's
// day header has the focus.
func (v *View) onMonthKeys(c *ui.Context, h *ui.Handle) {
	for _, binding := range monthKeys {
		h.OnShortcut(c, 0, binding.key, func() {
			v.moveToDay(binding.move(v.anchor, v.period.FirstWeekday()))
		})
	}
}
