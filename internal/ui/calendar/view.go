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

const (
	miniMonthDayHeight float32 = 28
	// miniMonthRadius rounds a day and the ends of a run of shown days.
	miniMonthRadius float32 = 14
	// besideMainMinWidth is the room the header strip needs beside the details
	// panel, before text scaling.
	besideMainMinWidth float32 = 320
	// miniMonthWeekdayHeight is the row of weekday names.
	miniMonthWeekdayHeight float32 = 22
)

const calendarNavigationLabel = "Calendar navigation"

// prepare must run before either half of the pane is made: it has background
// results posted to this window and follows the window's region.
func (v *View) prepare() {
	v.attach()
	ui.Watch(components.RegionOf, func(region, _ i18n.Region) {
		v.commit(func() { v.followRegion(region) })
	})
}

// HasPrimaryAction is always true: New event stays in its place and is disabled
// where the account cannot create events.
func (v *View) HasPrimaryAction() bool { return true }

// BuildPrimaryAction is New event, which the workspace puts above the account
// badge.
func (v *View) BuildPrimaryAction() {
	components.PaneAction(components.PaneActionSpec{
		ID: "calendar-nav-new-event",
		Label: live(v, func() string {
			return creationButtonLabel(v.pendingCreation.Get())
		}),
		Icon:     icons.Plus,
		Disabled: live(v, func() bool { return !v.canCreate() }),
		OnClick:  v.createFromNavigation,
	})
}

// BuildNavigation leaves New event to the primary action and Today, the layout
// and Sync to the header strip, so each appears once.
func (v *View) BuildNavigation() {
	v.prepare()
	clock := components.ClockOf(v.period.Zone())
	// The month and the calendar list scroll together, so a long list of
	// calendars never pushes the month out of reach.
	ui.ScrollView().Key("calendar-nav-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).
		Role(ui.RoleRegion).Label(calendarNavigationLabel).Children(func() {
		ui.Column().Key("calendar-nav-body").Style(s.Padding(theme.SpaceL, theme.SpaceM), s.Gap(theme.SpaceL)).Children(func() {
			v.buildMiniMonth(clock)
			v.buildCalendarList()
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

func (v *View) miniMonthGrid() monthGrid {
	return monthGridOf(v.miniMonth, v.period.FirstWeekday())
}

// buildMiniMonth keeps its days by date, so a day that stays keeps the keyboard
// focus.
func (v *View) buildMiniMonth(clock func() components.LocalClock) {
	p := theme.Of()
	ui.Column().Key("calendar-mini-month").Style(s.Gap(theme.SpaceXXS)).Role(ui.RoleGroup).Label("Mini calendar").Children(func() {
		ui.Row().Key("month-header").Style(s.Align(s.Center), s.Padding(0, 0, theme.SpaceXS, theme.SpaceS)).Children(func() {
			ui.Text(live(v, func() string { return monthTitle(v.miniMonthGrid().monthStart) })).
				Style(s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.Grow(1), s.Basis(0))
			v.buildMonthStep("previous-month", "Previous month", icons.ChevronLeft, -1)
			v.buildMonthStep("next-month", "Next month", icons.ChevronRight, 1)
		})
		ui.Row().Key("month-weekdays").Style(s.MinHeight(theme.Length(miniMonthWeekdayHeight)), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(components.Derive(&v.rev, func() time.Weekday { return v.period.FirstWeekday() }).Get, func(time.Weekday) {
				for _, day := range v.miniMonthGrid().weeks[0] {
					ui.Text(weekdayAbbreviation(day)[:2]).Key("weekday-"+weekdayAbbreviation(day)).
						Style(s.FontSize(theme.Micro), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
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
					v.buildMiniMonthDay(start.AddDays(offset), offset, clock)
				}
			})
		})
	})
}

// buildMonthStep is a 28 px ghost button, which turns the mini month.
func (v *View) buildMonthStep(id, label string, icon *ui.SVG, months int) {
	components.GhostIconButton(func() components.GlassPillAction {
		return components.GlassPillAction{ID: id, Label: label, Icon: icon, OnClick: func() { v.turnMiniMonth(months) }}
	}, theme.ControlHeightSmall, theme.IconS)
}

func (v *View) turnMiniMonth(months int) {
	v.commit(func() { v.miniMonth = addMonths(v.miniMonth, months) })
}

// buildMiniMonthDay shows the days of the period as one strip, rounded at the
// ends of a run in the row, and today as an accent disc.
func (v *View) buildMiniMonthDay(day components.Date, offset int, clock func() components.LocalClock) {
	p := theme.Of()
	inPeriod := components.Derive(&v.rev, func() bool { return v.period.Contains(day) })
	startsRun := components.Derive(&v.rev, func() bool { return offset == 0 || !v.period.Contains(day.AddDays(-1)) })
	endsRun := components.Derive(&v.rev, func() bool { return offset == 6 || !v.period.Contains(day.AddDays(1)) })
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
			s.Grow(1), s.Basis(0), s.Height(theme.Length(miniMonthDayHeight)), s.Radius(miniMonthRadius), s.Align(s.Center), s.Justify(s.Center),
			s.When(func() bool { return !inPeriod.Get() }, s.Hover(s.Background(p.ListHover))),
			s.Dynamic(func() s.Attr {
				if !inPeriod.Get() {
					return s.Of()
				}
				left, right := float32(0), float32(0)
				if startsRun.Get() {
					left = miniMonthRadius
				}
				if endsRun.Get() {
					right = miniMonthRadius
				}
				return s.Of(s.Background(p.ListActive), s.Radius(left, right, right, left))
			}),
			s.When(isToday, s.Background(p.Primary), s.Radius(miniMonthRadius)),
		).
		OnClick(func() { v.ShowDate(day) }).
		Children(func() {
			ui.Text(strconv.Itoa(day.Day)).Style(
				s.FontSize(theme.Caption),
				s.When(outside, s.TextColor(outsideMonthDay(p))),
				s.When(isToday, s.FontWeight(s.Semibold), s.TextColor(p.OnPrimary)),
			)
		})
}

// bodyShape says which view of the period is made. The month grid is made anew
// for another month or first weekday, while the time grid and the agenda follow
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

func (v *View) BuildContent(mode func() components.NavigationMode) {
	v.prepare()
	v.showToasts()
	p := theme.Of()
	clock := components.ClockOf(v.period.Zone())
	agenda := ui.NewMemoFunc(func() periodAgenda {
		v.rev.Follow()
		clock()
		return v.periodAgenda()
	}, nil)
	size := ui.Current().Size()
	// The panel stands beside the header strip where the strip keeps the room it
	// needs. In a narrow window it sits under the strip, beside the grid. Two
	// slots hold it, so a change of width remounts only the panel, never the
	// grid.
	beside := func() bool {
		return size.Get().Width-mode().Width() >= detailsWidth+theme.Scaled(besideMainMinWidth)
	}
	ui.Row().Key("calendar-content").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Key("calendar-main").Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			v.buildHeader(p)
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
				ui.Show(func() bool { return !beside() }, func() { v.buildEventDetails(agenda) })
			})
		})
		ui.Show(beside, func() { v.buildEventDetails(agenda) })
		v.buildComposerPanel(mode)
	})
	v.buildQuestions()
	v.buildResponder()
}

// outsideMonthDay is the digits of a day of another month in the mini month.
// The day can be clicked, so it is not drawn as a disabled control: it is the
// most muted text that still reads at 4.5:1 on the sidebar and on the strip.
func outsideMonthDay(p theme.Palette) s.Color { return p.TextSubtle }
