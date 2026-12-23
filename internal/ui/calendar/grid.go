package calendar

import (
	"fmt"
	"strconv"
	"time"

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
func minuteOffset(c *ui.Context, minute int) float32 {
	return float32(minute) * theme.Scaled(c, hourHeight) / 60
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
func (v *View) buildGrid(c *ui.Context, agenda periodAgenda) {
	p := theme.Of(c)
	if !v.hoursOpened && v.eventsKnown() {
		v.hoursScroll.Y = minuteOffset(c, agenda.time.openingMinute())
		v.hoursOpened = true
	}
	ui.Column(c.Key("calendar-grid")).Grow(1).Basis(0).MinHeight(0).Background(p.Card).
		Role(ui.RoleGroup).Label(v.period.Kind().String() + " grid").Children(func() {
		ui.Row(c.Key("grid-days")).Height(theme.Scaled(c, dayHeaderHeight)).Shrink(0).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Divider).Children(func() {
			ui.Box(c.Key("axis-corner")).Width(theme.Scaled(c, timeAxisWidth)).Shrink(0)
			for _, day := range agenda.days {
				v.buildDayHeader(c, day, p)
			}
		})
		if agenda.time.allDayRows > 0 {
			v.buildAllDayRow(c, agenda, p)
		}
		v.buildLoadingSpinner(c, theme.Scaled(c, dayHeaderHeight)+theme.SpaceXL)
		ui.Scroll(c.Key("grid-hours")).TrackScroll(&v.hoursScroll).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Row(c.Key("grid-timeline")).Height(minuteOffset(c, minutesPerDay)).Shrink(0).AlignItems(ui.Stretch).Children(func() {
				buildTimeAxis(c, p, v.hourCycle)
				for _, day := range agenda.days {
					v.buildDayColumn(c, agenda, day, p)
				}
			})
		})
	})
}

// buildDayHeader names a day on one line, as "Mon 11". Today's number sits on
// an accent pill, so it stands out without color alone: its heading says so.
func (v *View) buildDayHeader(c *ui.Context, day dayColumn, p theme.Palette) {
	header := ui.Row(c.Key("header-" + dateKey(day.date))).Grow(1).Basis(0).MinWidth(0).
		AlignItems(ui.Center).Justify(ui.Center).Gap(theme.SpaceXS).
		Role(ui.RoleHeading).Level(3).Label(dayHeaderLabel(day.date, day.isToday))
	header.Children(func() {
		weekday := ui.Text(c, weekdayAbbreviation(day.date)).FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
		if !day.isToday {
			ui.Text(c, strconv.Itoa(day.date.Day)).Bold().SingleLine()
			return
		}
		weekday.TextColor(p.TextAccent)
		ui.Row(c.Key("today-number")).PaddingX(theme.SpaceS).PaddingY(theme.SpaceXXS).
			Radius(theme.RadiusPill).Background(p.Primary).Children(func() {
			ui.Text(c, strconv.Itoa(day.date.Day)).Bold().SingleLine().TextColor(p.OnPrimary)
		})
	})
}

func (v *View) buildAllDayRow(c *ui.Context, agenda periodAgenda, p theme.Palette) {
	height := float32(agenda.time.allDayRows)*theme.Scaled(c, allDayChipHeight) + theme.SpaceXS*2
	ui.Row(c.Key("grid-all-day")).Height(height).Shrink(0).
		BorderWidth(0, 0, 1, 0).BorderColor(p.Divider).Children(func() {
		// The label shares the first chip's line: its box starts at the
		// column's top padding and is as tall as a chip.
		ui.Row(c.Key("all-day-label")).Width(theme.Scaled(c, timeAxisWidth)).Shrink(0).
			Height(theme.Scaled(c, allDayChipHeight)-theme.SpaceXXS).AlignSelf(ui.Start).
			Margin(theme.SpaceXS, 0, 0, 0).Padding(0, theme.SpaceXS).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "All day").FontSize(theme.Caption(c)).TextColor(p.TextMuted)
		})
		for d, day := range agenda.days {
			// The column fills the row, so the room under and beside the chips
			// is an empty day area with the menu of the day.
			column := ui.Column(c.Key("all-day-"+dateKey(day.date))).Grow(1).Basis(0).AlignSelf(ui.Stretch).
				Padding(theme.SpaceXS, theme.SpaceXXS).Gap(0)
			v.slotMenu(c, column, day.date, noSlotMinute)
			column.Children(func() {
				for i := day.start; i < day.end; i++ {
					if placed := agenda.time.placements[i]; placed.allDay && !placed.hidden {
						v.buildEventCard(c, agenda.events[i], p).Height(theme.Scaled(c, allDayChipHeight) - theme.SpaceXXS)
					}
				}
				v.buildAllDayMore(c, agenda, d, p)
			})
		}
	})
}

