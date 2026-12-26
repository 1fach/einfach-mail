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
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const calendarDotSize float32 = 8

// The calendar chip of the details is 22 px high, with a 6 px dot.
const (
	eventCalendarHeight float32 = 22
	chipDotSize         float32 = 6
)

// smallGap is the 6 px the design puts between a dot or a title and its
// neighbor.
const smallGap float32 = 6

const (
	calendarRowHeight  float32 = 28
	calendarSwatchSize float32 = 16
	calendarTickSize   float32 = 12
)

const readOnlyTag = "Read-only"

const secondaryReadOnlyNote = "Events on secondary calendars are read-only here."

const calendarsNotRefreshedMessage = "Some calendars could not be refreshed. Showing their saved events."

type calendarStyle struct {
	name  string
	token int
}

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

func (v *View) showsCalendarNames() bool { return len(v.calendars) > 1 }

func (v *View) colorsOf(event displayEvent, p theme.Palette) theme.CalendarColors {
	style, ok := v.styles[event.key.calendarID]
	if !ok {
		return p.CalendarColors(-1) // An event of an unlisted calendar gets the neutral color.
	}
	return p.CalendarColors(style.token)
}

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

func (v *View) noteCalendarFailure(id uint64, err error) {
	if id != v.requestID {
		return
	}
	v.calendarWarn = true
	if errors.Is(err, appshared.ErrDeltaCursorRejected) {
		v.cursorRejected = true
	}
}

// SetCalendarVisible drops a change while the calendar list is busy. It reads the cached
// events only after storing the choice, so the checkbox keeps its new state
// while the sync runs, and a warning from another calendar stays.
func (v *View) SetCalendarVisible(id domaincalendar.CalendarID, visible bool) {
	v.commit(func() { v.setCalendarVisible(id, visible) })
}

// calendarListBusy holds the calendar list still while the view loads or the
// event editor writes, as the sidebar stays clickable beside the editor.
func (v *View) calendarListBusy() bool {
	return v.status.active() || v.composer != nil && v.composer.writeInFlight()
}

func (v *View) setCalendarVisible(id domaincalendar.CalendarID, visible bool) {
	_, listed := v.calendarVisible[id]
	if v.calendarListBusy() || v.closed || v.workflow == nil {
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

func (v *View) buildCalendarList() {
	p := theme.Of()
	ui.Show(components.Derive(&v.rev, func() bool { return len(v.calendars) > 0 }), func() {
		ui.Column().Key("calendar-list").Style(s.Gap(theme.SpaceXXS)).Role(ui.RoleGroup).Label("Calendars").Children(func() {
			ui.Text("Calendars").Key("calendar-list-title").
				Style(s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.TextColor(p.TextSubtle), s.Padding(theme.SpaceXS, theme.SpaceS)).
				Role(ui.RoleHeading).Level(3)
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
		Disabled(live(v, v.calendarListBusy)).
		Style(s.Gap(10), s.Align(s.Center), s.MinHeight(theme.Length(calendarRowHeight)), s.Padding(0, theme.SpaceS), s.Radius(theme.RadiusXS), s.Hover(s.Background(p.ListHover)), theme.QuickColors).
		OnChange(func() { v.SetCalendarVisible(id, box.Peek()) }).
		Children(func() {
			buildCalendarSwatch(colors, box.Get, p)
			ui.Text(func() string { return item.Get().Name() }).
				Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true), s.When(func() bool { return !box.Get() }, s.TextColor(p.TextMuted)))
			ui.Show(func() bool { return !item.Get().IsPrimary() }, func() {
				ui.Text(readOnlyTag).Key("calendar-read-only").
					Style(s.FontSize(theme.Micro), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle), s.SingleLine(true), s.NoShrink(true))
			})
		})
}

// buildCalendarSwatch draws a solid square with a tick when shown and an
// outlined one when hidden, so the state does not rest on color alone.
func buildCalendarSwatch(colors func() theme.CalendarColors, shown func() bool, p theme.Palette) {
	size := theme.Length(calendarSwatchSize)
	dot := func() s.Color { return colors().Dot }
	ui.Box().Key("calendar-swatch").Style(
		s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusControl/2), s.BorderWidth(2), s.BorderColor(dot),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(func() s.Color {
			if shown() {
				return dot()
			}
			return p.Card
		}),
	).Children(func() {
		ui.Show(shown, func() {
			ui.Icon(icons.Check).Style(s.FontSize(theme.Length(calendarTickSize)), s.TextColor(p.Card))
		})
	})
}

func calendarVisibilityLabel(calendar domaincalendar.Calendar) string {
	label := "Show " + calendar.Name()
	if calendar.IsPrimary() {
		label += ", your calendar"
	} else if !calendar.CanEdit() {
		label += ", read-only"
	}
	return label
}

func buildCalendarDot(color func() s.Color) { buildDot(color, calendarDotSize) }

func buildDot(color func() s.Color, side float32) {
	size := theme.Length(side)
	ui.Box().Key("event-dot").Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill), s.Background(color))
}

func buildEventCalendar(name string, colors func() theme.CalendarColors) {
	fill := func() s.Color { return colors().Fill }
	ui.Row().Key("event-calendar").Style(s.MinHeight(theme.Length(eventCalendarHeight)), s.Gap(smallGap), s.Align(s.Center), s.Padding(0, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(fill)).Children(func() {
		buildDot(func() s.Color { return colors().Dot }, chipDotSize)
		ui.Text(name).Style(s.FontSize(theme.Caption), s.FontWeight(s.Medium), s.SingleLine(true))
	})
}
