package calendar

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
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
	hidden *ui.Memo[int]
	events func() []displayEvent
	// selected says the selected event is among the hidden ones; label and
	// listLabel name the control and the list.
	selected  func() bool
	label     func() string
	listLabel string
	// tabStop says whether the control is a tab stop, nil for always. A month
	// grid's is only the anchor's day's.
	tabStop func() bool
}

// selectsAmong reports whether the selected event is one of events.
func (v *View) selectsAmong(events []displayEvent) bool {
	return slices.ContainsFunc(events, func(event displayEvent) bool { return v.isSelected(event.key) })
}

// buildAllDayMore builds the "+N more" control of date's all-day events.
func (v *View) buildAllDayMore(agenda *ui.Memo[periodAgenda], date components.Date, p theme.Palette) {
	events := func() []displayEvent {
		shown := agenda.Get()
		return shown.allDay(shown.column(date))
	}
	hidden := ui.NewMemo(func() int {
		shown := agenda.Get()
		return shown.hiddenAllDayCount(shown.column(date))
	})
	selected := components.Derive(&v.rev, func() bool {
		shown := agenda.Get()
		return v.hidesSelected(shown, shown.column(date))
	})
	v.buildMoreControl(moreControl{
		date: date, hidden: hidden, events: events, selected: selected.Get,
		label:     func() string { return moreLabel(hidden.Get(), "all-day events", date, selected.Get()) },
		listLabel: "All-day events on " + dateLabel(date),
	}, p)
}

// buildMoreControl builds the control that opens a day's list of events, which
// it keeps keyboard focus on when the list closes. A day that fits has no
// control, and drops a list left open.
func (v *View) buildMoreControl(more moreControl, p theme.Palette) {
	fits := ui.NewMemo(func() bool { return more.hidden.Get() == 0 })
	ui.Watch(fits.Get, func(fits, _ bool) {
		if fits {
			v.closeMore(more.date)
		}
	})
	ui.Show(func() bool { return !fits.Get() }, func() {
		open := v.moreOpen(more.date)
		control := ui.ButtonBase().Key("all-day-more-"+dateKey(more.date)).
			Label(more.label).
			AccessSelected(more.selected).
			Style(
				s.Height(chipHeight), s.Margin(0, 1), s.Padding(theme.SpaceXXS, theme.SpaceXS), s.Radius(theme.RadiusControl), s.Align(s.Center),
				s.When(more.selected, s.Background(p.Primary)),
				s.When(func() bool { return !more.selected() }, s.Hover(s.Background(p.ListHover))),
			).
			OnClick(func() { open.Set(!open.Peek()) })
		if more.tabStop != nil {
			followTabStop(control, more.tabStop)
		}
		control.Children(func() {
			ui.Text(func() string { return "+" + strconv.Itoa(more.hidden.Get()) + " more" }).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.SingleLine(true),
				s.TextColor(func() s.Color {
					if more.selected() {
						return p.OnPrimary
					}
					return p.TextAccent
				}),
			)
		})
		ui.PopoverBase(control, open, func(panel ui.Element) {
			// The list is frosted glass like every menu, but a list of events:
			// its own width, with no minimum from the menu panel.
			panel.Style(components.GlassPanel(), s.Margin(theme.SpaceXXS, 0, 0, 0), s.MinWidth(0), s.Width(theme.Length(allDayListWidth))).
				Label(more.listLabel)
			v.buildAllDayList(more.events, open, p)
		})
	})
}

// buildAllDayList lists a day's all-day events. Choosing one selects it,
// as a click on a chip does, and closes the list; choosing the selected one
// opens it.
func (v *View) buildAllDayList(events func() []displayEvent, open *ui.Signal[bool], p theme.Palette) {
	ui.ScrollView().Key("all-day-list").Style(s.MaxHeight(theme.Length(allDayListMaxHeight))).Children(func() {
		ui.Column().Style(s.Gap(theme.SpaceXXS)).Children(func() {
			ui.ForStore(events, displayEvent.drawn, func(item *ui.Store[displayEvent]) {
				v.buildAllDayListRow(item, open, p)
			})
		})
	})
}

func (v *View) buildAllDayListRow(item *ui.Store[displayEvent], open *ui.Signal[bool], p theme.Palette) {
	key := item.Peek().key
	look := v.lookOf(key, item.Get, p)
	ui.ButtonBase().Key("all-day-list-card-"+eventKey(key)).
		Label(func() string { return eventAccessibleLabel(item.Get()) }).
		AccessSelected(look.selected).
		Style(
			s.Radius(theme.RadiusControl), s.Padding(theme.SpaceXS, theme.SpaceS),
			s.When(func() bool { return !look.selected() }, s.Hover(s.Background(p.ListHover))),
			s.Dynamic(func() s.Attr {
				if look.selected() {
					return s.Background(look.colors().SelectedFill)
				}
				return s.Of()
			}),
		).
		OnClick(func() {
			open.Set(false)
			v.chooseAllDayEvent(key)
		}).
		Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				buildCalendarDot(look.dotColor)
				buildChipTitle(look)
			})
		})
}

// chooseAllDayEvent selects an event of the all-day list, or opens it when it
// is already selected. It leaves keyboard focus to the list's control: the
// event may be hidden, with no chip to take it.
func (v *View) chooseAllDayEvent(key agendaKey) {
	v.commit(func() {
		if v.isSelected(key) {
			v.openSelectedEvent()
			return
		}
		v.selected = domainshared.Some(key)
	})
}
