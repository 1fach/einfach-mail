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

// gridEvent is one event as the time grid draws it.
type gridEvent struct {
	shown displayEvent
	place placement
}

func (e gridEvent) drawn() drawnKey { return e.shown.drawn() }

// columnEvents returns the events of date that the all-day row, or else the
// hour column, draws, in the period's flat order.
func columnEvents(agenda periodAgenda, date components.Date, allDay bool) []gridEvent {
	var events []gridEvent
	day := agenda.column(date)
	for i := day.start; i < day.end; i++ {
		if placed := agenda.time.placements[i]; placed.allDay == allDay && !placed.hidden {
			events = append(events, gridEvent{shown: agenda.events[i], place: placed})
		}
	}
	return events
}

// gridDay is what a day's header shows.
type gridDay struct {
	date    components.Date
	isToday bool
}

func gridDays(agenda periodAgenda) []gridDay {
	days := make([]gridDay, len(agenda.days))
	for i, day := range agenda.days {
		days[i] = gridDay{date: day.date, isToday: day.isToday}
	}
	return days
}

func gridDates(agenda periodAgenda) []components.Date {
	dates := make([]components.Date, len(agenda.days))
	for i, day := range agenda.days {
		dates[i] = day.date
	}
	return dates
}

// openAtWorkday scrolls the hours to the working day, once for each shown
// period, when its events are known.
func (v *View) openAtWorkday(agenda *ui.Memo[periodAgenda]) {
	ui.WatchFunc(func() struct{} {
		v.rev.Follow()
		return struct{}{}
	}, func(struct{}, struct{}) {
		if v.hoursOpened || !v.eventsKnown() {
			return
		}
		v.hoursScroll.ScrollTo(0, minuteOffset(agenda.Get().time.openingMinute()))
		v.hoursOpened = true
	}, nil)
}

// buildGrid builds a day, work week or week as day columns: a header strip, an
// all-day row and a scrolling 24-hour timeline. Events keep the period's flat
// order in the tree, so Tab and assistive technology read them as the agenda
// does. Columns are kept by date and events by identity, so a change updates
// them in place and keeps the scroll and the keyboard focus.
func (v *View) buildGrid(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	v.openAtWorkday(agenda)
	dates := func() []components.Date { return gridDates(agenda.Get()) }
	hasAllDay := ui.NewMemo(func() bool { return agenda.Get().time.allDayRows > 0 })
	ui.Column().Key("calendar-grid").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(p.Card)).
		Role(ui.RoleGroup).Label(live(v, func() string { return v.period.Kind().String() + " grid" })).Children(func() {
		ui.Row().Key("grid-days").Style(s.Height(theme.Length(dayHeaderHeight)), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Key("axis-corner").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true))
			ui.For(func() []gridDay { return gridDays(agenda.Get()) }, func(day gridDay) gridDay { return day }, func(day gridDay) {
				buildDayHeader(day, p)
			})
		})
		ui.Show(hasAllDay, func() { v.buildAllDayRow(agenda, dates, p) })
		v.buildLoadingSpinner(func() float32 { return theme.Scaled(dayHeaderHeight) + theme.SpaceXL })
		ui.ScrollView().Key("grid-hours").TrackScroll(v.hoursScroll).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			ui.Row().Key("grid-timeline").Style(s.Height(func() float32 { return minuteOffset(minutesPerDay) }), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
				v.buildTimeAxis(p)
				ui.For(dates, func(date components.Date) components.Date { return date }, func(date components.Date) {
					v.buildDayColumn(agenda, date, p)
				})
			})
		})
	})
}

