package calendar

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// miniMonthDayHeight is the height of a day of the month picker at the usual
// text size.
const miniMonthDayHeight float32 = 28

// calendarNavigationLabel names the navigation pane's scrolling region.
const calendarNavigationLabel = "Calendar navigation"

// prepare runs before either half of the pane builds: it keeps the window's
// services for background redraws and applies finished background work.
func (v *View) prepare() {
	v.captureServices()
	v.flushUpdates()
	v.followRegion(components.RegionOf())
}

// BuildNavigation builds the calendar's navigation pane: the creation entry
// point, the mini month and the calendar list. Today, the layout and Sync live
// in the header strip, so each appears once.
func (v *View) BuildNavigation(mode components.NavigationMode) {
	v.prepare()
	rail := mode == components.NavRail
	ui.Column().Key("calendar-nav").Style(s.Grow(1), s.Padding(theme.SpaceM), s.Gap(theme.SpaceM)).Children(func() {
		label, _ := creationAction(v.pendingCreation.Get())
		components.PaneAction(components.PaneActionSpec{
			ID:       "calendar-nav-new-event",
			Label:    label,
			Icon:     icons.Plus,
			IconOnly: rail,
			Disabled: !v.canCreate(),
			OnClick:  v.OpenCreateComposer,
		})
		if rail {
			return
		}
		// The month and the calendar list scroll together, so a long list of
		// calendars never pushes the month out of reach.
		ui.ScrollView().Key("calendar-nav-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).
			Role(ui.RoleRegion).Label(calendarNavigationLabel).Children(func() {
			ui.Column().Key("calendar-nav-body").Style(s.Gap(theme.SpaceL)).Children(func() {
				v.buildMiniMonth()
				v.buildCalendarList()
			})
		})
	})
}

// buildMiniMonth builds the month a person picks a day from.
func (v *View) buildMiniMonth() {
	p := theme.Of()
	grid := monthGridOf(v.miniMonth, v.period.FirstWeekday())
	today := v.today()
	ui.Column().Key("calendar-mini-month").Style(s.Gap(theme.SpaceXXS)).Role(ui.RoleGroup).Label("Mini calendar").Children(func() {
		ui.Row().Key("month-header").Style(s.Align(s.Center)).Children(func() {
			iconButton("previous-month", "Previous month", icons.ChevronLeft, func() { v.miniMonth = addMonths(v.miniMonth, -1) })
			ui.Text(monthTitle(grid.monthStart)).Style(s.FontWeight(s.Bold), s.Grow(1), s.Basis(0), s.TextAlign(s.Center))
			iconButton("next-month", "Next month", icons.ChevronRight, func() { v.miniMonth = addMonths(v.miniMonth, 1) })
		})
		ui.Row().Key("month-weekdays").Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, day := range grid.weeks[0] {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(weekdayAbbreviation(day)[:2]).Key("weekday-"+weekdayAbbreviation(day)).
					Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
			}
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for w, week := range grid.weeks {
			ui.Row().Key("month-week-" + strconv.Itoa(w)).Children(func() {
				for _, day := range week {
					v.buildMiniMonthDay(grid, day, today)
				}
			})
		}
	})
}

func (v *View) buildMiniMonthDay(grid monthGrid, day, today components.Date) {
	p := theme.Of()
	inPeriod := v.period.Contains(day)
	label := fullDateLabel(day)
	if day == today {
		label += ", today"
	}
	if inPeriod {
		label += shownLabel(v.period.Kind())
	}
	cell := ui.ButtonBase().Key("day-"+dateKey(day)).
		Label(label).
		AccessSelected(inPeriod).
		Style(s.Grow(1), s.Basis(0), s.Height(theme.Scaled(miniMonthDayHeight)), s.Radius(theme.RadiusControl), s.Align(s.Center), s.Justify(s.Center)).
		OnClick(func() { v.ShowDate(day) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case inPeriod:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		cell.Background(p.ListActive)
	case cell.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		cell.Background(p.ListHover)
	}
	if day == today {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		cell.Border(1, p.Primary)
	}
	cell.Children(func() {
		text := ui.Text(strconv.Itoa(day.Day)).Style(s.FontSize(theme.Caption()))
		if !grid.inMonth(day) {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			text.TextColor(p.TextMuted)
		}
		if day == today {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			text.Bold().TextColor(p.TextAccent)
		}
	})
}

func iconButton(key, label string, svg *ui.SVG, onClick func()) ui.Element {
	return ui.Button("").Key(key).Label(label).Tooltip(label).OnClick(onClick).
		Children(func() { ui.Icon(svg).Style(s.FontSize(theme.Body() + 2)) })
}

// BuildContent builds the period: its header strip, the status bars, the grid
// or agenda, the selected event's details and the event dialog.
func (v *View) BuildContent(mode components.NavigationMode) {
	v.prepare()
	v.flushToast()
	p := theme.Of()
	agenda := v.periodAgenda()
	ui.Column().Key("calendar-content").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		v.buildHeader(p)
		v.buildNotices()
		ui.Row().Key("calendar-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			switch {
			case v.Layout() == LayoutAgenda:
				v.buildAgenda(agenda)
			case v.period.Kind() == PeriodMonth:
				v.buildMonthGrid(agenda)
			default:
				v.buildGrid(agenda)
			}
			v.buildEventDetails(agenda)
		})
	})
	v.buildComposer()
	v.buildResponder()
}
