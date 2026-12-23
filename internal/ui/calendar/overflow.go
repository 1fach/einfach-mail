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
	allDayListWidth     float32 = 280
	allDayListMaxHeight float32 = 240
)

func (a periodAgenda) hiddenAllDayCount(day dayColumn) int {
	hidden := 0
	for _, placed := range a.time.placements[day.start:day.end] {
		if placed.allDay && placed.hidden {
			hidden++
		}
	}
	return hidden
}

func (a periodAgenda) allDay(day dayColumn) []displayEvent {
	var events []displayEvent
	for i := day.start; i < day.end; i++ {
		if a.time.placements[i].allDay {
			events = append(events, a.events[i])
		}
	}
	return events
}

func (v *View) hidesSelected(agenda periodAgenda, day dayColumn) bool {
	for i := day.start; i < day.end; i++ {
		if placed := agenda.time.placements[i]; placed.allDay && placed.hidden && v.isSelected(agenda.events[i].key) {
			return true
		}
	}
	return false
}

type moreControl struct {
	date      components.Date
	hidden    *ui.Memo[int]
	events    func() []displayEvent
	selected  func() bool
	label     func() string
	listLabel string
	// tabStop is nil for a control that is always a tab stop. A month grid's is one
	// only on the anchor's day.
	tabStop func() bool
}

func (v *View) selectsAmong(events []displayEvent) bool {
	return slices.ContainsFunc(events, func(event displayEvent) bool { return v.isSelected(event.key) })
}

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

// buildMoreControl's control takes keyboard focus back when its list closes. A
// day that fits drops a list left open.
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
			// The panel has its own width, with no minimum from the menu panel.
			panel.Style(components.GlassPanel(), s.Margin(theme.SpaceXXS, 0, 0, 0), s.MinWidth(0), s.Width(theme.Length(allDayListWidth))).
				Label(more.listLabel)
			v.buildAllDayList(more.events, open, p)
		})
	})
}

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

// chooseAllDayEvent leaves keyboard focus on the list's control, as the event
// may be hidden with no chip to take it.
func (v *View) chooseAllDayEvent(key agendaKey) {
	v.commit(func() {
		if v.isSelected(key) {
			v.openSelectedEvent()
			return
		}
		v.selected = domainshared.Some(key)
	})
}
