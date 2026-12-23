package calendar

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// allDayListWidth is the width of the list a "+N more" control opens.
	allDayListWidth float32 = 280
	// allDayListMaxHeight keeps a very crowded day's list scrolling inside it.
	allDayListMaxHeight float32 = 240
)

// hiddenAllDayCount is how many all-day events of day the grid does not draw
// as chips.
func (a periodAgenda) hiddenAllDayCount(day dayColumn) int {
	hidden := 0
	for _, placed := range a.time.placements[day.start:day.end] {
		if placed.allDay && placed.hidden {
			hidden++
		}
	}
	return hidden
}

// allDay returns every all-day event of day, shown or hidden, in flat order.
func (a periodAgenda) allDay(day dayColumn) []displayEvent {
	var events []displayEvent
	for i := day.start; i < day.end; i++ {
		if a.time.placements[i].allDay {
			events = append(events, a.events[i])
		}
	}
	return events
}

// hidesSelected reports whether the selected event is an all-day event of day
// that the grid does not draw as a chip.
func (v *View) hidesSelected(agenda periodAgenda, day dayColumn) bool {
	for i := day.start; i < day.end; i++ {
		if placed := agenda.time.placements[i]; placed.allDay && placed.hidden && v.isSelected(agenda.events[i].key) {
			return true
		}
	}
	return false
}

// moreControl describes a "+N more" control and the list of a day's events it
// opens.
type moreControl struct {
	date components.Date
	// hidden is how many events the day does not draw, and events the whole
	// list the control opens.
	hidden int
	events []displayEvent
	// selected says the selected event is among the hidden ones; label and
	// listLabel name the control and the list.
	selected         bool
	label, listLabel string
	// tabStop says the control is a tab stop. A month grid's is only the
	// anchor's day's.
	tabStop bool
}

// selectsAmong reports whether the selected event is one of events.
func (v *View) selectsAmong(events []displayEvent) bool {
	return slices.ContainsFunc(events, func(event displayEvent) bool { return v.isSelected(event.key) })
}

// buildAllDayMore builds the "+N more" control of the day at index d and the
// list of the day's all-day events it opens. A day that fits the cap has
// neither, and drops a list left open.
func (v *View) buildAllDayMore(c *ui.Context, agenda periodAgenda, d int, p theme.Palette) {
	day := agenda.days[d]
	hidden := agenda.hiddenAllDayCount(day)
	if hidden == 0 {
		v.closeMore(day.date)
		return
	}
	selected := v.hidesSelected(agenda, day)
	v.buildMoreControl(c, moreControl{
		date: day.date, hidden: hidden, events: agenda.allDay(day), selected: selected, tabStop: true,
		label:     moreLabel(hidden, "all-day events", day.date, selected),
		listLabel: "All-day events on " + dateLabel(day.date),
	}, p)
}

// buildMoreControl builds the control that opens a day's list of events, which
// it keeps keyboard focus on when the list closes.
func (v *View) buildMoreControl(c *ui.Context, more moreControl, p theme.Palette) {
	open := v.moreOpen(more.date)
	control := ui.ButtonBase(c.Key("all-day-more-"+dateKey(more.date))).
		Label(more.label).
		TabStop(more.tabStop).
		AccessSelected(more.selected).
		Height(theme.Scaled(c, allDayChipHeight)-theme.SpaceXXS).
		Margin(0, 1).
		Padding(theme.SpaceXXS, theme.SpaceXS).
		Radius(theme.RadiusControl).
		AlignItems(ui.Center)
	switch {
	case more.selected:
		control.Background(p.Primary)
	case control.Hovered():
		control.Background(p.ListHover)
	}
	if control.Clicked() {
		*open = !*open
	}
	control.Children(func() {
		text := ui.Text(c, "+"+strconv.Itoa(more.hidden)+" more").FontSize(theme.Caption(c)).Bold().SingleLine()
		if more.selected {
			text.TextColor(p.OnPrimary)
		} else {
			text.TextColor(p.TextAccent)
		}
	})
	glass := components.GlassMenuOptions(c)
	ui.PopoverBase(c, control, open, func(panel ui.Element) {
		// The list is frosted glass like every menu, but a list of events: its
		// own width, with the menu panel's minimum width lifted.
		glass.Panel(panel)
		panel.Margin(theme.SpaceXXS, 0, 0, 0).MinWidth(0).
			Width(theme.Scaled(c, allDayListWidth)).Label(more.listLabel)
		v.buildAllDayList(c, more.events, open, p)
	})
}

// buildAllDayList lists a day's all-day events. Choosing one selects it,
// as a click on a chip does, and closes the list; choosing the selected one
// opens it.
func (v *View) buildAllDayList(c *ui.Context, events []displayEvent, open *bool, p theme.Palette) {
	ui.Scroll(c.Key("all-day-list")).MaxHeight(theme.Scaled(c, allDayListMaxHeight)).Children(func() {
		ui.Column(c).Gap(theme.SpaceXXS).Children(func() {
			for _, event := range events {
				key := event.key
				selected := v.isSelected(key)
				row := ui.ButtonBase(c.Key("all-day-list-card-"+eventKey(key))).
					Label(eventAccessibleLabel(event)).
					AccessSelected(selected).
					Radius(theme.RadiusControl).
					Padding(theme.SpaceXS, theme.SpaceS).
					OnClick(func() {
						*open = false
						v.chooseAllDayEvent(key)
					})
				switch {
				case selected:
					row.Background(v.colorsOf(event, p).SelectedFill)
				case row.Hovered():
					row.Background(p.ListHover)
				}
				row.Children(func() {
					ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
						v.buildCalendarDot(c, event, selected, p)
						v.buildChipTitle(c, event, selected, p)
					})
				})
			}
		})
	})
}

// chooseAllDayEvent selects an event of the all-day list, or opens it when it
// is already selected. It leaves keyboard focus to the list's control: the
// event may be hidden, with no chip to take it.
func (v *View) chooseAllDayEvent(key agendaKey) {
	if v.isSelected(key) {
		v.openSelectedEvent()
		return
	}
	v.selected = domainshared.Some(key)
}
