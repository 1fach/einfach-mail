package calendar

import (
	"context"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// calendarDotSize is the width and height of a color dot at the usual text size.
const calendarDotSize float32 = 8

// calendarRowHeight is the height of a calendar's check box row and
// calendarSwatchSize the side of its color swatch, at the usual text size.
const (
	calendarRowHeight  float32 = 28
	calendarSwatchSize float32 = 16
)

// readOnlyTag is the quiet tag of a secondary calendar: its events are shown
// here, never changed.
const readOnlyTag = "Read-only"

// secondaryReadOnlyNote says why an event of a secondary calendar has no edit
// actions.
const secondaryReadOnlyNote = "Events on secondary calendars are read-only here."

// calendarsNotRefreshedMessage is shown when the calendar list or a
// secondary calendar did not refresh; the other calendars did.
const calendarsNotRefreshedMessage = "Some calendars could not be refreshed. Showing their saved events."

// calendarStyle is what the events of one calendar show: its name and the theme
// token of its color.
type calendarStyle struct {
	name  string
	token int
}

// applyCalendars keeps the calendar list of a snapshot: the styles of the
// events, the calendars that have synced, and which of them show.
func (v *View) applyCalendars(snapshot appcalendar.Snapshot) {
	v.calendars = snapshot.Calendars
	v.syncedCalendars = snapshot.SyncedCalendars
	v.styles = make(map[string]calendarStyle, len(snapshot.Calendars))
	live := make(map[domaincalendar.CalendarID]bool, len(snapshot.Calendars))
	for _, calendar := range snapshot.Calendars {
		key := ""
		if !calendar.IsPrimary() {
			key = calendar.ID().Value()
		}
		v.styles[key] = calendarStyle{name: calendar.Name(), token: calendar.EffectiveColor().ThemeIndex()}
		v.calendarVisible[calendar.ID()], live[calendar.ID()] = calendar.Visible(), true
	}
	for id := range v.calendarVisible {
		if !live[id] {
			delete(v.calendarVisible, id)
			delete(v.calendarBoxes, id)
		}
	}
}

// calendarBox returns the checkbox signal of a listed calendar.
func (v *View) calendarBox(id domaincalendar.CalendarID) *ui.Signal[bool] {
	box, ok := v.calendarBoxes[id]
	if !ok {
		box = ui.NewSignal(v.calendarVisible[id])
		v.calendarBoxes[id] = box
	}
	return box
}

func (v *View) syncCalendarBoxes() {
	for id, box := range v.calendarBoxes {
		box.Set(v.calendarVisible[id])
	}
}

// showsCalendarNames reports whether more than one calendar is listed, so an
// event's calendar is worth naming.
func (v *View) showsCalendarNames() bool { return len(v.calendars) > 1 }

// colorsOf returns the palette colors of an event's calendar.
func (v *View) colorsOf(event displayEvent, p theme.Palette) theme.CalendarColors {
	style, ok := v.styles[event.key.calendarID]
	if !ok {
		return p.CalendarColors(-1) // An event of an unlisted calendar gets the neutral color.
	}
	return p.CalendarColors(style.token)
}

// noteCalendarSync records which calendars the sync of request id did not
// refresh. A result the view no longer waits for is dropped.
func (v *View) noteCalendarSync(id uint64, report appcalendar.SyncReport) {
	if id != v.requestID {
		return
	}
	v.calendarWarn = report.CalendarListErr != nil || len(report.SecondaryFailures) > 0
	v.cursorRejected = false
	for _, err := range report.SecondaryFailures {
		if errors.Is(err, appshared.ErrDeltaCursorRejected) {
			v.cursorRejected = true
		}
	}
	if errors.Is(report.CalendarListErr, appshared.ErrDeltaCursorRejected) {
		v.cursorRejected = true
	}
}

// noteCalendarFailure adds one calendar's sync failure to the warnings of
// request id and keeps the ones other calendars already raised. A result the
// view no longer waits for is dropped.
func (v *View) noteCalendarFailure(id uint64, err error) {
	if id != v.requestID {
		return
	}
	v.calendarWarn = true
	if errors.Is(err, appshared.ErrDeltaCursorRejected) {
		v.cursorRejected = true
	}
}

// SetCalendarVisible shows or hides a calendar's events. It stores the choice,
// shows the cached events, and syncs a secondary calendar that has not synced
// before, so its events appear without a manual refresh. While the view loads,
// the checkboxes are disabled and a change is dropped. The cached events are
// read after the choice is stored, so the checkbox keeps its new state while
// the sync runs, and a warning another calendar raised stays.
func (v *View) SetCalendarVisible(id domaincalendar.CalendarID, visible bool) {
	v.commit(func() { v.setCalendarVisible(id, visible) })
}

func (v *View) setCalendarVisible(id domaincalendar.CalendarID, visible bool) {
	_, listed := v.calendarVisible[id]
	if v.status.active() || v.closed || v.workflow == nil {
		if listed {
			v.calendarVisible[id] = !visible
		}
		return
	}
	if listed {
		v.calendarVisible[id] = visible
	}
	needsSync := visible && !v.isPrimaryCalendar(id) && !v.syncedCalendars[id]
	ctx, requestID, view, workflow := v.beginRefresh()
	v.spawnIn(ctx, func(ctx context.Context) func() {
		setErr := workflow.SetCalendarVisible(ctx, id, visible)
		cached, err := workflow.LoadCachedView(ctx, view)
		if err != nil {
			return func() { v.finishRefresh(requestID, appcalendar.Snapshot{}, err, nil) }
		}
		if setErr != nil || !needsSync {
			return func() { v.finishRefresh(requestID, cached, nil, setErr) }
		}
		v.postUI(func() { v.showCached(requestID, cached) })
		_, syncErr := workflow.SyncCalendarView(ctx, view.ForCalendar(id))
		snapshot, err := workflow.LoadCachedView(ctx, view)
		fatal := errors.Is(syncErr, appshared.ErrSignInRequired) || errors.Is(syncErr, context.Canceled)
		return func() {
			if syncErr != nil && !fatal {
				v.noteCalendarFailure(requestID, syncErr)
				syncErr = nil
			}
			v.finishRefresh(requestID, snapshot, err, syncErr)
		}
	})
}

func (v *View) isPrimaryCalendar(id domaincalendar.CalendarID) bool {
	for _, calendar := range v.calendars {
		if calendar.ID() == id {
			return calendar.IsPrimary()
		}
	}
	return false
}

// buildCalendarList builds the navigation pane's calendar group: each calendar
// with its color and a checkbox that shows or hides its events.
func (v *View) buildCalendarList() {
	p := theme.Of()
	ui.Show(components.Derive(&v.rev, func() bool { return len(v.calendars) > 0 }), func() {
		ui.Column().Key("calendar-list").Style(s.Gap(theme.SpaceXS)).Role(ui.RoleGroup).Label("Calendars").Children(func() {
			ui.Text("Calendars").Key("calendar-list-title").Style(s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(3)
			calendars := live(v, func() []domaincalendar.Calendar { return v.calendars })
			ui.ForStore(calendars, domaincalendar.Calendar.ID, func(item *ui.Store[domaincalendar.Calendar]) {
				v.buildCalendarRow(item, p)
			})
		})
	})
}

func (v *View) buildCalendarRow(item *ui.Store[domaincalendar.Calendar], p theme.Palette) {
	id := item.Peek().ID()
	box := v.calendarBox(id)
	colors := func() theme.CalendarColors { return p.CalendarColors(item.Get().EffectiveColor().ThemeIndex()) }
	ui.CheckboxBase(box).Key("calendar-vis-"+id.Value()).
		Label(func() string { return calendarVisibilityLabel(item.Get()) }).
		Disabled(live(v, func() bool { return v.status.active() })).
		Style(s.Gap(theme.SpaceS), s.Align(s.Center), s.MinHeight(theme.Length(calendarRowHeight)), s.Radius(theme.RadiusControl), s.Hover(s.Background(p.ListHover))).
		OnChange(func() { v.SetCalendarVisible(id, box.Peek()) }).
		Children(func() {
			buildCalendarSwatch(colors, box.Get, p)
			ui.Text(func() string { return item.Get().Name() }).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true))
			ui.Show(func() bool { return !item.Get().IsPrimary() }, func() {
				ui.Text(readOnlyTag).Key("calendar-read-only").
					Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true), s.NoShrink(true))
			})
		})
}

