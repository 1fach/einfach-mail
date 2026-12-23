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

// Sizes of the grid at the usual text size. Each holds a line of text, so read
// them through [theme.Scaled].
const (
	hourHeight       float32 = 64
	timeAxisWidth    float32 = 56
	dayHeaderHeight  float32 = 48
	allDayChipHeight float32 = 24
	eventStripeWidth float32 = 3
	nowDotSize       float32 = 8
)

func minuteOffset(minute int) float32 {
	return float32(minute) * theme.Scaled(hourHeight) / 60
}

// eventsKnown reports that the events are final enough to place the opening
// scroll. A cold cache would open at the working day and scroll an earlier
// event, brought in by the sync, out of sight.
func (v *View) eventsKnown() bool {
	return len(v.events) > 0 || v.status == statusUpToDate || v.status == statusFailed
}

type gridEvent struct {
	shown displayEvent
	place placement
}

func (e gridEvent) drawn() drawnKey { return e.shown.drawn() }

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

// openAtWorkday scrolls to the working day once for each shown period, when its
// events are known.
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

// buildGrid keeps events in the period's flat order in the tree, so Tab and
// assistive technology read them as the agenda does. Columns are kept by date
// and events by identity, so a change keeps the scroll and the keyboard focus.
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

// buildDayHeader puts today's number on an accent pill, and its heading says
// today, so color is not the only sign.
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

func chipHeight() float32 { return theme.Scaled(allDayChipHeight) - theme.SpaceXXS }

func (v *View) buildAllDayRow(agenda *ui.Memo[periodAgenda], dates func() []components.Date, p theme.Palette) {
	height := func() float32 {
		return float32(agenda.Get().time.allDayRows)*theme.Scaled(allDayChipHeight) + theme.SpaceXS*2
	}
	ui.Row().Key("grid-all-day").Style(s.Height(height), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Key("all-day-label").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true), s.Height(chipHeight), s.AlignSelf(s.Start), s.Margin(theme.SpaceXS, 0, 0, 0), s.Padding(0, theme.SpaceXS), s.Align(s.Center)).Children(func() {
			ui.Text("All day").Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
		})
		ui.For(dates, func(date components.Date) components.Date { return date }, func(date components.Date) {
			// The column fills the row, so the room under and beside the chips has the
			// day's menu.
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

func (v *View) buildTimeAxis(p theme.Palette) {
	ui.Box().Key("time-axis").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true)).Children(func() {
		for hour := 1; hour < 24; hour++ {
			top := func() float32 { return minuteOffset(hour*60) - theme.Caption()/2 }
			ui.Text(live(v, func() string { return hourLabel(hour, v.hourCycle) })).Key(hour).
				Style(s.Position(s.Absolute), s.Top(top), s.Right(theme.SpaceS), s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
		}
	})
}

func hourLabel(hour, hourCycle int) string {
	if hourCycle == 12 {
		return time.Date(2000, time.January, 1, hour, 0, 0, 0, time.UTC).Format("3 PM")
	}
	return fmt.Sprintf("%02d:00", hour)
}

func (v *View) buildDayColumn(agenda *ui.Memo[periodAgenda], date components.Date, p theme.Palette) {
	isToday := ui.NewMemo(func() bool { return agenda.Get().column(date).isToday })
	ui.Box().Key("column-"+dateKey(date)).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		// Each hour is a slot with its own menu. An event drawn over it has its own,
		// so a right-click on an event never reaches the slot.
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

// everyMinute returns a function that a binding calls to run again each minute,
// while the view it is made in lasts.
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

func (k eventLook) textColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Text
}

// stripeColor on a selected bar is the text color, which contrasts with the
// selected fill.
func (k eventLook) stripeColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Accent
}

func (k eventLook) dotColor() s.Color {
	if k.selected() {
		return k.colors().SelectedText
	}
	return k.colors().Dot
}

func (k eventLook) surface() s.Attr {
	colors := k.colors()
	if k.selected() {
		return s.Of(s.Background(colors.SelectedFill), s.BorderWidth(1), s.BorderColor(colors.SelectedFill))
	}
	return s.Of(s.Background(colors.Fill), s.BorderWidth(1), s.BorderColor(colors.Border))
}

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

// blockText puts the time under the title where the block holds both lines,
// else beside it. It goes by the measured lines, since their height follows the
// desktop's font and text size.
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

func buildChipTitle(look eventLook) ui.Element {
	return ui.Text(func() string { return eventSubject(look.event().event) }).Style(s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.SingleLine(true), s.TextColor(look.textColor))
}

func buildEventStripe(look eventLook) {
	ui.Box().Key("event-stripe").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(eventStripeWidth), s.Background(look.stripeColor))
}

func timeUntilNextMinute(second, nanosecond int) time.Duration {
	return time.Minute - time.Duration(second)*time.Second - time.Duration(nanosecond)
}