// buildDayHeader names a day on one line, as "Mon 11". Today's number sits on
// an accent pill, so it stands out without color alone: its heading says so.
func buildDayHeader(day gridDay, p theme.Palette) {
	header := ui.Row().Key("header-"+dateKey(day.date)).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceXS)).
		Role(ui.RoleHeading).Level(3).Label(dayHeaderLabel(day.date, day.isToday))
	header.Children(func() {
		weekday := ui.Text(weekdayAbbreviation(day.date)).Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true))
		if !day.isToday {
			ui.Text(strconv.Itoa(day.date.Day)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			return
		}
		weekday.Style(s.TextColor(p.TextAccent))
		ui.Row().Key("today-number").Style(s.Padding(theme.SpaceXXS, theme.SpaceS, theme.SpaceXXS, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(p.Primary)).Children(func() {
			ui.Text(strconv.Itoa(day.date.Day)).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.TextColor(p.OnPrimary))
		})
	})
}

// chipHeight is the height of an all-day chip.
func chipHeight() float32 { return theme.Scaled(allDayChipHeight) - theme.SpaceXXS }

func (v *View) buildAllDayRow(agenda *ui.Memo[periodAgenda], dates func() []components.Date, p theme.Palette) {
	height := func() float32 {
		return float32(agenda.Get().time.allDayRows)*theme.Scaled(allDayChipHeight) + theme.SpaceXS*2
	}
	ui.Row().Key("grid-all-day").Style(s.Height(height), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		// The label shares the first chip's line: its box starts at the
		// column's top padding and is as tall as a chip.
		ui.Row().Key("all-day-label").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true), s.Height(chipHeight), s.AlignSelf(s.Start), s.Margin(theme.SpaceXS, 0, 0, 0), s.Padding(0, theme.SpaceXS), s.Align(s.Center)).Children(func() {
			ui.Text("All day").Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
		})
		ui.For(dates, func(date components.Date) components.Date { return date }, func(date components.Date) {
			// The column fills the row, so the room under and beside the chips
			// is an empty day area with the menu of the day.
			column := ui.Column().Key("all-day-"+dateKey(date)).Style(s.Grow(1), s.Basis(0), s.AlignSelf(s.Stretch), s.Padding(theme.SpaceXS, theme.SpaceXXS), s.Gap(0))
			v.slotMenu(column, date, noSlotMinute)
			column.Children(func() {
				events := func() []gridEvent { return columnEvents(agenda.Get(), date, true) }
				ui.ForStore(events, gridEvent.drawn, func(item *ui.Store[gridEvent]) {
					shown := func() displayEvent { return item.Get().shown }
					v.buildEventCard(item.Peek().drawn(), shown, p).Style(s.Height(chipHeight))
				})
				v.buildAllDayMore(agenda, date, p)
			})
		})
	})
}

// buildTimeAxis labels the hours on the region's hour cycle.
func (v *View) buildTimeAxis(p theme.Palette) {
	ui.Box().Key("time-axis").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true)).Children(func() {
		for hour := 1; hour < 24; hour++ {
			top := func() float32 { return minuteOffset(hour*60) - theme.Caption()/2 }
			ui.Text(live(v, func() string { return hourLabel(hour, v.hourCycle) })).Key(hour).
				Style(s.Position(s.Absolute), s.Top(top), s.Right(theme.SpaceS), s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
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
func (v *View) buildDayColumn(agenda *ui.Memo[periodAgenda], date components.Date, p theme.Palette) {
	isToday := ui.NewMemo(func() bool { return agenda.Get().column(date).isToday })
	ui.Box().Key("column-"+dateKey(date)).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		// Each hour is a slot of its own: its top edge is the hour line, and
		// its menu starts an event at that hour. An event drawn over it has
		// the menu of its own, so a right-click on an event never reaches it.
		for hour := range 24 {
			slot := ui.Box().Key(hour).Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0),
				s.Top(func() float32 { return minuteOffset(hour * 60) }),
				s.Height(func() float32 { return minuteOffset(60) }),
			)
			if hour > 0 {
				slot.Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Divider))
			}
			v.slotMenu(slot, date, hour*60)
		}
		events := func() []gridEvent { return columnEvents(agenda.Get(), date, false) }
		ui.ForStore(events, gridEvent.drawn, func(item *ui.Store[gridEvent]) {
			v.buildTimedBlock(item, p)
		})
		ui.Show(isToday, func() { v.buildNowLine(p) })
	})
}