// buildCalendarSwatch draws a calendar's color as its check box: a solid square
// while the calendar is shown and an outlined one while it is hidden, so the
// state does not rest on color alone.
func buildCalendarSwatch(colors func() theme.CalendarColors, shown func() bool, p theme.Palette) {
	size := theme.Length(calendarSwatchSize)
	dot := func() s.Color { return colors().Dot }
	ui.Box().Key("calendar-swatch").Style(
		s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusControl/2), s.BorderWidth(2), s.BorderColor(dot),
		s.Background(func() s.Color {
			if shown() {
				return dot()
			}
			return p.Card
		}),
	)
}

// calendarVisibilityLabel is the accessible name of a calendar's checkbox.
func calendarVisibilityLabel(calendar domaincalendar.Calendar) string {
	label := "Show " + calendar.Name()
	if calendar.IsPrimary() {
		label += ", your calendar"
	} else if !calendar.CanEdit() {
		label += ", read-only"
	}
	return label
}

// buildCalendarDot draws the swatch of an event's calendar.
func buildCalendarDot(color func() s.Color) {
	size := theme.Length(calendarDotSize)
	ui.Box().Key("event-dot").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill), s.Background(color))
}

// buildEventCalendar names the calendar of the selected event, with its color.
func buildEventCalendar(name string, colors func() theme.CalendarColors) {
	fill := func() s.Color { return colors().Fill }
	ui.Row().Key("event-calendar").Style(s.AlignSelf(s.Start), s.Gap(theme.SpaceS), s.Align(s.Center), s.Padding(theme.SpaceXXS, theme.SpaceS, theme.SpaceXXS, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(fill)).Children(func() {
		buildCalendarDot(func() s.Color { return colors().Dot })
		ui.Text(name).Style(s.FontSize(theme.Caption), s.SingleLine(true))
	})
}
