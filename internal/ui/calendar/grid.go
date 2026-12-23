package calendar

import (
	"fmt"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// Sizes of the grid at the usual text size. Each holds a line of text, so a
// view reads them through [theme.Scaled] and they grow with the desktop's text
// size.
const (
	hourHeight       float32 = 64
	timeAxisWidth    float32 = 56
	dayHeaderHeight  float32 = 48
	allDayChipHeight float32 = 24
	// eventStripeWidth is the width of the stripe in a calendar's accent color
	// at the start of an event bar.
	eventStripeWidth float32 = 3
	// nowDotSize is the diameter of the dot that starts the current-time line.
	nowDotSize float32 = 8
)

// minuteOffset is the distance of minute below midnight in the hour grid.
func minuteOffset(minute int) float32 {
	return float32(minute) * theme.Scaled(hourHeight) / 60
}

// eventsKnown says the shown events are final enough to place the opening
// scroll: the cache showed some, or the refresh has finished. A cold cache
// would otherwise open at the working day, and an event before it that the
// sync brings in would be scrolled out of sight.
func (v *View) eventsKnown() bool {
	return len(v.events) > 0 || v.status == statusUpToDate || v.status == statusFailed
}

// buildGrid builds a day, work week or week as day columns: a header strip, an
// all-day row and a scrolling 24-hour timeline. Events keep the period's flat
// order in the tree, so Tab and assistive technology read them as the agenda
// does.
func (v *View) buildGrid(agenda periodAgenda) {
	p := theme.Of()
	if !v.hoursOpened && v.eventsKnown() {
		v.hoursScroll.Y = minuteOffset(agenda.time.openingMinute())
		v.hoursOpened = true
	}
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("calendar-grid").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(p.Card)).
		Role(ui.RoleGroup).Label(v.period.Kind().String() + " grid").Children(func() {
		// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Key("grid-days").Style(s.Height(theme.Scaled(dayHeaderHeight)), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Key("axis-corner").Style(s.Width(theme.Scaled(timeAxisWidth)), s.NoShrink(true))
			for _, day := range agenda.days {
				v.buildDayHeader(day, p)
			}
		})
		if agenda.time.allDayRows > 0 {
			v.buildAllDayRow(agenda, p)
		}
		v.buildLoadingSpinner(theme.Scaled(dayHeaderHeight) + theme.SpaceXL)
		ui.ScrollView().Key("grid-hours").TrackScroll(&v.hoursScroll).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): .Height(minuteOffset(minutesPerDay)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("grid-timeline").Style(s.Height(minuteOffset(minutesPerDay)), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
				buildTimeAxis(p, v.hourCycle)
				for _, day := range agenda.days {
					v.buildDayColumn(agenda, day, p)
				}
			})
		})
	})
}

// buildDayHeader names a day on one line, as "Mon 11". Today's number sits on
// an accent pill, so it stands out without color alone: its heading says so.
func (v *View) buildDayHeader(day dayColumn, p theme.Palette) {
	header := ui.Row().Key("header-"+dateKey(day.date)).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceXS)).
		Role(ui.RoleHeading).Level(3).Label(dayHeaderLabel(day.date, day.isToday))
	header.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		weekday := ui.Text(weekdayAbbreviation(day.date)).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true))
		if !day.isToday {
			ui.Text(strconv.Itoa(day.date.Day)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			return
		}
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		weekday.TextColor(p.TextAccent)
		// TODO(mygo 1.0): .Background(p.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Key("today-number").Style(s.Padding(theme.SpaceXXS, theme.SpaceS, theme.SpaceXXS, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(p.Primary)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.OnPrimary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(strconv.Itoa(day.date.Day)).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.TextColor(p.OnPrimary))
		})
	})
}