// buildTimedBlock draws a timed event where its minutes and its lane put it.
func (v *View) buildTimedBlock(item *ui.Store[gridEvent], p theme.Palette) {
	shown := func() displayEvent { return item.Get().shown }
	place := func() placement { return item.Get().place }
	v.buildEventCard(item.Peek().drawn(), shown, p).Style(
		s.Position(s.Absolute),
		s.Top(func() float32 { return minuteOffset(place().top) }),
		s.Height(func() float32 { return minuteOffset(place().height) - 1 }),
		s.Left(func() s.Length {
			at := place()
			return s.Percent(float32(at.lane) * 100 / float32(at.lanes))
		}),
		s.Width(func() s.Length { return s.Percent(100 / float32(place().lanes)) }),
	)
}

// everyMinute returns a function that a binding calls to run again at each
// minute of the clock, for as long as the view it is made in lasts.
func (v *View) everyMinute() (follow func()) {
	c := ui.Current()
	minute := ui.NewSignal(0)
	ui.Watch(minute.Get, func(int, int) {
		now := v.now()
		ui.OnCleanup(c.After(timeUntilNextMinute(now.Second(), now.Nanosecond()), func() {
			minute.Set(minute.Peek() + 1)
		}))
	})
	return func() { minute.Get() }
}

// buildNowLine marks the current minute and moves at the next one.
func (v *View) buildNowLine(p theme.Palette) {
	follow := v.everyMinute()
	now := func() time.Time {
		follow()
		v.rev.Follow()
		return v.now().In(v.period.Zone())
	}
	top := func() float32 { return minuteOffset(minuteOfDay(now())) }
	// The line and its dot let the pointer through to the slot under them.
	ui.Box().Key("now-line").Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(0), s.Height(2), s.Background(p.Danger.Base)).PassThrough(true).
		Role(ui.RoleSeparator).Label(func() string { return "Current time " + now().Format(components.ClockLayout(v.hourCycle)) })
	ui.Box().Key("now-dot").Style(s.Position(s.Absolute), s.Top(func() float32 { return top() - nowDotSize/2 + 1 }), s.Left(0), s.Width(nowDotSize), s.Height(nowDotSize), s.Radius(theme.RadiusPill), s.Background(p.Danger.Base)).PassThrough(true)
}

// eventLook is what one drawn event's bindings read: the event as it is now,
// whether it is selected and its calendar's colors.
type eventLook struct {
	event    func() displayEvent
	selected func() bool
	colors   func() theme.CalendarColors
}

func (v *View) lookOf(key agendaKey, event func() displayEvent, p theme.Palette) eventLook {
	return eventLook{
		event:    event,
		selected: components.Derive(&v.rev, func() bool { return v.isSelected(key) }).Get,
		colors:   live(v, func() theme.CalendarColors { return v.colorsOf(event(), p) }),
	}
}

// textColor is the color of the text on an event's bar: its calendar's text
// color, or the one for a selected bar.
func (k eventLook) textColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Text
}

// stripeColor is the color of the calendar's stripe. A selected bar has the
// color of its text, which contrasts with the selected fill.
func (k eventLook) stripeColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Accent
}

// dotColor is the color of the calendar's dot beside an event.
func (k eventLook) dotColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Dot
}

// surface is the fill and border of an event's bar.
func (k eventLook) surface() s.Attr {
	colors := k.colors()
	if k.selected() {
		return s.Of(s.Background(colors.SelectedFill), s.BorderWidth(1), s.BorderColor(colors.SelectedFill))
	}
	return s.Of(s.Background(colors.Fill), s.BorderWidth(1), s.BorderColor(colors.Border))
}

