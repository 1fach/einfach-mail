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
	timeAxisWidth    float32 = 60
	dayHeaderHeight  float32 = 48
	allDayChipHeight float32 = 24
	eventStripeWidth float32 = 3
	nowDotSize       float32 = 8
	dayNumberSize    float32 = 28
	// eventInset is the gap between a timed block and the edges of its column.
	eventInset float32 = 4
	// blockInset is the room above and below the lines of a block that holds
	// the time under the title.
	blockInset float32 = 6
	// selectedOutline is the width of the outline of the selected event.
	selectedOutline float32 = 1.5
	// todayTint is the opacity of the accent over today's column.
	todayTint float32 = 0.04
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
	header := ui.Row().Key("header-"+dateKey(day.date)).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Padding(0, 0, 0, theme.SpaceM), s.Gap(smallGap)).
		Role(ui.RoleHeading).Level(3).Label(dayHeaderLabel(day.date, day.isToday))
	header.Children(func() {
		weekday := ui.Text(weekdayAbbreviation(day.date)).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle), s.SingleLine(true))
		number := ui.Row().Style(s.Width(theme.Length(dayNumberSize)), s.Height(theme.Length(dayNumberSize)), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(theme.RadiusPill))
		if day.isToday {
			weekday.Style(s.FontWeight(s.Semibold), s.TextColor(p.TextAccent))
			number.Key("today-number").Style(s.Background(p.Primary))
		}
		number.Children(func() {
			digits := ui.Text(strconv.Itoa(day.date.Day)).Style(s.FontSize(theme.BodyLarge), s.FontWeight(s.Medium), s.SingleLine(true))
			if day.isToday {
				digits.Style(s.FontWeight(s.Semibold), s.TextColor(p.OnPrimary))
			}
		})
	})
}

func chipHeight() float32 { return theme.Scaled(allDayChipHeight) }

