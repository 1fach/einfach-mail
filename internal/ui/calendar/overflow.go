package calendar

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	domainshared "einfach-mail/internal/domain/shared"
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
func (a weekAgenda) hiddenAllDayCount(day dayColumn) int {
	hidden := 0
	for _, placed := range a.time.placements[day.start:day.end] {
		if placed.allDay && placed.hidden {
			hidden++
		}
	}
	return hidden
}

// allDay returns every all-day event of day, shown or hidden, in flat order.
func (a weekAgenda) allDay(day dayColumn) []displayEvent {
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
func (v *View) hidesSelected(agenda weekAgenda, day dayColumn) bool {
	for i := day.start; i < day.end; i++ {
		if placed := agenda.time.placements[i]; placed.allDay && placed.hidden && v.isSelected(agenda.events[i].key) {
			return true
		}
	}
	return false
}

// buildAllDayMore builds the "+N more" control of the day at index d and the
// list of the day's all-day events it opens. A day that fits the cap has
// neither, and drops a list left open.
func (v *View) buildAllDayMore(c *ui.Context, agenda weekAgenda, d int, p theme.Palette) {
	day := agenda.days[d]
	open := &v.allDayListOpen[d]
	hidden := agenda.hiddenAllDayCount(day)
	if hidden == 0 {
		*open = false
		return
	}
	selected := v.hidesSelected(agenda, day)
	more := ui.ButtonBase(c.Key("all-day-more-"+dateKey(day.date))).
		Label(moreAllDayLabel(hidden, day.date, selected)).
		AccessSelected(selected).
		Height(theme.Scaled(c, allDayChipHeight)-theme.SpaceXXS).
		Margin(0, 1).
		Padding(theme.SpaceXXS, theme.SpaceXS).
		Radius(theme.RadiusControl).
		AlignItems(ui.Center)
	switch {
	case selected:
		more.Background(p.Primary)
	case more.Hovered():
		more.Background(p.ListHover)
	}
	if more.Clicked() {
		*open = !*open
	}
	more.Children(func() {
		text := ui.Text(c, "+"+strconv.Itoa(hidden)+" more").FontSize(theme.Caption(c)).Bold().SingleLine()
		if selected {
			text.TextColor(p.OnPrimary)
		} else {
			text.TextColor(p.TextAccent)
		}
	})
	ui.PopoverBase(c, more, open, func(panel ui.Element) {
		panel.Margin(theme.SpaceXXS, 0, 0, 0).Padding(theme.SpaceXS).
			Radius(theme.RadiusCard).Background(p.Elevated).Border(1, p.Divider).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.2)).
			Width(theme.Scaled(c, allDayListWidth)).Label("All-day events on " + dateLabel(day.date))
		v.buildAllDayList(c, agenda.allDay(day), open, p)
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
					row.Background(p.Primary)
				case row.Hovered():
					row.Background(p.ListHover)
				}
				row.Children(func() {
					title := ui.Text(c, eventSubject(event.event)).FontSize(theme.Caption(c)).Bold().SingleLine()
					if selected {
						title.TextColor(p.OnPrimary)
					}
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
