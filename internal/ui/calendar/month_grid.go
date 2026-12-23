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
	monthChipsShown           = 3
	monthRowMinHeight float32 = 24 + monthChipsShown*allDayChipHeight + 12
)

func monthDayEvents(events []displayEvent) (chips []displayEvent, hidden int) {
	if len(events) <= monthChipsShown {
		return events, 0
	}
	return events[:monthChipsShown-1], len(events) - (monthChipsShown - 1)
}

// buildMonthGrid gives the days one tab stop, the anchor's, and moves among
// them with the arrow keys. Events of other days are reached through the
// agenda. The grid is made for one month and first weekday, and its cells
// follow the view.
func (v *View) buildMonthGrid(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	grid := fittedMonthGrid(v.period.Start(), v.period.FirstWeekday())
	ui.Column().Key("calendar-grid").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(p.Card)).
		Role(ui.RoleGrid).Label("Month grid").RowCount(len(grid.weeks) + 1).ColumnCount(len(grid.weeks[0])).
		Children(func() {
			ui.Row().Key("month-grid-weekdays").Role(ui.RoleRow).RowIndex(1).Style(s.NoShrink(true), s.Height(theme.Length(dayHeaderHeight)), s.Align(s.Center), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				for _, day := range grid.weeks[0] {
					name := weekdayAbbreviation(day)
					ui.Text(name).Key("column-"+name).Role(ui.RoleColumnHeader).Label(name).
						Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
				}
			})
			v.buildLoadingSpinner(func() float32 { return theme.Scaled(dayHeaderHeight) + theme.SpaceXL })
			ui.ScrollView().Key("month-grid-weeks").TrackScroll(v.monthScroll).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.Column().Children(func() {
					for w, week := range grid.weeks {
						ui.Row().Key("month-grid-week-"+strconv.Itoa(w)).Role(ui.RoleRow).RowIndex(w+2).
							Style(s.MinHeight(theme.Length(monthRowMinHeight)), s.Align(s.Stretch)).Children(func() {
							for _, day := range week {
								v.buildMonthDay(agenda, day, grid.inMonth(day), p)
							}
						})
					}
				})
			})
		})
}

func (v *View) buildMonthDay(agenda *ui.Memo[periodAgenda], day components.Date, inMonth bool, p theme.Palette) {
	cell := ui.Column().Key("month-cell-"+dateKey(day)).Role(ui.RoleCell).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(theme.SpaceXXS), s.Gap(theme.SpaceXXS), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 1, 0))
	if !inMonth {
		cell.Style(s.Background(p.Muted))
	} else {
		// An event cannot be created outside the shown period, so a padding day has no
		// menu.
		v.slotMenu(cell, day, noSlotMinute)
	}
	events := func() []displayEvent {
		shown := agenda.Get()
		return shown.dayEvents(shown.column(day))
	}
	anchor := components.Derive(&v.rev, func() bool { return day == v.anchor })
	cell.Children(func() {
		v.buildMonthDayHeader(agenda, day, inMonth, anchor, p)
		chips := func() []displayEvent {
			chips, _ := monthDayEvents(events())
			return chips
		}
		ui.ForStore(chips, displayEvent.drawn, func(item *ui.Store[displayEvent]) {
			v.buildMonthChip(item, anchor, p)
		})
		hidden := ui.NewMemo(func() int {
			_, hidden := monthDayEvents(events())
			return hidden
		})
		selected := components.Derive(&v.rev, func() bool {
			chips, _ := monthDayEvents(events())
			return v.selectsAmong(events()[len(chips):])
		})
		v.buildMoreControl(moreControl{
			date: day, hidden: hidden, selected: selected.Get, tabStop: anchor.Get,
			events:    events,
			label:     func() string { return moreLabel(hidden.Get(), "events", day, selected.Get()) },
			listLabel: "Events on " + dateLabel(day),
		}, p)
	})
}

func (v *View) buildMonthChip(item *ui.Store[displayEvent], anchor *ui.Memo[bool], p theme.Palette) {
	drawn := item.Peek().drawn()
	look := v.lookOf(drawn.agendaKey, item.Get, p)
	card := v.eventButton(drawn, look).Style(s.Height(chipHeight))
	followTabStop(card, anchor.Get)
	card.Children(func() {
		buildEventStripe(look)
		buildChipTitle(look)
	})
}

func followTabStop(el ui.Element, stop func() bool) {
	ui.Watch(stop, func(on, _ bool) { el.TabStop(on) })
}

func (v *View) buildMonthDayHeader(agenda *ui.Memo[periodAgenda], day components.Date, inMonth bool, anchor *ui.Memo[bool], p theme.Palette) {
	isToday := ui.NewMemo(func() bool { return agenda.Get().column(day).isToday })
	header := ui.ButtonBase().Key("month-day-"+dateKey(day)).
		Label(func() string {
			shown := agenda.Get()
			column := shown.column(day)
			return monthDayLabel(day, column.isToday, column.end-column.start, inMonth)
		}).
		Style(
			s.Radius(theme.RadiusControl), s.Padding(theme.SpaceXXS, theme.SpaceXS), s.AlignSelf(s.Start),
			s.When(isToday, s.Background(p.Primary)),
			s.When(func() bool { return !isToday.Get() }, s.Hover(s.Background(p.ListHover))),
		).
		OnClick(func() { v.showDay(day) })
	v.dayFocus.Target(day).Bind(header)
	followTabStop(header, anchor.Get)
	header.OnKey(func(key ui.KeyEvent) bool { return v.onMonthKey(day, key) })
	header.Children(func() {
		number := ui.Text(strconv.Itoa(day.Day)).Style(s.FontSize(theme.Caption))
		if !inMonth {
			number.Style(s.TextColor(p.TextMuted))
		}
		number.Style(s.When(isToday, s.FontWeight(s.Bold), s.TextColor(p.OnPrimary)))
	})
}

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

func (v *View) onMonthKey(day components.Date, key ui.KeyEvent) bool {
	if day != v.anchor || key.Mods != 0 {
		return false
	}
	for _, binding := range monthKeys {
		if binding.key == key.Key {
			v.moveToDay(binding.move(v.anchor, v.period.FirstWeekday()))
			return true
		}
	}
	return false
}