func (v *View) buildAllDayRow(agenda periodAgenda, p theme.Palette) {
	height := float32(agenda.time.allDayRows)*theme.Scaled(allDayChipHeight) + theme.SpaceXS*2
	// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("grid-all-day").Style(s.Height(height), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		// The label shares the first chip's line: its box starts at the
		// column's top padding and is as tall as a chip.
		ui.Row().Key("all-day-label").Style(s.Width(theme.Scaled(timeAxisWidth)), s.NoShrink(true), s.Height(theme.Scaled(allDayChipHeight)-theme.SpaceXXS), s.AlignSelf(s.Start), s.Margin(theme.SpaceXS, 0, 0, 0), s.Padding(0, theme.SpaceXS), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("All day").Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
		})
		for d, day := range agenda.days {
			// The column fills the row, so the room under and beside the chips
			// is an empty day area with the menu of the day.
			column := ui.Column().Key("all-day-"+dateKey(day.date)).Style(s.Grow(1), s.Basis(0), s.AlignSelf(s.Stretch), s.Padding(theme.SpaceXS, theme.SpaceXXS), s.Gap(0))
			v.slotMenu(column, day.date, noSlotMinute)
			column.Children(func() {
				for i := day.start; i < day.end; i++ {
					if placed := agenda.time.placements[i]; placed.allDay && !placed.hidden {
						v.buildEventCard(agenda.events[i], p).Style(s.Height(theme.Scaled(allDayChipHeight) - theme.SpaceXXS))
					}
				}
				v.buildAllDayMore(agenda, d, p)
			})
		}
	})
}

// buildTimeAxis labels the hours on hourCycle.
func buildTimeAxis(p theme.Palette, hourCycle int) {
	ui.Box().Key("time-axis").Style(s.Width(theme.Scaled(timeAxisWidth)), s.NoShrink(true)).Children(func() {
		for hour := 1; hour < 24; hour++ {
			// TODO(mygo 1.0): .Top(minuteOffset(hour*60) - theme.Caption()/2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hourLabel(hour, hourCycle)).Key(hour).Style(s.Position(s.Absolute), s.Top(minuteOffset(hour*60)-theme.Caption()/2), s.Right(theme.SpaceS), s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
		}
	})
}

// hourLabel writes the start of an hour of the day: "13:00" on a 24-hour clock,
// "1 PM" on a 12-hour one.
func hourLabel(hour, hourCycle int) string {
	if hourCycle == 12 {
		return time.Date(2000, time.January, 1, hour, 0, 0, 0, time.UTC).Format("3 PM")
	}
	return fmt.Sprintf("%02d:00", hour)
}

// buildDayColumn draws a day's hour lines, its timed events side by side in
// their lanes, and the current time on today.
func (v *View) buildDayColumn(agenda periodAgenda, day dayColumn, p theme.Palette) {
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("column-"+dateKey(day.date)).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		// Each hour is a slot of its own: its top edge is the hour line, and
		// its menu starts an event at that hour. An event drawn over it has
		// the menu of its own, so a right-click on an event never reaches it.
		for hour := range 24 {
			// TODO(mygo 1.0): .Top(minuteOffset(hour * 60)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(minuteOffset(60)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			slot := ui.Box().Key(hour).Style(s.Position(s.Absolute), s.Top(minuteOffset(hour*60)), s.Left(0), s.Right(0), s.Height(minuteOffset(60)))
			if hour > 0 {
				// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
				slot.BorderWidth(1, 0, 0, 0).BorderColor(p.Divider)
			}
			v.slotMenu(slot, day.date, hour*60)
		}
		for i := day.start; i < day.end; i++ {
			placed := agenda.time.placements[i]
			if placed.allDay {
				continue
			}
			lanes := float32(placed.lanes)
			// TODO(mygo 1.0): .Top(minuteOffset(placed.top)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(minuteOffset(placed.height) - 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .LeftPercent(float32(placed.lane) * 100 / lanes) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .WidthPercent(100 / lanes) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			v.buildEventCard(agenda.events[i], p).Style(s.Position(s.Absolute), s.Top(minuteOffset(placed.top)), s.Height(minuteOffset(placed.height)-1), s.Left(s.Percent(

				float32(placed.lane)*100/lanes)), s.Width(s.Percent(

				100/lanes)))
		}
		if day.isToday {
			v.buildNowLine(p)
		}
	})
}

