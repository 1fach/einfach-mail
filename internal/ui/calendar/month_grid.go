package calendar

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// Sizes of the month grid at the usual text size. Each holds a line of text, so
// read them through [theme.Scaled].
const (
	monthWeekdayHeight float32 = 36
	monthChipHeight    float32 = 20
	monthDayNumberSize float32 = 24
	monthChipRadius    float32 = 5
	// monthRowMinHeight holds the day number and every slot of a day.
	monthRowMinHeight = theme.SpaceXS + monthDayNumberSize + monthSlots*(monthChipHeight+theme.SpaceXXS) + theme.SpaceXS
)

// monthRows are a week row's tracks: the day number, a slot for each event of a
// day, and the room left over.
func monthRows() s.TrackList {
	number := s.Fixed(theme.Scaled(theme.SpaceXS + monthDayNumberSize))
	slot := s.Fixed(theme.Scaled(monthChipHeight))
	return s.Tracks(number, slot, slot, slot, s.Fr(1))
}

// monthItem is a bar or a chip of a week row. Its id keeps its element when the
// week is laid out again.
type monthItem struct {
	id               string
	bar              bool
	shown            displayEvent
	col, span, row   int
	first, last      components.Date
	fromPrev, toNext bool
}

func (w monthWeek) items() []monthItem {
	items := make([]monthItem, 0, len(w.bars)+len(w.chips))
	for _, bar := range w.bars {
		items = append(items, monthItem{
			id: "bar-" + eventIdentity(bar.shown), bar: true, shown: bar.shown, col: bar.col, span: bar.span, row: bar.lane,
			first: bar.first, last: bar.last, fromPrev: bar.fromPrev, toNext: bar.toNext,
		})
	}
	for _, chip := range w.chips {
		items = append(items, monthItem{id: "chip-" + eventKey(chip.shown.key), shown: chip.shown, col: chip.col, span: 1, row: chip.slot})
	}
	slices.SortFunc(items, func(a, b monthItem) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.col, b.col))
	})
	return items
}

// buildMonthGrid gives the days one tab stop, the anchor's, and moves among
// them with the arrow keys. Events of other days are reached through the
// agenda. The grid is made for one month and first weekday, and its cells
// follow the view. The weeks share the height, and scroll once each is as low as
// its slots need.
func (v *View) buildMonthGrid(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	grid := fittedMonthGrid(v.period.Start(), v.period.FirstWeekday())
	// The weeks follow what they are laid out from, not every commit, which a
	// keystroke in a dialog over the month makes.
	clock := components.ClockOf(v.period.Zone())
	source := ui.NewMemo(func() monthSource {
		v.rev.Follow()
		clock()
		return monthSource{
			shown: v.shown, start: v.period.Start(), first: v.period.FirstWeekday(), zone: v.period.Zone(), today: v.today(),
		}
	})
	weeks := ui.NewMemoFunc(func() []monthWeek {
		source.Get()
		shown := agenda.Peek()
		laid := make([]monthWeek, len(grid.weeks))
		for w, week := range grid.weeks {
			laid[w] = v.layoutWeek(week, shown, v.period.Zone())
		}
		return laid
	}, nil)
	ui.Column().Key("calendar-grid").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(p.Card)).
		Role(ui.RoleGrid).Label("Month grid").RowCount(len(grid.weeks) + 1).ColumnCount(len(grid.weeks[0])).
		Children(func() {
			ui.Row().Key("month-grid-weekdays").Role(ui.RoleRow).RowIndex(1).Style(s.NoShrink(true), s.Height(theme.Length(monthWeekdayHeight)), s.Align(s.Center), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				for _, day := range grid.weeks[0] {
					name := weekdayAbbreviation(day)
					ui.Text(name).Key("column-"+name).Role(ui.RoleColumnHeader).Label(name).
						Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle), s.TextAlign(s.Center), s.Grow(1), s.Basis(0))
				}
			})
			v.buildLoadingSpinner(func() float32 { return theme.Scaled(monthWeekdayHeight) + theme.SpaceXL })
			ui.ScrollView().Key("month-grid-weeks").TrackScroll(v.monthScroll).Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.MinHeight(s.Percent(100))).Children(func() {
					for w, week := range grid.weeks {
						v.buildMonthWeek(monthDraw{agenda, weeks, grid, p}, w, week)
					}
				})
			})
		})
}