func (v *View) buildAllDayRow(agenda *ui.Memo[periodAgenda], dates func() []components.Date, p theme.Palette) {
	height := func() float32 {
		return float32(agenda.Get().time.allDayRows)*theme.Scaled(allDayChipHeight) + theme.SpaceXS*2
	}
	ui.Row().Key("grid-all-day").Style(s.Height(height), s.NoShrink(true), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Key("all-day-label").Style(s.Width(theme.Length(timeAxisWidth)), s.NoShrink(true), s.Height(chipHeight), s.AlignSelf(s.Start), s.Margin(theme.SpaceXS, 0, 0, 0), s.Padding(0, 0, 0, theme.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Text("All day").Style(s.FontSize(theme.Micro), s.TextColor(p.TextSubtle))
		})
		ui.For(dates, func(date components.Date) components.Date { return date }, func(date components.Date) {
			// The column fills the row, so the room under and beside the chips has the
			// day's menu.
			column := ui.Column().Key("all-day-"+dateKey(date)).Style(s.Grow(1), s.Basis(0), s.AlignSelf(s.Stretch), s.Padding(theme.SpaceXS, eventInset-1), s.Gap(0))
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
			top := func() float32 { return minuteOffset(hour*60) - theme.Micro()/2 }
			ui.Text(live(v, func() string { return hourLabel(hour, v.hourCycle) })).Key(hour).
				Style(s.Position(s.Absolute), s.Top(top), s.Right(theme.SpaceS), s.FontSize(theme.Micro), s.TextColor(p.TextSubtle))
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
	ui.Box().Key("column-"+dateKey(date)).Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1), s.When(isToday, s.Background(p.Primary.Alpha(todayTint)))).Children(func() {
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

// buildTimedBlock is the card in a box that has its place in the column, since
// an absolute child takes no margin. The box's padding is the gap to the column
// edges and to the block beside it.
func (v *View) buildTimedBlock(item *ui.Store[gridEvent], p theme.Palette) {
	shown := func() displayEvent { return item.Get().shown }
	place := func() placement { return item.Get().place }
	ui.Box().Key("block-"+eventKey(item.Peek().drawn().agendaKey)).Style(
		s.Position(s.Absolute), s.Padding(0, eventInset),
		s.Top(func() float32 { return minuteOffset(place().top) }),
		s.Height(func() float32 { return minuteOffset(place().height) - 1 }),
		s.Left(func() s.Length {
			at := place()
			return s.Percent(float32(at.lane) * 100 / float32(at.lanes))
		}),
		s.Width(func() s.Length { return s.Percent(100 / float32(place().lanes)) }),
	).Children(func() {
		v.buildEventCard(item.Peek().drawn(), shown, p).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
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
	ui.Box().Key("now-line").Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(0), s.Height(2), s.Background(p.Primary)).PassThrough(true).
		Role(ui.RoleSeparator).Label(func() string { return "Current time " + now().Format(components.ClockLayout(v.hourCycle)) })
	ui.Box().Key("now-dot").Style(s.Position(s.Absolute), s.Top(func() float32 { return top() - nowDotSize/2 + 1 }), s.Left(-nowDotSize/2), s.Width(nowDotSize), s.Height(nowDotSize), s.Radius(theme.RadiusPill), s.Background(p.Primary)).PassThrough(true)
}

type eventLook struct {
	event    func() displayEvent
	selected func() bool
	colors   func() theme.CalendarColors
	shadow   s.Color
	// flat is a month chip, whose selection is the outline alone.
	flat bool
}

func (v *View) lookOf(key agendaKey, event func() displayEvent, p theme.Palette) eventLook {
	return eventLook{
		event:    event,
		selected: components.Derive(&v.rev, func() bool { return v.isSelected(key) }).Get,
		colors:   live(v, func() theme.CalendarColors { return v.colorsOf(event(), p) }),
		shadow:   p.ShadowKey,
	}
}

func (k eventLook) textColor() s.Color { return k.colors().Text }

func (k eventLook) dotColor() s.Color { return k.colors().Dot }

// surface of the selected event is the soft fill with a calendar-colored outline
// and a shadow, so the selection does not rest on color alone.
func (k eventLook) surface() s.Attr {
	colors := k.colors()
	if k.flat {
		// The outline's width is always there, so the title keeps its place.
		outline := s.Transparent
		if k.selected() {
			outline = colors.Accent
		}
		return s.Of(s.Background(colors.Fill), s.BorderWidth(selectedOutline), s.BorderColor(outline))
	}
	if k.selected() {
		return s.Of(
			s.Background(colors.Fill), s.BorderWidth(selectedOutline), s.BorderColor(colors.Accent),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: k.shadow}),
		)
	}
	return s.Of(s.Background(colors.Fill), s.BorderWidth(1), s.BorderColor(colors.Border))
}

func (v *View) eventButton(drawn drawnKey, look eventLook) ui.Element {
	key := drawn.agendaKey
	card := ui.ButtonBase().Key("card-"+eventKey(key)).
		Label(func() string { return eventAccessibleLabel(look.event()) }).
		AccessSelected(look.selected).
		Style(
			s.Radius(theme.RadiusControl), s.Padding(0, theme.SpaceS, 0, theme.SpaceM), s.Margin(0, 1), s.Justify(s.Start), s.Overflow(s.ClipY),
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
		buildEventStripe(look, theme.RadiusControl)
		if drawn.allDay {
			buildChipTitle(look)
			return
		}
		buildBlockText(look)
	})
}

// blockText puts the time under the title where the block holds both lines,
// else its start beside it. It goes by the measured lines, since their height
// follows the desktop's font and text size.
type blockText struct{ title, time, start ui.Element }

func buildBlockText(look eventLook) {
	p := theme.Of()
	text := &blockText{}
	timeLook := s.Of(s.FontSize(theme.Caption), s.FontWeight(s.Medium), s.SingleLine(true), s.TextColor(p.TextMuted))
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Placer(text).Children(func() {
		text.title = buildEventTitle(look, theme.Label)
		text.time = ui.Text(func() string { return look.event().timeLabel }).Style(timeLook)
		text.start = ui.Text(func() string { return look.event().startLabel }).Style(timeLook)
	})
}

// ContentSize is zero: the block's size comes from its minutes, not its text.
func (b *blockText) ContentSize() (w, h float32) { return 0, 0 }

func (b *blockText) Place(w, h float32) {
	const unbounded = 1e30
	titleWidth, titleHeight := b.title.MeasureWithin(unbounded, unbounded)
	_, timeHeight := b.time.MeasureWithin(unbounded, unbounded)
	_, startHeight := b.start.MeasureWithin(unbounded, unbounded)
	if below := titleHeight + theme.SpaceXXS; below+timeHeight <= h {
		top := min(blockInset, (h-below-timeHeight)/2)
		b.title.Place(0, top, w, titleHeight)
		b.time.Place(0, top+below, w, timeHeight)
		b.start.Place(0, 0, 0, 0)
		return
	}
	line := max(titleHeight, startHeight)
	top := max((h-line)/2, 0)
	titleWidth = min(titleWidth, w)
	b.title.Place(0, top, titleWidth, titleHeight)
	b.time.Place(0, 0, 0, 0)
	at := titleWidth + smallGap
	// Less than about three line heights shows no more of the time than an
	// ellipsis, so it is put past the clipped edge.
	if w-at < 3*line {
		at = w
	}
	b.start.Place(at, top, w-at, startHeight)
}

// buildChipTitle is the 12 px title of an all-day or month chip.
func buildChipTitle(look eventLook) ui.Element { return buildEventTitle(look, theme.Caption) }

func buildEventTitle(look eventLook, size func() float32) ui.Element {
	return ui.Text(func() string { return eventSubject(look.event().event) }).Style(s.FontSize(size), s.FontWeight(s.Semibold), s.SingleLine(true), s.TextColor(look.textColor))
}

func buildEventStripe(look eventLook, radius float32) {
	ui.Box().Key("event-stripe").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(eventStripeWidth), s.Radius(radius-1, 0, 0, radius-1), s.Background(func() s.Color { return look.colors().Accent }))
}

func timeUntilNextMinute(second, nanosecond int) time.Duration {
	return time.Minute - time.Duration(second)*time.Second - time.Duration(nanosecond)
}
