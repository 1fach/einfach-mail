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
	allDayListWidth     float32 = 260
	allDayListMaxHeight float32 = 240
	// menuRowGap, menuRowPadStart and menuRowPadEnd are the design's menu row.
	menuRowGap      float32 = 10
	menuRowPadStart float32 = 8
	menuRowPadEnd   float32 = 10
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
	// place styles the control where it sits, after the look the all-day row gives.
	place s.Attr
	// times adds each event's start to the list, which a day of the month holds
	// in one list with all-day and timed events.
	times bool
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
		control.Style(more.place)
		if more.tabStop != nil {
			followTabStop(control, more.tabStop)
		}
		control.Children(func() {
			ui.Text(func() string { return "+" + strconv.Itoa(more.hidden.Get()) + " more" }).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.SingleLine(true),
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
			v.buildAllDayList(more.events, open, more.times, p)
		})
	})
}

func (v *View) buildAllDayList(events func() []displayEvent, open *ui.Signal[bool], times bool, p theme.Palette) {
	ui.ScrollView().Key("all-day-list").Style(s.MaxHeight(theme.Length(allDayListMaxHeight))).Children(func() {
		ui.Column().Style(s.Gap(1)).Children(func() {
			ui.ForStore(events, displayEvent.drawn, func(item *ui.Store[displayEvent]) {
				v.buildAllDayListRow(item, open, times, p)
			})
		})
	})
}

// buildAllDayListRow is a row of a menu: the calendar's dot, the title and, for
// a list of days with timed events, the start. The wash of the menu's highlight
// marks the row under the pointer or the keys. The selected one keeps its
// calendar's outline.
func (v *View) buildAllDayListRow(item *ui.Store[displayEvent], open *ui.Signal[bool], times bool, p theme.Palette) {
	key := item.Peek().key
	look := v.lookOf(key, item.Get, p)
	look.flat = true
	ui.ButtonBase().Key("all-day-list-card-"+eventKey(key)).
		Label(func() string { return eventAccessibleLabel(item.Get()) }).
		AccessSelected(look.selected).
		Style(
			s.MinHeight(theme.Length(theme.MenuRowHeight)), s.Radius(theme.RadiusXS), s.Padding(0, menuRowPadEnd, 0, menuRowPadStart), s.Align(s.Center),
			s.Hover(s.Background(p.ListActive)), s.Focused(s.Background(p.ListActive)),
			s.Dynamic(func() s.Attr {
				if look.selected() {
					return look.surface()
				}
				return s.Of()
			}),
		).
		OnClick(func() {
			open.Set(false)
			v.chooseAllDayEvent(key)
		}).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(menuRowGap), s.Align(s.Center)).Children(func() {
				buildCalendarDot(look.dotColor)
				ui.Text(func() string { return eventSubject(item.Get().event) }).
					Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(theme.Label), s.FontWeight(s.Medium), s.SingleLine(true))
				if times {
					ui.Text(func() string { return item.Get().startLabel }).
						Style(s.NoShrink(true), s.FontSize(theme.Label), s.TextColor(p.TextMuted), s.SingleLine(true))
				}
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