// buildNowLine marks the current minute and redraws at the next one.
func (v *View) buildNowLine(p theme.Palette) {
	c := ui.Current()
	now := v.clock.Now().In(v.period.Zone())
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	c.After(timeUntilNextMinute(now.Second(), now.Nanosecond()))
	top := minuteOffset(minuteOfDay(now))
	// The line and its dot let the pointer through to the slot under them.
	// TODO(mygo 1.0): .Top(top) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("now-line").Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(0), s.Height(2), s.Background(p.Danger.Base)).PassThrough(true).
		Role(ui.RoleSeparator).Label("Current time " + now.Format(components.ClockLayout(v.hourCycle)))
	// TODO(mygo 1.0): .Top(top - nowDotSize/2 + 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("now-dot").Style(s.Position(s.Absolute), s.Top(top-nowDotSize/2+1), s.Left(0), s.Width(nowDotSize), s.Height(nowDotSize), s.Radius(theme.RadiusPill), s.Background(p.Danger.Base)).PassThrough(true)

}

// eventButton starts a clickable event block, which the caller fills: a click
// selects the event and a second click on the selected event opens it.
func (v *View) eventButton(event displayEvent, p theme.Palette) (card ui.Element, selected bool) {
	key := event.key
	selected = v.isSelected(key)
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	card = ui.ButtonBase().Key("card-"+eventKey(key)).
		Label(eventAccessibleLabel(event)).
		AccessSelected(selected).
		Bind(v.eventFocus.Handle(key)).
		Style(s.Radius(theme.RadiusControl), s.Padding(theme.SpaceXXS, theme.SpaceXS, theme.SpaceXXS, theme.SpaceXS+eventStripeWidth), s.Margin(0, 1), s.Overflow(s.ClipY)).
		OnClick(func() { v.activateEvent(key) })
	v.eventMenu(card, event)
	colors := v.colorsOf(event, p)
	if selected {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(colors.SelectedFill).Border(1, colors.SelectedFill)
	} else {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(colors.Fill).Border(1, colors.Border)
	}
	return card, selected
}

// buildEventCard is an event block of the time grid: an all-day chip holds its
// title, a timed block its title and time.
func (v *View) buildEventCard(event displayEvent, p theme.Palette) ui.Element {
	card, selected := v.eventButton(event, p)
	return card.Children(func() {
		v.buildEventStripe(event, selected, p)
		if event.span.allDay {
			v.buildChipTitle(event, selected, p)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXXS)).Children(func() {
			v.buildChipTitle(event, selected, p)
			// TODO(mygo 1.0): .TextColor(v.eventTextColor(event, selected, p)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(event.timeLabel).Style(s.FontSize(theme.Caption()), s.SingleLine(true), s.TextColor(v.eventTextColor(event, selected, p)))
		})
	})
}

// buildChipTitle writes an event's title on one line, in its calendar's text
// color.
func (v *View) buildChipTitle(event displayEvent, selected bool, p theme.Palette) ui.Element {
	// TODO(mygo 1.0): .TextColor(v.eventTextColor(event, selected, p)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Text(eventSubject(event.event)).Style(s.FontSize(theme.Caption()), s.FontWeight(s.Bold), s.SingleLine(true), s.TextColor(v.eventTextColor(event, selected, p)))
}

// eventTextColor is the color of the text on an event's bar: its calendar's text
// color, or the one for a selected bar.
func (v *View) eventTextColor(event displayEvent, selected bool, p theme.Palette) s.Color {
	colors := v.colorsOf(event, p)
	if selected {
		return colors.SelectedText
	}
	return colors.Text
}

// buildEventStripe draws the stripe in the calendar's accent color at the start
// of an event bar. A selected bar has the color of its text, which contrasts
// with the selected fill.
func (v *View) buildEventStripe(event displayEvent, selected bool, p theme.Palette) {
	colors := v.colorsOf(event, p)
	stripe := colors.Accent
	if selected {
		stripe = colors.SelectedText
	}
	// TODO(mygo 1.0): .Background(stripe) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("event-stripe").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(eventStripeWidth), s.Background(stripe))
}

// timeUntilNextMinute is how long until the wall clock reaches the next minute.
func timeUntilNextMinute(second, nanosecond int) time.Duration {
	return time.Minute - time.Duration(second)*time.Second - time.Duration(nanosecond)
}