// monthSource is what the week rows are laid out from, apart from the events,
// which shown counts.
type monthSource struct {
	shown uint64
	start components.Date
	first time.Weekday
	zone  *time.Location
	today components.Date
}

// monthDraw is what the week rows of one month share.
type monthDraw struct {
	agenda *ui.Memo[periodAgenda]
	weeks  *ui.Memo[[]monthWeek]
	grid   monthGrid
	p      theme.Palette
}

// buildMonthWeek is one grid of seven columns. The day cells lie behind it, so
// a bar can run across several of them.
func (v *View) buildMonthWeek(d monthDraw, w int, week [7]components.Date) {
	ui.Box().Key("month-grid-week-"+strconv.Itoa(w)).Role(ui.RoleRow).RowIndex(w+2).
		Style(
			s.Grow(1), s.Basis(0), s.MinHeight(theme.Length(monthRowMinHeight)),
			s.Columns(s.Repeat(7, s.Fr(1))), s.Rows(monthRows), s.GapY(theme.SpaceXXS), s.Align(s.Stretch),
		).Children(func() {
		for col, day := range week {
			v.buildMonthCell(day, col, d.grid.inMonth(day), d.p)
		}
		for col, day := range week {
			v.buildMonthDayHeader(d, day, col)
		}
		items := func() []monthItem { return d.weeks.Get()[w].items() }
		ui.ForStore(items, func(item monthItem) string { return item.id }, func(item *ui.Store[monthItem]) {
			v.buildMonthItem(item, d.p)
		})
		for col, day := range week {
			v.buildMonthMore(d, w, col, day)
		}
	})
}

// buildMonthCell is the background of a day: its borders and, for a day of
// another month, its shade.
func (v *View) buildMonthCell(day components.Date, col int, inMonth bool, p theme.Palette) {
	cell := ui.Box().Key("month-cell-"+dateKey(day)).Role(ui.RoleCell).
		Style(s.ColumnStart(col+1), s.RowStart(1), s.RowSpan(-1), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 1, 0))
	if !inMonth {
		cell.Style(s.Background(p.Muted))
		return
	}
	// An event cannot be created outside the shown period, so a padding day has no
	// menu.
	v.slotMenu(cell, day, noSlotMinute)
}

// buildMonthMore is the "+N more" of a day, in the slot after the events it
// shows.
func (v *View) buildMonthMore(d monthDraw, w, col int, date components.Date) {
	if !d.grid.inMonth(date) {
		return
	}
	day := func() monthDay { return d.weeks.Get()[w].days[col] }
	anchor := components.Derive(&v.rev, func() bool { return date == v.anchor })
	hidden := ui.NewMemo(func() int { return len(day().hidden) })
	selected := components.Derive(&v.rev, func() bool { return v.selectsAmong(day().hidden) })
	v.buildMoreControl(moreControl{
		date: date, hidden: hidden, selected: selected.Get, tabStop: anchor.Get,
		events:    func() []displayEvent { return day().events },
		label:     func() string { return moreLabel(hidden.Get(), "events", date, selected.Get()) },
		listLabel: "Events on " + dateLabel(date), times: true,
		place: s.Of(
			s.ColumnStart(col+1), s.RowStart(monthSlots+1), s.Margin(0, theme.SpaceXS), s.Height(theme.Length(monthChipHeight)),
			s.Padding(0, theme.SpaceS-2, 0, theme.SpaceS-1), s.Radius(monthChipRadius), s.Justify(s.Start),
		),
	}, d.p)
}

