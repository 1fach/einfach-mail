package calendar

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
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
func (v *View) buildMonthGrid(agenda periodAgenda) {
	p := theme.Of()
	grid := fittedMonthGrid(v.period.Start(), v.period.FirstWeekday())
	columns := make(map[components.Date]dayColumn, len(agenda.days))
	for _, day := range agenda.days {
		columns[day.date] = day
	}
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("calendar-grid").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(p.Card)).
		Role(ui.RoleGrid).Label("Month grid").RowCount(len(grid.weeks) + 1).ColumnCount(len(grid.weeks[0])).
		Children(func() {
			// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("month-grid-weekdays").Role(ui.RoleRow).RowIndex(1).Style(s.NoShrink(true), s.Height(theme.Scaled(dayHeaderHeight)), s.Align(s.Center), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, day := range grid.weeks[0] {
					name := weekdayAbbreviation(day)
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(name).Key("column-"+name).Role(ui.RoleColumnHeader).Label(name).
						Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
				}
			})
			v.buildLoadingSpinner(theme.Scaled(dayHeaderHeight) + theme.SpaceXL)
			ui.ScrollView().Key("month-grid-weeks").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.Column().Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for w, week := range grid.weeks {
						ui.Row().Key("month-grid-week-"+strconv.Itoa(w)).Role(ui.RoleRow).RowIndex(w+2).
							Style(s.MinHeight(theme.Scaled(monthRowMinHeight)), s.Align(s.Stretch)).Children(func() {
							for _, day := range week {
								column, inMonth := columns[day]
								v.buildMonthDay(day, agenda.dayEvents(column), inMonth, column.isToday, p)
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

	day components.Date,
	events []displayEvent,
	inMonth, isToday bool,
	p theme.Palette,
) {
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	cell := ui.Column().Key("month-cell-"+dateKey(day)).Role(ui.RoleCell).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(theme.SpaceXXS), s.Gap(theme.SpaceXXS), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 1, 0))
	if !inMonth {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		cell.Background(p.Muted)
	} else {
		// A day the grid pads in from a neighboring month is outside the shown
		// period, where an event cannot be created, so it has no menu.
		v.slotMenu(cell, day, noSlotMinute)
	}
	cell.Children(func() {
		v.buildMonthDayHeader(day, len(events), inMonth, isToday, p)
		chips, hidden := monthDayEvents(events)
		for _, event := range chips {
			card, selected := v.eventButton(event, p)
			card.TabStop(day == v.anchor).Height(theme.Scaled(allDayChipHeight) - theme.SpaceXXS).
				Children(func() {
					v.buildEventStripe(event, selected, p)
					v.buildChipTitle(event, selected, p)
				})
		}
		if hidden > 0 {
			selected := v.selectsAmong(events[len(chips):])
			v.buildMoreControl(moreControl{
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
func (v *View) buildMonthDayHeader(day components.Date, count int, inMonth, isToday bool, p theme.Palette) {
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	header := ui.ButtonBase().Key("month-day-"+dateKey(day)).
		Label(monthDayLabel(day, isToday, count, inMonth)).
		Bind(v.dayFocus.Handle(day)).
		TabStop(day == v.anchor).
		Style(s.Radius(theme.RadiusControl), s.Padding(theme.SpaceXXS, theme.SpaceXS), s.AlignSelf(s.Start)).
		OnClick(func() { v.showDay(day) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case isToday:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		header.Background(p.Primary)
	case header.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		header.Background(p.ListHover)
	}
	if day == v.anchor {
		v.onMonthKeys(v.dayFocus.Handle(day))
	}
	header.Children(func() {
		number := ui.Text(strconv.Itoa(day.Day)).Style(s.FontSize(theme.Caption()))
		switch {
		case isToday:
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			number.Bold().TextColor(p.OnPrimary)
		case !inMonth:
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// onMonthKeys registers the keys that move among the days while the anchor's
// day header has the focus.
func (v *View) onMonthKeys(h *ui.Handle) {
	for _, binding := range monthKeys {
		h.OnShortcut(0, binding.key, func() {
			v.moveToDay(binding.move(v.anchor, v.period.FirstWeekday()))
		})
	}
}