// eventButton starts a clickable event block, which the caller fills: a click
// selects the event and a second click on the selected event opens it.
func (v *View) eventButton(drawn drawnKey, look eventLook) ui.Element {
	key := drawn.agendaKey
	card := ui.ButtonBase().Key("card-"+eventKey(key)).
		Label(func() string { return eventAccessibleLabel(look.event()) }).
		AccessSelected(look.selected).
		Style(
			s.Radius(theme.RadiusControl), s.Padding(theme.SpaceXXS, theme.SpaceXS, theme.SpaceXXS, theme.SpaceXS+eventStripeWidth), s.Margin(0, 1), s.Overflow(s.ClipY),
			s.Dynamic(look.surface),
		).
		OnClick(func() { v.activateEvent(key) })
	v.eventFocus.Target(drawn).Bind(card)
	v.eventMenu(card, look.event)
	return card
}

// buildEventCard is an event block of the time grid: an all-day chip holds its
// title, a timed block its title and time.
func (v *View) buildEventCard(drawn drawnKey, event func() displayEvent, p theme.Palette) ui.Element {
	look := v.lookOf(drawn.agendaKey, event, p)
	return v.eventButton(drawn, look).Children(func() {
		buildEventStripe(look)
		if drawn.allDay {
			buildChipTitle(look)
			return
		}
		buildBlockText(look)
	})
}

// blockText places a timed block's title and time: the time under the title
// where the block holds both lines, else beside it. It goes by the lines as
// measured, since their height follows the desktop's font and text size.
type blockText struct{ title, time ui.Element }

func buildBlockText(look eventLook) {
	text := &blockText{}
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Placer(text).Children(func() {
		text.title = buildChipTitle(look)
		text.time = ui.Text(func() string { return look.event().timeLabel }).Style(s.FontSize(theme.Caption), s.SingleLine(true), s.TextColor(look.textColor))
	})
}

// ContentSize is zero: the block's size comes from its minutes, not its text.
func (b *blockText) ContentSize() (w, h float32) { return 0, 0 }

func (b *blockText) Place(w, h float32) {
	const unbounded = 1e30
	titleWidth, titleHeight := b.title.MeasureWithin(unbounded, unbounded)
	_, timeHeight := b.time.MeasureWithin(unbounded, unbounded)
	// Either way the text sits in the middle of the block.
	if below := titleHeight + theme.SpaceXXS; below+timeHeight <= h {
		top := (h - below - timeHeight) / 2
		b.title.Place(0, top, w, titleHeight)
		b.time.Place(0, top+below, w, timeHeight)
		return
	}
	line := max(titleHeight, timeHeight)
	top := max((h-line)/2, 0)
	titleWidth = min(titleWidth, w)
	b.title.Place(0, top, titleWidth, titleHeight)
	at := titleWidth + theme.SpaceXS
	// Less than about three line heights shows no more of the time than an
	// ellipsis, so it is put past the clipped edge.
	if w-at < 3*line {
		at = w
	}
	b.time.Place(at, top, w-at, timeHeight)
}

// buildChipTitle writes an event's title on one line, in its calendar's text
// color.
func buildChipTitle(look eventLook) ui.Element {
	return ui.Text(func() string { return eventSubject(look.event().event) }).Style(s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.SingleLine(true), s.TextColor(look.textColor))
}

// buildEventStripe draws the stripe in the calendar's accent color at the start
// of an event bar.
func buildEventStripe(look eventLook) {
	ui.Box().Key("event-stripe").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(eventStripeWidth), s.Background(look.stripeColor))
}

// timeUntilNextMinute is how long until the wall clock reaches the next minute.
func timeUntilNextMinute(second, nanosecond int) time.Duration {
	return time.Minute - time.Duration(second)*time.Second - time.Duration(nanosecond)
}