func (v *View) buildMonthItem(item *ui.Store[monthItem], p theme.Palette) {
	first := item.Peek()
	drawn := first.shown.drawn()
	look := v.lookOf(drawn.agendaKey, func() displayEvent { return item.Get().shown }, p)
	look.flat = true
	if first.bar {
		look.selected = components.Derive(&v.rev, func() bool { return v.isEventSelected(item.Get().shown) }).Get
	}
	tabStop := components.Derive(&v.rev, func() bool {
		it := item.Get()
		return !it.bar && it.shown.key.date == v.anchor || it.bar && compareDates(it.first, v.anchor) <= 0 && compareDates(v.anchor, it.last) <= 0
	})
	card := v.eventButton(drawn, look).Style(
		s.Radius(monthChipRadius), s.Margin(0, theme.SpaceXS),
		s.Height(theme.Length(monthChipHeight)), s.Padding(0, theme.SpaceS-2, 0, theme.SpaceS-1),
		s.ColumnStart(func() int { return item.Get().col + 1 }),
		s.ColumnSpan(func() int { return item.Get().span }),
		s.RowStart(func() int { return item.Get().row + 2 }),
	)
	followTabStop(card, tabStop.Get)
	card.Children(func() {
		ui.Show(func() bool { return !item.Get().fromPrev }, func() {
			buildEventStripe(look, monthChipRadius)
		})
		buildChipTitle(look)
	})
	card.Style(s.Dynamic(func() s.Attr {
		it := item.Get()
		left, right := monthChipRadius, monthChipRadius
		if it.fromPrev {
			left = 0
		}
		if it.toNext {
			right = 0
		}
		return s.Radius(left, right, right, left)
	}))
}

func followTabStop(el ui.Element, stop func() bool) {
	ui.Watch(stop, func(on, _ bool) { el.TabStop(on) })
}

func (v *View) buildMonthDayHeader(d monthDraw, day components.Date, col int) {
	inMonth, p := d.grid.inMonth(day), d.p
	anchor := components.Derive(&v.rev, func() bool { return day == v.anchor })
	isToday := ui.NewMemo(func() bool { return d.agenda.Get().column(day).isToday })
	header := ui.ButtonBase().Key("month-day-"+dateKey(day)).
		Label(func() string {
			shown := d.agenda.Get()
			column := shown.column(day)
			return monthDayLabel(day, column.isToday, column.end-column.start, inMonth)
		}).
		Style(
			s.ColumnStart(col+1), s.RowStart(1), s.JustifySelf(s.Start), s.AlignSelf(s.Start), s.Margin(theme.SpaceXS, 0, 0, theme.SpaceXS),
			s.MinWidth(theme.Length(monthDayNumberSize)), s.Height(theme.Length(monthDayNumberSize)),
			s.Radius(monthDayNumberSize/2), s.Padding(0, theme.SpaceXXS), s.Align(s.Center), s.Justify(s.Center),
			s.When(isToday, s.Background(p.Primary)),
			s.When(func() bool { return !isToday.Get() }, s.Hover(s.Background(p.ListHover))),
		).
		OnClick(func() { v.showDay(day) })
	v.dayFocus.Target(day).Bind(header)
	followTabStop(header, anchor.Get)
	header.OnKey(func(key ui.KeyEvent) bool { return v.onMonthKey(day, key) })
	header.Children(func() {
		number := ui.Text(strconv.Itoa(day.Day)).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium))
		if !inMonth {
			number.Style(s.TextColor(p.TextSubtle))
		}
		number.Style(s.When(isToday, s.TextColor(p.OnPrimary)))
	})
}

var monthKeys = []struct {
	key  ui.Key
	move func(anchor components.Date, first time.Weekday) components.Date
}{
	{ui.KeyLeft, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(-1) }},
	{ui.KeyRight, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(1) }},
	{ui.KeyUp, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(-7) }},
	{ui.KeyDown, func(a components.Date, _ time.Weekday) components.Date { return a.AddDays(7) }},
	{ui.KeyHome, weekStart},
	{ui.KeyEnd, func(a components.Date, first time.Weekday) components.Date { return weekStart(a, first).AddDays(6) }},
	{ui.KeyPageUp, func(a components.Date, _ time.Weekday) components.Date { return PeriodMonth.shift(a, -1) }},
	{ui.KeyPageDown, func(a components.Date, _ time.Weekday) components.Date { return PeriodMonth.shift(a, 1) }},
}

func (v *View) onMonthKey(day components.Date, key ui.KeyEvent) bool {
	if day != v.anchor || key.Mods != 0 {
		return false
	}
	for _, binding := range monthKeys {
		if binding.key == key.Key {
			v.moveToDay(binding.move(v.anchor, v.period.FirstWeekday()))
			return true
		}
	}
	return false
}
