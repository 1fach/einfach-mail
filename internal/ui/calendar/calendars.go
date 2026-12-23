package calendar

import (
	"context"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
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
// events, the calendars that have synced, and each checkbox's flag.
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
		flag, ok := v.calendarVisible[calendar.ID()]
		if !ok {
			flag = new(bool)
			v.calendarVisible[calendar.ID()] = flag
		}
		*flag, live[calendar.ID()] = calendar.Visible(), true
	}
	for id := range v.calendarVisible {
		if !live[id] {
			delete(v.calendarVisible, id)
		}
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
	if v.status.active() || v.closed || v.workflow == nil {
		if flag, ok := v.calendarVisible[id]; ok {
			*flag = !visible
		}
		return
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
	if len(v.calendars) == 0 {
		return
	}
	p := theme.Of()
	ui.Column().Key("calendar-list").Style(s.Gap(theme.SpaceXS)).Role(ui.RoleGroup).Label("Calendars").Children(func() {
		ui.Text("Calendars").Key("calendar-list-title").Style(s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(3)
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, calendar := range v.calendars {
			id := calendar.ID()
			flag := v.calendarVisible[id]
			colors := p.CalendarColors(calendar.EffectiveColor().ThemeIndex())
			row := ui.CheckboxBase(flag).Key("calendar-vis-"+id.Value()).
				Label(calendarVisibilityLabel(calendar)).
				Disabled(v.status.active()).
				Style(s.Gap(theme.SpaceS), s.Align(s.Center), s.MinHeight(theme.Scaled(calendarRowHeight)), s.Radius(theme.RadiusControl)).
				OnChange(func() { v.SetCalendarVisible(id, *flag) })
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if row.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(p.ListHover)
			}
			row.Children(func() {
				v.buildCalendarSwatch(colors, *flag, p)
				ui.Text(calendar.Name()).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true))
				if !calendar.IsPrimary() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(readOnlyTag).Key("calendar-read-only").
						Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true), s.NoShrink(true))
				}
			})
		}
	})
}

// buildCalendarSwatch draws a calendar's color as its check box: a solid square
// while the calendar is shown and an outlined one while it is hidden, so the
// state does not rest on color alone.
func (v *View) buildCalendarSwatch(colors theme.CalendarColors, shown bool, p theme.Palette) {
	size := theme.Scaled(calendarSwatchSize)
	// TODO(mygo 1.0): .Border(colors.Dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	swatch := ui.Box().Key("calendar-swatch").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusControl/2), s.BorderWidth(2), s.BorderColor(colors.Dot))
	if shown {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		swatch.Background(colors.Dot)
	} else {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		swatch.Background(p.Card)
	}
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

// buildCalendarDot draws the swatch of an event's calendar. On a selected row it
// takes the selected text color, which contrasts with the selected fill.
func (v *View) buildCalendarDot(event displayEvent, selected bool, p theme.Palette) {
	colors := v.colorsOf(event, p)
	dot := colors.Dot
	if selected {
		dot = colors.SelectedText
	}
	size := theme.Scaled(calendarDotSize)
	// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("event-dot").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Background(dot))
}

// buildEventCalendar names the calendar of the selected event, with its color,
// when more than one calendar is listed.
func (v *View) buildEventCalendar(selected displayEvent, p theme.Palette) {
	name := v.styles[selected.key.calendarID].name
	if !v.showsCalendarNames() || name == "" {
		return
	}
	// TODO(mygo 1.0): .Background(v.colorsOf(selected, p).Fill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("event-calendar").Style(s.AlignSelf(s.Start), s.Gap(theme.SpaceS), s.Align(s.Center), s.Padding(theme.SpaceXXS, theme.SpaceS, theme.SpaceXXS, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(v.colorsOf(selected, p).Fill)).Children(func() {
		v.buildCalendarDot(selected, false, p)
		ui.Text(name).Style(s.FontSize(theme.Caption()), s.SingleLine(true))
	})
}