// buildTimeAxis labels the hours on hourCycle.
func buildTimeAxis(c *ui.Context, p theme.Palette, hourCycle int) {
	ui.Box(c.Key("time-axis")).Width(theme.Scaled(c, timeAxisWidth)).Shrink(0).Children(func() {
		for hour := 1; hour < 24; hour++ {
			ui.Text(c.Key(hour), hourLabel(hour, hourCycle)).Absolute().Top(minuteOffset(c, hour*60) - theme.Caption(c)/2).
				Right(theme.SpaceS).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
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
func (v *View) buildDayColumn(c *ui.Context, agenda periodAgenda, day dayColumn, p theme.Palette) {
	ui.Box(c.Key("column-"+dateKey(day.date))).Grow(1).Basis(0).FillHeight().
		BorderWidth(0, 0, 0, 1).BorderColor(p.Divider).Children(func() {
		// Each hour is a slot of its own: its top edge is the hour line, and
		// its menu starts an event at that hour. An event drawn over it has
		// the menu of its own, so a right-click on an event never reaches it.
		for hour := range 24 {
			slot := ui.Box(c.Key(hour)).Absolute().Top(minuteOffset(c, hour*60)).Left(0).Right(0).
				Height(minuteOffset(c, 60))
			if hour > 0 {
				slot.BorderWidth(1, 0, 0, 0).BorderColor(p.Divider)
			}
			v.slotMenu(c, slot, day.date, hour*60)
		}
		for i := day.start; i < day.end; i++ {
			placed := agenda.time.placements[i]
			if placed.allDay {
				continue
			}
			lanes := float32(placed.lanes)
			v.buildEventCard(c, agenda.events[i], p).Absolute().
				Top(minuteOffset(c, placed.top)).Height(minuteOffset(c, placed.height) - 1).
				LeftPercent(float32(placed.lane) * 100 / lanes).WidthPercent(100 / lanes)
		}
		if day.isToday {
			v.buildNowLine(c, p)
		}
	})
}

// buildNowLine marks the current minute and redraws at the next one.
func (v *View) buildNowLine(c *ui.Context, p theme.Palette) {
	now := v.clock.Now().In(v.period.Zone())
	c.After(timeUntilNextMinute(now.Second(), now.Nanosecond()))
	top := minuteOffset(c, minuteOfDay(now))
	// The line and its dot let the pointer through to the slot under them.
	ui.Box(c.Key("now-line")).Absolute().Top(top).Left(0).Right(0).Height(2).PassThrough().
		Background(p.Danger.Base).Role(ui.RoleSeparator).Label("Current time " + now.Format(components.ClockLayout(v.hourCycle)))
	ui.Box(c.Key("now-dot")).Absolute().Top(top-nowDotSize/2+1).Left(0).Size(nowDotSize, nowDotSize).PassThrough().
		Radius(theme.RadiusPill).Background(p.Danger.Base)
}

// eventButton starts a clickable event block, which the caller fills: a click
// selects the event and a second click on the selected event opens it.
func (v *View) eventButton(c *ui.Context, event displayEvent, p theme.Palette) (card ui.Element, selected bool) {
	key := event.key
	selected = v.isSelected(key)
	card = ui.ButtonBase(c.Key("card-"+eventKey(key))).
		Label(eventAccessibleLabel(event)).
		AccessSelected(selected).
		Bind(v.eventFocus.Handle(key)).
		Radius(theme.RadiusControl).
		Padding(theme.SpaceXXS, theme.SpaceXS, theme.SpaceXXS, theme.SpaceXS+eventStripeWidth).
		Margin(0, 1).
		ClipY().
		OnClick(func() { v.activateEvent(key) })
	v.eventMenu(c, card, event)
	colors := v.colorsOf(event, p)
	if selected {
		card.Background(colors.SelectedFill).Border(1, colors.SelectedFill)
	} else {
		card.Background(colors.Fill).Border(1, colors.Border)
	}
	return card, selected
}

// buildEventCard is an event block of the time grid: an all-day chip holds its
// title, a timed block its title and time.
func (v *View) buildEventCard(c *ui.Context, event displayEvent, p theme.Palette) ui.Element {
	card, selected := v.eventButton(c, event, p)
	return card.Children(func() {
		v.buildEventStripe(c, event, selected, p)
		if event.span.allDay {
			v.buildChipTitle(c, event, selected, p)
			return
		}
		ui.Column(c).FillWidth().Gap(theme.SpaceXXS).Children(func() {
			v.buildChipTitle(c, event, selected, p)
			ui.Text(c, event.timeLabel).FontSize(theme.Caption(c)).SingleLine().
				TextColor(v.eventTextColor(event, selected, p))
		})
	})
}

// buildChipTitle writes an event's title on one line, in its calendar's text
// color.
func (v *View) buildChipTitle(c *ui.Context, event displayEvent, selected bool, p theme.Palette) ui.Element {
	return ui.Text(c, eventSubject(event.event)).FontSize(theme.Caption(c)).Bold().SingleLine().
		TextColor(v.eventTextColor(event, selected, p))
}

// eventTextColor is the color of the text on an event's bar: its calendar's text
// color, or the one for a selected bar.
func (v *View) eventTextColor(event displayEvent, selected bool, p theme.Palette) ui.Color {
	colors := v.colorsOf(event, p)
	if selected {
		return colors.SelectedText
	}
	return colors.Text
}

// buildEventStripe draws the stripe in the calendar's accent color at the start
// of an event bar. A selected bar has the color of its text, which contrasts
// with the selected fill.
func (v *View) buildEventStripe(c *ui.Context, event displayEvent, selected bool, p theme.Palette) {
	colors := v.colorsOf(event, p)
	stripe := colors.Accent
	if selected {
		stripe = colors.SelectedText
	}
	ui.Box(c.Key("event-stripe")).Absolute().Top(0).Bottom(0).Left(0).Width(eventStripeWidth).Background(stripe)
}

// timeUntilNextMinute is how long until the wall clock reaches the next minute.
func timeUntilNextMinute(second, nanosecond int) time.Duration {
	return time.Minute - time.Duration(second)*time.Second - time.Duration(nanosecond)
}
