package calendar

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/i18n"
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

// prepare runs before either half of the pane is made: it has background
// results posted to this window and follows the window's region.
func (v *View) prepare() {
	v.attach()
	ui.Watch(components.RegionOf, func(region, _ i18n.Region) {
		v.commit(func() { v.followRegion(region) })
	})
}

// BuildNavigation builds the calendar's navigation pane: the creation entry
// point, the mini month and the calendar list. Today, the layout and Sync live
// in the header strip, so each appears once.
func (v *View) BuildNavigation() {
	v.prepare()
	clock := components.ClockOf(v.period.Zone())
	ui.Column().Key("calendar-nav").Style(s.Grow(1), s.Padding(theme.SpaceM), s.Gap(theme.SpaceM)).Children(func() {
		components.PaneAction(components.PaneActionSpec{
			ID: "calendar-nav-new-event",
			Label: live(v, func() string {
				label, _ := creationAction(v.pendingCreation.Get())
				return label
			}),
			Icon:     icons.Plus,
			Disabled: live(v, func() bool { return !v.canCreate() }),
			OnClick:  v.createFromNavigation,
		})
		// The month and the calendar list scroll together, so a long list of
		// calendars never pushes the month out of reach.
		ui.ScrollView().Key("calendar-nav-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).
			Role(ui.RoleRegion).Label(calendarNavigationLabel).Children(func() {
			ui.Column().Key("calendar-nav-body").Style(s.Gap(theme.SpaceL)).Children(func() {
				v.buildMiniMonth(clock)
				v.buildCalendarList()
			})
		})
	})
}

// createFromNavigation closes the drawer before the composer opens: a press in
// the dialog would close it and take the focus from the dialog.
func (v *View) createFromNavigation() {
	if v.closeDrawer != nil {
		v.closeDrawer()
	}
	v.OpenCreateComposer()
}

// miniMonthGrid is the grid of the month the picker shows.
func (v *View) miniMonthGrid() monthGrid {
	return monthGridOf(v.miniMonth, v.period.FirstWeekday())
}

// buildMiniMonth builds the month a person picks a day from. Its days are kept
// by date, so a day that stays keeps the keyboard focus.
func (v *View) buildMiniMonth(clock func() components.LocalClock) {
	p := theme.Of()
	ui.Column().Key("calendar-mini-month").Style(s.Gap(theme.SpaceXXS)).Role(ui.RoleGroup).Label("Mini calendar").Children(func() {
		ui.Row().Key("month-header").Style(s.Align(s.Center)).Children(func() {
			iconButton("previous-month", "Previous month", icons.ChevronLeft, func() { v.turnMiniMonth(-1) })
			ui.Text(live(v, func() string { return monthTitle(v.miniMonthGrid().monthStart) })).
				Style(s.FontWeight(s.Bold), s.Grow(1), s.Basis(0), s.TextAlign(s.Center))
			iconButton("next-month", "Next month", icons.ChevronRight, func() { v.turnMiniMonth(1) })
		})
		ui.Row().Key("month-weekdays").Children(func() {
			ui.DynamicOn(components.Derive(&v.rev, func() time.Weekday { return v.period.FirstWeekday() }).Get, func(time.Weekday) {
				for _, day := range v.miniMonthGrid().weeks[0] {
					ui.Text(weekdayAbbreviation(day)[:2]).Key("weekday-"+weekdayAbbreviation(day)).
						Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
				}
			})
		})
		weeks := live(v, func() []components.Date {
			var starts []components.Date
			for _, week := range v.miniMonthGrid().weeks {
				starts = append(starts, week[0])
			}
			return starts
		})
		ui.For(weeks, func(start components.Date) components.Date { return start }, func(start components.Date) {
			ui.Row().Key("month-week-" + dateKey(start)).Children(func() {
				for offset := range 7 {
					v.buildMiniMonthDay(start.AddDays(offset), clock)
				}
			})
		})
	})
}

func (v *View) turnMiniMonth(months int) {
	v.commit(func() { v.miniMonth = addMonths(v.miniMonth, months) })
}

func (v *View) buildMiniMonthDay(day components.Date, clock func() components.LocalClock) {
	p := theme.Of()
	inPeriod := components.Derive(&v.rev, func() bool { return v.period.Contains(day) })
	isToday := components.Derive(&v.rev, func() bool {
		clock()
		return day == v.today()
	})
	outside := components.Derive(&v.rev, func() bool { return !v.miniMonthGrid().inMonth(day) })
	label := func() string {
		v.rev.Follow()
		label := fullDateLabel(day)
		if isToday.Get() {
			label += ", today"
		}
		if inPeriod.Get() {
			label += shownLabel(v.period.Kind())
		}
		return label
	}
	ui.ButtonBase().Key("day-"+dateKey(day)).
		Label(label).
		AccessSelected(inPeriod).
		Style(
			s.Grow(1), s.Basis(0), s.Height(theme.Length(miniMonthDayHeight)), s.Radius(theme.RadiusControl), s.Align(s.Center), s.Justify(s.Center),
			s.When(inPeriod, s.Background(p.ListActive)),
			s.When(func() bool { return !inPeriod.Get() }, s.Hover(s.Background(p.ListHover))),
			s.When(isToday, s.BorderWidth(1), s.BorderColor(p.Primary)),
		).
		OnClick(func() { v.ShowDate(day) }).
		Children(func() {
			ui.Text(strconv.Itoa(day.Day)).Style(
				s.FontSize(theme.Caption),
				s.When(outside, s.TextColor(p.TextMuted)),
				s.When(isToday, s.FontWeight(s.Bold), s.TextColor(p.TextAccent)),
			)
		})
}

func iconButton(key, label string, svg *ui.SVG, onClick func()) ui.Element {
	return ui.Button("").Key(key).Label(label).Tooltip(label).OnClick(onClick).
		Children(func() { ui.Icon(svg).Style(s.FontSize(func() float32 { return theme.Body() + 2 })) })
}

// bodyShape says which view of the period is made. The month grid is made anew
// for another month or first weekday; the time grid and the agenda follow
// their period in place.
type bodyShape struct {
	agenda, month bool
	start         components.Date
	firstWeekday  time.Weekday
}

func (v *View) bodyShape() bodyShape {
	v.rev.Follow()
	switch {
	case v.Layout() == LayoutAgenda:
		return bodyShape{agenda: true}
	case v.period.Kind() == PeriodMonth:
		return bodyShape{month: true, start: v.period.Start(), firstWeekday: v.period.FirstWeekday()}
	default:
		return bodyShape{}
	}
}

// BuildContent builds the period: its header strip, the status bars, the grid
// or agenda, the selected event's details and the event dialog.
func (v *View) BuildContent(_ func() components.NavigationMode) {
	v.prepare()
	v.showToasts()
	p := theme.Of()
	clock := components.ClockOf(v.period.Zone())
	agenda := ui.NewMemoFunc(func() periodAgenda {
		v.rev.Follow()
		clock()
		return v.periodAgenda()
	}, nil)
	ui.Column().Key("calendar-content").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		v.buildHeader(p, clock)
		v.buildNotices()
		ui.Row().Key("calendar-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.DynamicOn(v.bodyShape, func(shape bodyShape) {
				switch {
				case shape.agenda:
					v.buildAgenda(agenda)
				case shape.month:
					v.buildMonthGrid(agenda)
				default:
					v.buildGrid(agenda)
				}
			})
			v.buildEventDetails(agenda)
		})
	})
	v.buildComposer()
	v.buildResponder()
}
